package shogi_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ShinteLab/engine"
	"github.com/ShinteLab/engine/search"
)

// 探索の後始末（go の順番待ち・bestmove の保証・quit や入出力の切断）のテスト。
// 失敗してもハングしないように、待ちはすべて期限付きにする。

const (
	cleanupTimeout = 2 * time.Second
	//「始まらない」ことを確かめる時間
	quietPeriod = 50 * time.Millisecond
)

// usiHarness は io.Pipe 経由で動かす USI。
type usiHarness struct {
	inW      *io.PipeWriter
	outR     *io.PipeReader
	lines    chan string
	finished chan struct{} //Start が戻ったら閉じる
	err      error         //Start の戻り値。finished が閉じてから読む
}

func startHarness(t *testing.T, en shogi.Engine) *usiHarness {
	t.Helper()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	h := &usiHarness{
		inW:      inW,
		outR:     outR,
		lines:    make(chan string, 64),
		finished: make(chan struct{}),
	}

	usi := shogi.NewUSI(outW, inR, en)
	go func() {
		h.err = usi.Start()
		close(h.finished)
	}()

	go func() {
		r := bufio.NewReader(outR)
		for {
			l, err := r.ReadString('\n')
			if l != "" {
				l = strings.TrimRight(l, "\n")
				if strings.HasPrefix(l, "info ") {
					//info は大量に出るので、溢れたら捨てて出力を詰まらせない
					select {
					case h.lines <- l:
					default:
					}
				} else {
					h.lines <- l
				}
			}
			if err != nil {
				return
			}
		}
	}()

	t.Cleanup(func() {
		inW.Close()
		select {
		case <-h.finished:
		case <-time.After(cleanupTimeout):
			t.Error("cleanup: Start() did not return")
		}
		outR.Close()
	})

	return h
}

func (h *usiHarness) send(t *testing.T, line string) {
	t.Helper()
	sent := make(chan struct{})
	go func() {
		io.WriteString(h.inW, line+"\n")
		close(sent)
	}()
	select {
	case <-sent:
	case <-time.After(cleanupTimeout):
		t.Fatalf("send %q: input is not being read", line)
	}
}

// info 以外の次の行が want であること。
func (h *usiHarness) expect(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(cleanupTimeout)
	for {
		select {
		case l := <-h.lines:
			if strings.HasPrefix(l, "info ") {
				continue
			}
			if l != want {
				t.Fatalf("expected %q, got %q", want, l)
			}
			return
		case <-deadline:
			t.Fatalf("timeout waiting for %q", want)
		}
	}
}

func (h *usiHarness) waitFinished(t *testing.T) error {
	t.Helper()
	select {
	case <-h.finished:
		return h.err
	case <-time.After(cleanupTimeout):
		t.Fatal("timeout waiting for Start() to return")
		return nil
	}
}

// seqCall は seqEngine への 1 回の呼び出し。
type seqCall struct {
	ctx     context.Context
	board   *shogi.Board
	release chan struct{} //閉じると、ctx キャンセル後の呼び出しが戻る
}

// 呼ばれた順に違う手を返す、呼び出しごとに制御できるモックエンジン。
// 手が違うので応答の順番を見分けられる。
type seqEngine struct {
	calls  chan *seqCall
	closed chan struct{} //テストの後始末で全呼び出しを開放する
	count  chan int      //呼び出し回数(容量 1 の chan で排他する)
}

var (
	seqBest = []string{"7g7f", "2g2f", "5g5f"}
	seqMate = []string{"G*5b", "G*4b", "G*6b"}
)

// startSeq は seqEngine で USI を起動する。
func startSeq(t *testing.T) (*seqEngine, *usiHarness) {
	t.Helper()
	en := &seqEngine{
		calls:  make(chan *seqCall, 8),
		closed: make(chan struct{}),
		count:  make(chan int, 1),
	}
	en.count <- 0
	h := startHarness(t, en)
	//harness の後始末より先に呼び出しを開放する(LIFO)
	t.Cleanup(func() { close(en.closed) })
	return en, h
}

func (e *seqEngine) GetName() string    { return "seq" }
func (e *seqEngine) GetVersion() string { return "1.0.0" }
func (e *seqEngine) GetAuthor() string  { return "test" }

func (e *seqEngine) GetBest(b *shogi.Board) (*shogi.Action, error) {
	return shogi.NewAction("7g7f"), nil
}

func (e *seqEngine) run(ctx context.Context, b *shogi.Board) int {
	n := <-e.count
	e.count <- n + 1

	c := &seqCall{ctx: ctx, board: b, release: make(chan struct{})}
	select {
	case e.calls <- c:
	case <-e.closed:
		return n
	}
	select {
	case <-ctx.Done():
	case <-e.closed:
		return n
	}
	select {
	case <-c.release:
	case <-e.closed:
	}
	return n
}

func (e *seqEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	n := e.run(ctx, b)
	return shogi.NewAction(seqBest[n%len(seqBest)]), nil
}

func (e *seqEngine) GetMate(ctx context.Context, b *shogi.Board) ([]*shogi.Action, error) {
	n := e.run(ctx, b)
	return []*shogi.Action{shogi.NewAction(seqMate[n%len(seqMate)])}, nil
}

func (e *seqEngine) next(t *testing.T) *seqCall {
	t.Helper()
	select {
	case c := <-e.calls:
		return c
	case <-time.After(cleanupTimeout):
		t.Fatal("timeout waiting for search to start")
		return nil
	}
}

func (e *seqEngine) expectNoCall(t *testing.T) {
	t.Helper()
	select {
	case <-e.calls:
		t.Fatal("next search started before the previous search finished")
	case <-time.After(quietPeriod):
	}
}

func expectCanceled(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(cleanupTimeout):
		t.Fatal("search context is not canceled")
	}
}

// n 番目の呼び出しに対応する応答
func seqResponse(cmd string, n int) string {
	if strings.HasPrefix(cmd, "go mate") {
		return "checkmate " + seqMate[n]
	}
	return "bestmove " + seqBest[n]
}

// USI のゴルーチン（USI から起こされたものを含む）の数と、そのスタック。
func usiGoroutines() (int, string) {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	var found []string
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "(*USI).") {
			found = append(found, g)
		}
	}
	return len(found), strings.Join(found, "\n\n")
}

// 開始前の USI ゴルーチンの数。前のテストの終了中のものが落ち着くのを待って数える。
func usiGoroutineBase() int {
	prev, _ := usiGoroutines()
	deadline := time.Now().Add(cleanupTimeout)
	for time.Now().Before(deadline) {
		time.Sleep(quietPeriod)
		n, _ := usiGoroutines()
		if n == prev {
			break
		}
		prev = n
	}
	return prev
}

func expectNoLeak(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(cleanupTimeout)
	for {
		n, stacks := usiGoroutines()
		if n <= base {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("%d USI goroutine(s) remain:\n%s", n-base, stacks)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 2 本目の go は、前の探索が応答を送り終えるまで始まらないこと。
func TestUSIGoWaitsForPreviousSearch(t *testing.T) {
	cases := []struct{ first, second string }{
		{"go", "go infinite"},
		{"go", "go mate infinite"},
		{"go mate infinite", "go infinite"},
		{"go mate infinite", "go mate infinite"},
	}
	for _, tc := range cases {
		t.Run(tc.first+" then "+tc.second, func(t *testing.T) {
			en, h := startSeq(t)

			h.send(t, "position startpos")
			h.send(t, tc.first)
			first := en.next(t)

			h.send(t, tc.second)
			expectCanceled(t, first.ctx)
			en.expectNoCall(t)

			close(first.release)
			h.expect(t, seqResponse(tc.first, 0))

			second := en.next(t)
			h.send(t, "stop")
			expectCanceled(t, second.ctx)
			close(second.release)
			h.expect(t, seqResponse(tc.second, 1))
		})
	}
}

// 次の探索が順番を待っている間も、コマンドを読み続けること。
func TestUSIGoWhileSearchingStaysResponsive(t *testing.T) {
	for _, cmd := range []string{"go infinite", "go mate infinite"} {
		t.Run(cmd, func(t *testing.T) {
			en, h := startSeq(t)

			h.send(t, "position startpos")
			h.send(t, cmd)
			first := en.next(t)
			h.send(t, cmd) //first は開放しないので、この go は待ち続ける
			expectCanceled(t, first.ctx)

			h.send(t, "isready")
			h.expect(t, "readyok")

			h.send(t, "quit")
			if err := h.waitFinished(t); err != nil {
				t.Errorf("expected nil error on quit, got %v", err)
			}
		})
	}
}

// 順番待ち中の探索に stop を送っても、go 1 回に 1 つの応答が順に返ること。
func TestUSIStopWaitingSearch(t *testing.T) {
	for _, cmd := range []string{"go infinite", "go mate infinite"} {
		t.Run(cmd, func(t *testing.T) {
			en, h := startSeq(t)

			h.send(t, "position startpos")
			h.send(t, cmd)
			first := en.next(t)
			h.send(t, cmd)
			h.send(t, "stop")
			h.send(t, "isready")
			h.expect(t, "readyok")

			close(first.release)
			h.expect(t, seqResponse(cmd, 0))

			second := en.next(t)
			expectCanceled(t, second.ctx)
			close(second.release)
			h.expect(t, seqResponse(cmd, 1))
		})
	}
}

// 3 本続けて go を送ると、応答が 3 つ順に返ること。
func TestUSIThreeGo(t *testing.T) {
	for _, cmd := range []string{"go infinite", "go mate infinite"} {
		t.Run(cmd, func(t *testing.T) {
			en, h := startSeq(t)

			h.send(t, "position startpos")
			h.send(t, cmd)
			call := en.next(t)
			h.send(t, cmd)
			h.send(t, cmd)
			h.send(t, "isready")
			h.expect(t, "readyok")

			for i := 0; i < 3; i++ {
				if i == 2 {
					h.send(t, "stop")
				}
				expectCanceled(t, call.ctx)
				close(call.release)
				h.expect(t, seqResponse(cmd, i))
				if i < 2 {
					call = en.next(t)
				}
			}
		})
	}
}

// 探索に渡す盤は go のたびに別のコピーであること。
// 探索は DoMove/UndoMove で盤を直接動かすので、共有すると競合する。
func TestUSISearchBoardIsCopied(t *testing.T) {
	for _, cmd := range []string{"go infinite", "go mate infinite"} {
		t.Run(cmd, func(t *testing.T) {
			en, h := startSeq(t)

			h.send(t, "position startpos")
			var boards []*shogi.Board
			for i := 0; i < 2; i++ {
				h.send(t, cmd)
				c := en.next(t)
				h.send(t, "stop")
				expectCanceled(t, c.ctx)
				close(c.release)
				h.expect(t, seqResponse(cmd, i))
				boards = append(boards, c.board)
			}
			if boards[0] == boards[1] {
				t.Errorf("two searches share the same *Board")
			}
		})
	}
}

// 手を返さないエンジン(従来の Engine のみ)
type noMoveEngine struct {
	err error
}

func (e *noMoveEngine) GetName() string    { return "nomove" }
func (e *noMoveEngine) GetVersion() string { return "1.0.0" }
func (e *noMoveEngine) GetAuthor() string  { return "test" }
func (e *noMoveEngine) GetBest(b *shogi.Board) (*shogi.Action, error) {
	return nil, e.err
}

// 手を返さないエンジン(ContextEngine)
type noMoveCtxEngine struct {
	noMoveEngine
}

func (e *noMoveCtxEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	return nil, e.err
}

// 本物の探索を呼ぶだけのエンジン。合法手が無ければ ErrNoMoves をそのまま返す。
type searchEngine struct {
	noMoveEngine
}

func (e *searchEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	res, err := search.BestContext(ctx, b, search.Options{Depth: 2})
	if err != nil {
		return nil, err
	}
	return res.Action, nil
}

// go には、エンジンが手を返せなくても必ず bestmove を返すこと。
func TestUSIGoAlwaysReturnsBestmove(t *testing.T) {
	//後手玉 5a の頭に、歩(5c)で支えた金(5b)がある詰みの局面
	const mated = "sfen 4k4/4G4/4P4/9/9/9/9/9/4K4 w - 1"

	b, err := shogi.NewBoard(mated)
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}
	if actions := b.Candidate(); len(actions) != 0 {
		t.Fatalf("position is not mate: %v", actions)
	}

	failed := errors.New("failed")
	cases := []struct {
		name     string
		en       shogi.Engine
		position string
	}{
		{"Engine error", &noMoveEngine{err: failed}, "startpos"},
		{"Engine nil", &noMoveEngine{}, "startpos"},
		{"ContextEngine error", &noMoveCtxEngine{noMoveEngine{err: failed}}, "startpos"},
		{"ContextEngine nil", &noMoveCtxEngine{}, "startpos"},
		{"search on mated position", &searchEngine{}, mated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := startHarness(t, tc.en)

			h.send(t, "position "+tc.position)
			h.send(t, "go")
			h.expect(t, "bestmove resign")

			h.send(t, "isready")
			h.expect(t, "readyok")
		})
	}
}

// quit と入力の終わりで、探索がキャンセルされてゴルーチンが残らないこと。
func TestUSIQuitCancelsSearch(t *testing.T) {
	for _, cmd := range []string{"go infinite", "go mate infinite"} {
		for _, how := range []string{"quit", "eof"} {
			t.Run(cmd+" "+how, func(t *testing.T) {
				base := usiGoroutineBase()
				en, h := startSeq(t)

				h.send(t, "position startpos")
				h.send(t, cmd)
				c := en.next(t)

				if how == "quit" {
					h.send(t, "quit")
				} else {
					h.inW.Close()
				}
				h.waitFinished(t)
				expectCanceled(t, c.ctx)
				close(c.release)
				expectNoLeak(t, base)
			})
		}
	}
}

// quit の後、コマンドを読むゴルーチンが残らないこと。
func TestUSIQuitStopsReader(t *testing.T) {
	base := usiGoroutineBase()
	h := startHarness(t, &engine{})

	h.send(t, "quit")
	h.waitFinished(t)
	expectNoLeak(t, base)
}

// ctx が終わるまで info を出し続けるエンジン
type chattyEngine struct {
	noMoveEngine
}

func (e *chattyEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	for ctx.Err() == nil {
		info(shogi.Info{Depth: 1, Nodes: 1})
	}
	return shogi.NewAction("7g7f"), nil
}

// info の送出中に quit しても、送信で止まったゴルーチンが残らないこと。
func TestUSIQuitWhileSendingInfo(t *testing.T) {
	base := usiGoroutineBase()
	h := startHarness(t, &chattyEngine{})

	h.send(t, "position startpos")
	h.send(t, "go infinite")
	select {
	case <-h.lines:
	case <-time.After(cleanupTimeout):
		t.Fatal("timeout waiting for info")
	}

	h.send(t, "quit")
	h.waitFinished(t)
	expectNoLeak(t, base)
}

// 出力に失敗したら、Start がエラーで抜けて探索もキャンセルされること。
func TestUSIOutputClosed(t *testing.T) {
	base := usiGoroutineBase()
	en, h := startSeq(t)

	h.send(t, "position startpos")
	h.send(t, "go infinite")
	c := en.next(t)

	h.outR.Close()
	h.send(t, "isready")

	if err := h.waitFinished(t); err == nil {
		t.Errorf("expected an error when output is closed")
	}
	expectCanceled(t, c.ctx)
	h.inW.Close()
	close(c.release)
	expectNoLeak(t, base)
}

// 空行は読み飛ばし、入力の終わりは io.EOF を返すこと。
func TestUSIEmptyLine(t *testing.T) {
	cases := []struct{ name, line string }{
		{"LF", ""},
		{"CRLF", "\r"},
		{"spaces", "   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := startHarness(t, &engine{})

			h.send(t, tc.line)
			h.send(t, "isready")
			h.expect(t, "readyok")
		})
	}

	t.Run("EOF", func(t *testing.T) {
		h := startHarness(t, &engine{})

		h.inW.Close()
		err := h.waitFinished(t)
		if !errors.Is(err, io.EOF) {
			t.Errorf("expected io.EOF, got %v", err)
		}
	})
}
