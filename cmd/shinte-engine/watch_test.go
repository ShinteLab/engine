package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ShinteLab/engine"
	"github.com/ShinteLab/engine/cmd/shinte-engine/internal/log"
)

// 書き出されたものを集める watch を作る。
func testWatch(t *testing.T, stall string) (*watch, *[]waiting) {
	t.Helper()
	t.Setenv(stallEnv, stall)
	var got []waiting
	w := newWatch(func(q waiting, stacks []byte) {
		if !strings.Contains(string(stacks), "goroutine ") {
			t.Error("no stacks")
		}
		got = append(got, q)
	})
	return w, &got
}

func (w *watch) steps(n int) {
	for range n {
		w.step()
	}
}

// 止まるはずの時を過ぎたときだけ、1 回書き出すこと。
func TestWatchAfterDeadline(t *testing.T) {
	w, got := testWatch(t, "")
	ctx, cancel := context.WithCancel(context.Background())

	w.steps(100) //go が来ていない
	w.received([]byte("isready\nposition startpos\ngo inf"))
	w.received([]byte("inite\n")) //途中で切れて届く
	w.begin(ctx)
	w.steps(1000) //長い検討は、止まっているのではない
	if len(*got) != 0 {
		t.Fatalf("dumped during a normal search: %+v", *got)
	}

	cancel() //stop が来た
	w.steps(stallTicks - 1)
	if len(*got) != 0 {
		t.Fatal("dumped too early")
	}
	w.steps(50)
	if len(*got) != 1 || (*got)[0].command != "go infinite" || (*got)[0].over != stallTicks {
		t.Fatalf("got %+v, want one dump", *got)
	}
}

// 答えた go は数えず、答えの前に次の探索が始まっても取り違えないこと。
func TestWatchAnswered(t *testing.T) {
	w, got := testWatch(t, "")
	done, cancel := context.WithCancel(context.Background())
	cancel()

	w.received([]byte("go byoyomi 1000\ngo mate infinite\n"))
	w.begin(done)
	w.begin(context.Background()) //1 つ目の答えが書かれる前に、次が始まる
	w.sent([]byte("info depth 1\n"))
	w.sent([]byte("bestmove 7g7f\n"))
	w.steps(100)
	if len(*got) != 0 {
		t.Fatalf("dumped %+v", *got)
	}
	w.sent([]byte("checkmate nomate\n"))
	w.sent([]byte("bestmove 7g7f\n")) //余分に来ても壊れない
	w.steps(100)
	if len(*got) != 0 || len(w.queue) != 0 {
		t.Errorf("dumped %+v, queue %d", *got, len(w.queue))
	}
}

// 時間の上限を渡されたら、止まるはずの時が分からない go も、探索が始まっていなくても書き出すこと。
func TestWatchLimit(t *testing.T) {
	w, got := testWatch(t, "5s")
	for i := range maxDumps + 2 {
		w.received([]byte("go nodes 20000\n"))
		if i%2 == 0 {
			w.begin(context.Background())
		}
		w.steps(4)
		if want := min(i, maxDumps); len(*got) != want {
			t.Fatalf("go %d: %d dumps before the limit, want %d", i, len(*got), want)
		}
		w.steps(20)
		if want := min(i+1, maxDumps); len(*got) != want {
			t.Fatalf("go %d: %d dumps, want %d", i, len(*got), want)
		}
		w.sent([]byte("bestmove 7g7f\n"))
	}
	for _, bad := range []string{"", "x", "-3s", "0"} {
		if w, _ := testWatch(t, bad); w.limit != 0 {
			t.Errorf("%s=%q: limit=%d", stallEnv, bad, w.limit)
		}
	}
}

// 本物のエンジンと繋いで、go の種類ごとに数え漏れが無いこと。
func TestWatchWithEngine(t *testing.T) {
	w, got := testWatch(t, "")
	e := newEngine("")
	e.watch = w
	in := strings.Join([]string{
		"setoption name DepthLimit value 2", "position startpos",
		"go", "go depth 1", "go nodes 50", "go byoyomi 1000", "go mate 1000", "go infinite", "stop", "isready",
	}, "\n") + "\n"
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pw.Close()
	out := &answers{done: make(chan struct{}), want: 6}
	go shogi.NewUSI(watchedWriter{out, w}, watchedReader{pr, w}, e).Start()
	if _, err := pw.WriteString(in); err != nil {
		t.Fatal(err)
	}
	select {
	case <-out.done:
	case <-time.After(waitLimit):
		t.Fatal("timeout")
	}
	//数えるのは書いた直後
	for range 100 {
		w.mu.Lock()
		n := len(w.queue)
		w.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	w.steps(100)
	if len(*got) != 0 || len(w.queue) != 0 {
		t.Errorf("dumped %+v, queue %d", *got, len(w.queue))
	}
}

// answers は答えの行が want 個書かれたら done を閉じる。
type answers struct {
	n, want int
	done    chan struct{}
}

func (a *answers) Write(p []byte) (int, error) {
	if s := string(p); strings.HasPrefix(s, "bestmove") || strings.HasPrefix(s, "checkmate") {
		if a.n++; a.n == a.want {
			close(a.done)
		}
	}
	return len(p), nil
}

// 状態が、ログと同じフォルダにファイルとして残ること。
func TestDumpStall(t *testing.T) {
	cache := setCacheDir(t, filepath.Join(t.TempDir(), "cache"))
	prev := slog.Default()
	defer slog.SetDefault(prev)
	closer, err := log.Init()
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()

	dumpStall(waiting{command: "go nodes 20000", total: 30, over: 0}, []byte("goroutine 1 [running]:"))
	files, _ := filepath.Glob(filepath.Join(cache, "shinte-engine", "shinte-engine_stall_*.txt"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil || !strings.Contains(string(b), "go nodes 20000") || !strings.Contains(string(b), "goroutine 1") {
		t.Errorf("%q %v", b, err)
	}
	logs, _ := filepath.Glob(filepath.Join(cache, "shinte-engine", "shinte-engine_2*.log"))
	if len(logs) != 1 {
		t.Fatalf("logs: %v", logs)
	}
	if b, err := os.ReadFile(logs[0]); err != nil || !strings.Contains(string(b), filepath.Base(files[0])) {
		t.Errorf("the log does not mention the file: %q %v", b, err)
	}
}
