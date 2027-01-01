package shogi_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ShinteLab/engine"
)

// 対局用の go の入玉宣言と、go infinite が stop まで答えないことのテスト。

const (
	declareBlack   = "sfen PPPPPPPPP/P3K4/9/9/9/9/9/9/8k b 2R8G 1" //28 点
	declareWhite   = "sfen 8K/9/9/9/9/9/9/p3k4/ppppppppp w 2r7g 1" //27 点
	noDeclareBlack = "sfen PPPPPPPPP/P3K4/9/9/9/9/9/9/8k b 2R7G 1" //27 点(先手は 28 点要る)
	noDeclareWhite = "sfen 8K/9/9/9/9/9/9/p3k4/ppppppppp w 2r6g 1" //26 点
)

// すぐに読み終えるエンジン。info を 1 回出す。
type quickEngine struct {
	noMoveEngine
}

func (e *quickEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	info(shogi.Info{Depth: 1, Nodes: 1})
	return shogi.NewAction("7g7f"), nil
}

// すぐに読み終えるエンジン(従来の Engine のみ)
type quickPlainEngine struct {
	noMoveEngine
}

func (e *quickPlainEngine) GetBest(b *shogi.Board) (*shogi.Action, error) {
	return shogi.NewAction("7g7f"), nil
}

// しばらく待っても info 以外の行が出ないこと。
func (h *usiHarness) expectQuiet(t *testing.T) {
	t.Helper()
	deadline := time.After(quietPeriod)
	for {
		select {
		case l := <-h.lines:
			if len(l) < 5 || l[:5] != "info " {
				t.Fatalf("unexpected %q", l)
			}
		case <-deadline:
			return
		}
	}
}

// 宣言できる局面の、対局用の go だけが bestmove win を返すこと。
func TestUSIDeclareWin(t *testing.T) {
	const game = "go btime 60000 wtime 60000 byoyomi 1000"
	cases := []struct {
		name, position, cmd, want string
	}{
		{"black", declareBlack, game, "bestmove win"},
		{"white", declareWhite, game, "bestmove win"},
		{"byoyomi only", declareBlack, "go byoyomi 1000", "bestmove win"},
		{"increment only", declareBlack, "go binc 1000 winc 1000", "bestmove win"},
		{"no time left", declareBlack, "go btime 0 wtime 0 byoyomi 0", "bestmove win"},

		{"black one point short", noDeclareBlack, game, "bestmove 7g7f"},
		{"white one point short", noDeclareWhite, game, "bestmove 7g7f"},
		{"startpos", "startpos", game, "bestmove 7g7f"},
		{"no time", declareBlack, "go", "bestmove 7g7f"},
		{"broken time", declareBlack, "go btime x", "bestmove 7g7f"},
		{"movetime", declareBlack, "go movetime 1000", "bestmove 7g7f"},
		{"movetime with clocks", declareBlack, game + " movetime 1000", "bestmove 7g7f"},
		{"ponder", declareBlack, "go ponder btime 60000 wtime 60000", "bestmove 7g7f"},
		{"mate", declareBlack, "go mate 1000", "checkmate notimplemented"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := startHarness(t, &quickEngine{})

			h.send(t, "position "+tc.position)
			h.send(t, tc.cmd)
			h.expect(t, tc.want)
		})
	}

	t.Run("infinite", func(t *testing.T) {
		h := startHarness(t, &quickEngine{})

		h.send(t, "position "+declareBlack)
		h.send(t, "go infinite btime 60000 wtime 60000")
		h.expectQuiet(t)
		h.send(t, "stop")
		h.expect(t, "bestmove 7g7f")
	})
}

// 宣言も順番を守り、前の探索の bestmove の後に返ること。
func TestUSIDeclareWinWaitsForPreviousSearch(t *testing.T) {
	en, h := startSeq(t)

	h.send(t, "position "+declareBlack)
	h.send(t, "go infinite")
	c := en.next(t)

	h.send(t, "go byoyomi 1000")
	expectCanceled(t, c.ctx)
	h.expectQuiet(t)

	close(c.release)
	h.expect(t, seqResponse("go", 0))
	h.expect(t, "bestmove win")
	en.expectNoCall(t)
}

// go infinite は、先に読み終えても stop・次の go まで bestmove を返さないこと。
// 待っている間も他のコマンドに答え、info は待たずに流すこと。
func TestUSIInfiniteHoldsAnswer(t *testing.T) {
	engines := []struct {
		name string
		en   shogi.Engine
		want string
	}{
		{"ContextEngine", &quickEngine{}, "bestmove 7g7f"},
		{"ContextEngine error", &noMoveCtxEngine{noMoveEngine{err: errors.New("failed")}}, "bestmove resign"},
		{"ContextEngine nil", &noMoveCtxEngine{}, "bestmove resign"},
		{"Engine", &quickPlainEngine{}, "bestmove 7g7f"},
		{"Engine error", &noMoveEngine{err: errors.New("failed")}, "bestmove resign"},
	}
	for _, tc := range engines {
		t.Run(tc.name, func(t *testing.T) {
			h := startHarness(t, tc.en)
			h.send(t, "position startpos")

			//他の時間指定があっても infinite が優先する
			for _, cmd := range []string{"go infinite", "go infinite movetime 1", "go btime 1 wtime 1 infinite"} {
				h.send(t, cmd)
				h.expectQuiet(t)
				h.send(t, "isready")
				h.expect(t, "readyok")
				h.send(t, "stop")
				h.expect(t, tc.want)
			}

			//次の go でも前の答えが出る。infinite の付かない go は待たない
			h.send(t, "go infinite")
			h.expectQuiet(t)
			h.send(t, "go")
			h.expect(t, tc.want)
			h.expect(t, tc.want)
		})
	}

	t.Run("info is not held", func(t *testing.T) {
		h := startHarness(t, &quickEngine{})
		h.send(t, "position startpos")
		h.send(t, "go infinite")
		select {
		case l := <-h.lines:
			if l[:5] != "info " {
				t.Errorf("expected info, got %q", l)
			}
		case <-time.After(cleanupTimeout):
			t.Fatal("timeout waiting for info")
		}
	})
}

// 答えを持ったまま待っている go infinite が、quit と入力の終わりで残らないこと。
func TestUSIQuitWhileHoldingAnswer(t *testing.T) {
	for _, how := range []string{"quit", "eof"} {
		t.Run(how, func(t *testing.T) {
			base := usiGoroutineBase()
			h := startHarness(t, &quickEngine{})

			h.send(t, "position startpos")
			h.send(t, "go infinite")
			h.expectQuiet(t)
			if how == "quit" {
				h.send(t, "quit")
			} else {
				h.inW.Close()
			}
			h.waitFinished(t)
			expectNoLeak(t, base)
		})
	}
}
