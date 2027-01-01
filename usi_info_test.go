package shogi_test

import (
	"testing"
	"time"

	"github.com/ShinteLab/engine"
)

// info 行の書式・go の時間指定・読み飛ばすコマンドのテスト。

func TestFormatInfo(t *testing.T) {
	pv := []*shogi.Action{shogi.NewAction("7g7f"), nil, shogi.NewAction("3c3d")}
	cases := []struct {
		name    string
		info    shogi.Info
		elapsed time.Duration
		want    string
	}{
		{"cp", shogi.Info{Depth: 3, ScoreCP: -25, Nodes: 5000, PV: pv}, 250 * time.Millisecond,
			"info depth 3 score cp -25 nodes 5000 time 250 nps 20000 pv 7g7f 3c3d"},
		{"mate win", shogi.Info{Depth: 3, ScoreCP: 1048573, Mate: 3, Nodes: 10, PV: pv[:1]}, 10 * time.Millisecond,
			"info depth 3 score mate 3 nodes 10 time 10 nps 1000 pv 7g7f"},
		{"mate lose", shogi.Info{Depth: 2, ScoreCP: -1048574, Mate: -2, Nodes: 10, PV: pv[:1]}, 10 * time.Millisecond,
			"info depth 2 score mate -2 nodes 10 time 10 nps 1000 pv 7g7f"},
		{"under 1ms", shogi.Info{Depth: 1, Nodes: 30, PV: pv[:1]}, 999 * time.Microsecond,
			"info depth 1 score cp 0 nodes 30 time 0 pv 7g7f"},
		{"seldepth and hashfull", shogi.Info{Depth: 3, SelDepth: 9, ScoreCP: 12, Nodes: 5000, HashFull: 42, PV: pv}, 250 * time.Millisecond,
			"info depth 3 seldepth 9 score cp 12 nodes 5000 time 250 nps 20000 hashfull 42 pv 7g7f 3c3d"},
		{"multipv", shogi.Info{Depth: 3, SelDepth: 9, MultiPV: 2, ScoreCP: 12, Nodes: 5000, HashFull: 42, PV: pv}, 250 * time.Millisecond,
			"info depth 3 seldepth 9 multipv 2 score cp 12 nodes 5000 time 250 nps 20000 hashfull 42 pv 7g7f 3c3d"},
		{"no pv", shogi.Info{Depth: 1, Nodes: 30}, time.Millisecond,
			"info depth 1 score cp 0 nodes 30 time 1 nps 30000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shogi.ExportFormatInfo(tc.info, tc.elapsed); got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestParseGoTime(t *testing.T) {
	cases := []struct {
		name string
		args []string
		turn shogi.TurnType
		want time.Duration
	}{
		{"none", nil, shogi.TurnBlack, 0},
		{"infinite", []string{"infinite"}, shogi.TurnBlack, 0},
		{"infinite with clocks", []string{"infinite", "movetime", "70", "btime", "600000", "byoyomi", "30000"}, shogi.TurnBlack, 0},
		{"movetime", []string{"movetime", "1500"}, shogi.TurnBlack, 1500 * time.Millisecond},
		{"movetime first", []string{"movetime", "70", "btime", "600000", "wtime", "600000", "byoyomi", "30000"},
			shogi.TurnBlack, 70 * time.Millisecond},
		{"movetime last", []string{"btime", "600000", "wtime", "600000", "byoyomi", "30000", "movetime", "70"},
			shogi.TurnWhite, 70 * time.Millisecond},
		{"movetime zero", []string{"movetime", "0", "byoyomi", "1000"}, shogi.TurnBlack, 800 * time.Millisecond},
		{"movetime broken", []string{"movetime", "x", "byoyomi", "1000"}, shogi.TurnBlack, 800 * time.Millisecond},
		{"black", []string{"btime", "40000", "wtime", "80000", "binc", "10", "winc", "20"},
			shogi.TurnBlack, 1008 * time.Millisecond},
		{"white", []string{"btime", "40000", "wtime", "80000", "binc", "10", "winc", "20"},
			shogi.TurnWhite, 2016 * time.Millisecond},
		{"increment only", []string{"btime", "0", "wtime", "0", "binc", "5000", "winc", "5000"},
			shogi.TurnBlack, 4 * time.Second},
		{"almost no time", []string{"btime", "30", "wtime", "60000"}, shogi.TurnBlack, time.Millisecond},
		{"all zero", []string{"btime", "0", "wtime", "0", "byoyomi", "0"}, shogi.TurnBlack, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shogi.ExportParseGoTime(tc.args, tc.turn); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// stop を送らなくても、movetime で探索が打ち切られて bestmove が返ること。
// 持ち時間の指定が一緒にあっても movetime が優先されること。
func TestUSIMovetimeCancelsSearch(t *testing.T) {
	for _, cmd := range []string{
		"go movetime 50",
		"go btime 6000000 wtime 6000000 byoyomi 60000 movetime 50",
	} {
		t.Run(cmd, func(t *testing.T) {
			h := startHarness(t, &mockCtxEngine{waitFor: 10 * cleanupTimeout})

			h.send(t, "position startpos")
			start := time.Now()
			h.send(t, cmd)
			h.expect(t, "bestmove 7g7f")
			if d := time.Since(start); d < 50*time.Millisecond {
				t.Errorf("search was cut off too early: %v", d)
			}
		})
	}
}

// 知らないコマンドは読み飛ばし、その後のコマンドにも答えること。
func TestUSIUnknownCommand(t *testing.T) {
	for _, cmd := range []string{"ponderhit", "foo", "foo bar baz"} {
		t.Run(cmd, func(t *testing.T) {
			h := startHarness(t, &engine{})

			h.send(t, cmd)
			h.send(t, "isready")
			h.expect(t, "readyok")
			h.send(t, "quit")
			if err := h.waitFinished(t); err != nil {
				t.Errorf("expected nil error on quit, got %v", err)
			}
		})
	}
}

// 読み飛ばすのは知らないコマンドだけで、受けられない go / position は今までどおりエラーで終わること。
func TestUSIInvalidArgumentsStillFail(t *testing.T) {
	for _, cmd := range []string{"go", "position", "position sfen broken"} {
		t.Run(cmd, func(t *testing.T) {
			h := startHarness(t, &engine{})

			h.send(t, cmd)
			if err := h.waitFinished(t); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

// 何も探索していないときの stop は何も返さず、次の go にも影響しないこと。
func TestUSIStopWithoutSearch(t *testing.T) {
	en, h := startSeq(t)

	//position の前
	h.send(t, "stop")
	h.send(t, "isready")
	h.expect(t, "readyok")

	//position の後、go の前
	h.send(t, "position startpos")
	h.send(t, "stop")
	h.send(t, "isready")
	h.expect(t, "readyok")

	h.send(t, "go infinite")
	c := en.next(t)
	if c.ctx.Err() != nil {
		t.Error("the search is canceled by an earlier stop")
	}
	h.send(t, "stop")
	close(c.release)
	h.expect(t, seqResponse("go", 0))

	//探索が終わった後
	h.send(t, "stop")
	h.send(t, "isready")
	h.expect(t, "readyok")
}
