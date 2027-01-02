package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ShinteLab/engine/cmd/shinte-engine/internal/log"
)

// 応答が止まったときの見張り。
//
// まれに go へ答えなくなることがあり、原因が分かっていない(TODO.md の 5)。次に起きたときに
// 調べられるよう、答えが出ないまま時間が過ぎたら、全 goroutine の状態をログのフォルダに書き出す。
// 書き出すだけで、探索を止めたり答えを作ったりはしない。
//
// USI の層そのものが止まっていても気付けるように、標準入出力の外側から見る。

const (
	watchTick = time.Second
	//止まるはずの時(持ち時間・stop・次の go・quit)から、これだけ過ぎたら止まったとみなす
	stallTicks = 10
	//1 回の起動で書き出す数の上限
	maxDumps = 3

	//この時間を過ぎても答えない go を、止まるはずの時が分からなくても書き出す(例 "30s")。
	//go nodes や go depth は長く読むのが正しいこともあるので、普段は付けない。usi-match が付ける
	stallEnv = "SHINTE_ENGINE_STALL"
)

// waiting は、まだ答えていない go 1 つ。答えは go を受けた順に 1 つずつ返る。
type waiting struct {
	command string
	ctx     context.Context //探索が始まったら入る
	total   int             //受けてからの回数
	over    int             //止まるはずの時からの回数
	dumped  bool
}

// watch は標準入出力を覗いて、答えの無い go を数える。
// 時刻ではなく tick の回数で数えるのは、スリープから戻ったときに誤って働かせないため。
type watch struct {
	limit int //stallEnv の回数。0 なら見ない
	dump  func(w waiting, stacks []byte)

	mu      sync.Mutex
	queue   []*waiting
	dumps   int
	partial []byte //改行がまだ来ていない入力
}

func newWatch(dump func(w waiting, stacks []byte)) *watch {
	w := &watch{dump: dump}
	if d, err := time.ParseDuration(os.Getenv(stallEnv)); err == nil && d > 0 {
		w.limit = max(1, int(d/watchTick))
	}
	return w
}

// run は終わるまで見張る。
func (w *watch) run(tick <-chan time.Time) {
	for range tick {
		w.step()
	}
}

// step は tick 1 回ぶん。
func (w *watch) step() {

	w.mu.Lock()
	var stalled *waiting
	if len(w.queue) > 0 {
		q := w.queue[0]
		q.total++
		if q.ctx != nil && q.ctx.Err() != nil {
			q.over++
		}
		if !q.dumped && w.dumps < maxDumps && (q.over >= stallTicks || w.limit > 0 && q.total >= w.limit) {
			q.dumped = true
			w.dumps++
			c := *q
			stalled = &c
		}
	}
	w.mu.Unlock()

	if stalled != nil {
		w.dump(*stalled, allStacks())
	}
}

// begin は探索の始めに呼ぶ。ctx は、止まるはずの時が来たかを見るのに使う。
func (w *watch) begin(ctx context.Context) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, q := range w.queue {
		if q.ctx == nil {
			q.ctx = ctx
			return
		}
	}
}

func (w *watch) received(p []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.partial = append(w.partial, p...)
	for {
		line, rest, ok := bytes.Cut(w.partial, []byte("\n"))
		if !ok {
			return
		}
		if f := strings.Fields(string(line)); len(f) > 0 && f[0] == "go" {
			w.queue = append(w.queue, &waiting{command: strings.Join(f, " ")})
		}
		w.partial = append([]byte(nil), rest...)
	}
}

func (w *watch) sent(p []byte) {
	if !bytes.HasPrefix(p, []byte("bestmove")) && !bytes.HasPrefix(p, []byte("checkmate")) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.queue) > 0 {
		w.queue = w.queue[1:]
	}
}

type watchedReader struct {
	io.Reader
	w *watch
}

func (r watchedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.w.received(p[:n])
	return n, err
}

type watchedWriter struct {
	io.Writer
	w *watch
}

// Write は書けてから数える。書き込みで止まったときも、答えていないことにするため。
func (o watchedWriter) Write(p []byte) (int, error) {
	n, err := o.Writer.Write(p)
	if err == nil {
		o.w.sent(p)
	}
	return n, err
}

func allStacks() []byte {
	for size := 1 << 20; ; size *= 2 {
		buf := make([]byte, size)
		if n := runtime.Stack(buf, true); n < size || size >= 1<<24 {
			return buf[:n]
		}
	}
}

// dumpStall は状態をログのフォルダに書き出す。
func dumpStall(q waiting, stacks []byte) {
	head := fmt.Sprintf("%s に答えていない(受けてから %d 秒、止まるはずの時から %d 秒、探索は始まった=%v)\n\n",
		q.command, q.total, q.over, q.ctx != nil)
	//ログの書き込みで止まっているかもしれないので、先にファイルへ書く
	path, err := log.WriteFile("stall", append([]byte(head), stacks...))
	if err != nil {
		log.Error("応答が止まっていますが、状態を書き出せません", "go", q.command, "err", err)
		return
	}
	log.Error("応答が止まっているので、状態を書き出しました", "go", q.command, "file", path)
}
