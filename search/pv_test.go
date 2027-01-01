package search

import (
	"context"
	"fmt"
	"testing"

	"github.com/ShinteLab/engine"
)

const pvMate3 = "sfen 3pk1p2/3p1pp2/9/9/9/9/9/9/R7K b G 1"

func pvBoard(t *testing.T, pos string) *shogi.Board {
	t.Helper()
	b, err := shogi.NewBoard(pos)
	if err != nil {
		t.Fatalf("NewBoard(%q) error: %v", pos, err)
	}
	return b
}

// 探索して、各深さの Info と最後の結果を返す。
func collectInfos(t *testing.T, pos string, opt Options) ([]Info, Result) {
	t.Helper()
	b := pvBoard(t, pos)
	hash, turn := b.Hash(), b.Turn()

	var infos []Info
	opt.Info = func(i Info) { infos = append(infos, i) }
	res, err := BestContext(context.Background(), b, opt)
	if err != nil {
		t.Fatalf("BestContext() error: %v", err)
	}
	if len(infos) != opt.Depth {
		t.Fatalf("got %d infos, want %d", len(infos), opt.Depth)
	}
	if b.Hash() != hash || b.Turn() != turn {
		t.Fatal("the board is not restored after the search")
	}
	return infos, res
}

// pv を順に指せること(Move は合法手かを確かめる)。指し終えた局面を返す。
func playPV(t *testing.T, pos string, pv []*shogi.Action) *shogi.Board {
	t.Helper()
	b := pvBoard(t, pos)
	for i, a := range pv {
		if err := b.Move(a); err != nil {
			t.Fatalf("pv[%d]=%s is illegal (pv=%v): %v", i, a, pv, err)
		}
	}
	return b
}

// 読み筋が最善手から始まり、深さを超えず、全部合法に指せること。
func TestPVIsLegal(t *testing.T) {
	positions := []string{
		shogi.StartPos,
		pvMate3,
		"startpos moves 7g7f 3c3d 8h2b+ 3a2b",
		"startpos moves 2g2f 8c8d 2f2e 8d8e 2e2d 2c2d 2h2d",
	}
	modes := []struct {
		name string
		opt  Options
	}{
		{"sequential", Options{Depth: 4, TT: true}},
		{"SMP", Options{Depth: 4, TT: true, Parallel: true, Workers: 4}},
		{"no TT", Options{Depth: 3}},
	}
	for _, m := range modes {
		longest := 0
		for _, pos := range positions {
			infos, res := collectInfos(t, pos, m.opt)
			for _, i := range infos {
				if len(i.PV) < 1 || len(i.PV) > i.Depth {
					t.Errorf("%s %s depth %d: len(pv)=%d", m.name, pos, i.Depth, len(i.PV))
				}
				playPV(t, pos, i.PV)
				longest = max(longest, len(i.PV))
			}
			if last := infos[len(infos)-1]; last.PV[0].String() != res.Action.String() {
				t.Errorf("%s %s: pv starts with %s, want %s", m.name, pos, last.PV[0], res.Action)
			}
		}
		//置換表が無ければ最善手だけ。逐次は結果が決まっているので伸びることも見る
		if m.name == "no TT" && longest != 1 {
			t.Errorf("no TT: longest pv=%d, want 1", longest)
		}
		if m.name == "sequential" && longest != m.opt.Depth {
			t.Errorf("sequential: longest pv=%d, want %d", longest, m.opt.Depth)
		}
	}
}

// 3 手詰めの読み筋が、3 手で詰みまで続くこと。
func TestPVReachesMate(t *testing.T) {
	infos, _ := collectInfos(t, pvMate3, Options{Depth: 4, TT: true})
	for _, i := range infos[2:] {
		if i.Mate != 3 || len(i.PV) != 3 {
			t.Fatalf("depth %d: mate=%d pv=%v, want mate 3 in 3 moves", i.Depth, i.Mate, i.PV)
		}
		b := playPV(t, pvMate3, i.PV)
		if !b.InCheck() || len(b.Candidate()) != 0 {
			t.Errorf("depth %d: pv %v does not end in mate", i.Depth, i.PV)
		}
	}
}

// 最善手の後の手を読む間に置換表が上書きされても、読み筋が短くならないこと。
// 小さい表で深く読むと、探索を終えてからたどったのでは 2 手で切れる。
func TestPVSurvivesOverwrite(t *testing.T) {
	infos, _ := collectInfos(t, shogi.StartPos, Options{Depth: 6, Table: NewTable(1)})
	for _, i := range infos {
		if len(i.PV) != i.Depth {
			t.Errorf("depth %d: len(pv)=%d (pv=%v)", i.Depth, len(i.PV), i.PV)
		}
		playPV(t, shogi.StartPos, i.PV)
	}
}

// 置換表に何が入っていても、読み筋に出るのは確定した値の合法手だけで、盤も元に戻ること。
func TestPVIgnoresUnusableEntries(t *testing.T) {
	cases := []struct {
		name string
		move string
		flag ttFlag
		want int //読み筋の長さ
	}{
		{"exact", "3c3d", ttExact, 2},
		{"lower bound", "3c3d", ttLower, 1},
		{"upper bound", "3c3d", ttUpper, 1},
		{"no piece on the square", "5e5d", ttExact, 1},
		{"opponent's piece", "2g2f", ttExact, 1},
		{"piece not in hand", "G*5e", ttExact, 1},
		{"no move", "", ttExact, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := pvBoard(t, shogi.StartPos)
			best := shogi.NewAction("7g7f")

			next := b.Copy()
			if !next.Action(best) {
				t.Fatal("Action() failed")
			}
			var move *shogi.Action
			if tc.move != "" {
				move = shogi.NewAction(tc.move)
			}
			s := newSearcher(NewTable(defaultTableMB))
			s.tt.store(next.Hash(), 3, 1, 0, tc.flag, move)

			hash, turn := b.Hash(), b.Turn()
			pv := s.principalVariation(b, best, 4)
			if len(pv) != tc.want || pv[0] != best {
				t.Errorf("pv=%v, want %d move(s) from %s", pv, tc.want, best)
			}
			if b.Hash() != hash || b.Turn() != turn {
				t.Error("the board is not restored")
			}
		})
	}
}

// 置換表の手が同じ局面を繰り返していても、千日手で止まること。
func TestPVStopsAtRepetition(t *testing.T) {
	b := pvBoard(t, shogi.StartPos)
	s := newSearcher(NewTable(defaultTableMB))

	cycle := []string{"2h3h", "8b7b", "3h2h", "7b8b"}
	n := b.Copy()
	for _, m := range cycle {
		s.tt.store(n.Hash(), 3, 0, 0, ttExact, shogi.NewAction(m))
		if !n.Action(shogi.NewAction(m)) {
			t.Fatalf("Action(%s) failed", m)
		}
	}

	//初期局面に 4 回目に戻る 12 手目で千日手になる
	pv := s.principalVariation(b, shogi.NewAction(cycle[0]), 100)
	if len(pv) != 12 {
		t.Errorf("len(pv)=%d, want 12 (pv=%v)", len(pv), pv)
	}
}

func TestInfoSelDepth(t *testing.T) {
	//駒がぶつかっていて、静止探索で深さより先まで読む局面
	const pos = "startpos moves 2g2f 8c8d 2f2e 8d8e 2e2d 2c2d 2h2d"
	infos, _ := collectInfos(t, pos, Options{Depth: 3, TT: true})
	deeper := false
	for _, i := range infos {
		if i.SelDepth < i.Depth || i.SelDepth > i.Depth+quiesceMaxPly {
			t.Errorf("depth %d: seldepth=%d", i.Depth, i.SelDepth)
		}
		deeper = deeper || i.SelDepth > i.Depth
	}
	if !deeper {
		t.Error("seldepth never exceeded depth")
	}
}

func TestHashFull(t *testing.T) {
	var none *Table
	if got := none.hashFull(); got != 0 {
		t.Errorf("no TT: %d, want 0", got)
	}

	tt := NewTable(defaultTableMB)
	if got := tt.hashFull(); got != 0 {
		t.Errorf("empty: %d, want 0", got)
	}
	for i := uint64(0); i < 250; i++ {
		tt.store(1<<40|i, 1, 0, 0, ttExact, nil)
	}
	tt.store(1<<40|hashFullSample, 1, 0, 0, ttExact, nil) //見る範囲の外
	if got := tt.hashFull(); got != 250 {
		t.Errorf("got %d, want 250", got)
	}
	for i := uint64(0); i < hashFullSample; i++ {
		tt.store(1<<40|i, 1, 0, 0, ttExact, nil)
	}
	if got := tt.hashFull(); got != 1000 {
		t.Errorf("full: %d, want 1000", got)
	}

	infos, _ := collectInfos(t, shogi.StartPos, Options{Depth: 2})
	if got := infos[1].HashFull; got != 0 {
		t.Errorf("search without TT: %d, want 0", got)
	}
}

// 並列時の Nodes は全 worker の合計で、深さが進むたびに増えること。
//
// 置換表を使わなければ worker0 は逐次探索とまったく同じ手順で読むので、
// 逐次のノード数が worker0 の分になる。ほかの worker がどれだけ読むかは
// 実行のたびに変わるため、上回ることは数回のうち 1 回見えればよい。
func TestParallelNodesIncludeAllWorkers(t *testing.T) {
	seq, seqRes := collectInfos(t, shogi.StartPos, Options{Depth: 4})

	more := false
	for try := 0; try < 10 && !more; try++ {
		par, parRes := collectInfos(t, shogi.StartPos, Options{Depth: 4, Parallel: true, Workers: 4})
		for i := range par {
			if par[i].Nodes < seq[i].Nodes {
				t.Errorf("depth %d: total=%d is less than worker0's %d", par[i].Depth, par[i].Nodes, seq[i].Nodes)
			}
			if i > 0 && par[i].Nodes <= par[i-1].Nodes {
				t.Errorf("depth %d: nodes did not grow: %d -> %d", par[i].Depth, par[i-1].Nodes, par[i].Nodes)
			}
			more = more || par[i].Nodes > seq[i].Nodes
		}
		if parRes.Nodes != seqRes.Nodes {
			t.Errorf("Result.Nodes=%d, want worker0's last depth %d", parRes.Nodes, seqRes.Nodes)
		}
	}
	if !more {
		t.Error("nodes of the other workers are never included")
	}
}

// StopAtMate は、詰みを証明した深さで読むのをやめること。詰みが無ければ最後まで読むこと。
func TestStopAtMate(t *testing.T) {
	best := collectBest(t, pvMate3)
	for _, p := range []struct {
		name, pos  string
		mate, last int
	}{
		{"win in 1", "sfen 4k4/9/4P4/9/9/9/9/9/4K4 b G 1", 1, 1},
		{"win in 3", pvMate3, 3, 3},
		{"lose in 2", pvMate3 + " moves " + best, -2, 2},
		{"no mate", shogi.StartPos, 0, 5},
	} {
		for _, parallel := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/parallel=%v", p.name, parallel), func(t *testing.T) {
				var last Info
				res, err := BestContext(context.Background(), pvBoard(t, p.pos), Options{
					Depth: 5, TT: true, Parallel: parallel, Workers: 4, StopAtMate: true,
					Info: func(i Info) { last = i },
				})
				if err != nil {
					t.Fatal(err)
				}
				if last.Mate != p.mate || res.Score != last.ScoreCP {
					t.Errorf("mate=%d score=%d/%d, want mate %d", last.Mate, res.Score, last.ScoreCP, p.mate)
				}
				//並列ではほかの worker が先に深く読んだ値が入り、早い深さで見つかることがある
				if last.Depth != p.last && !(parallel && p.mate != 0 && last.Depth <= p.last) {
					t.Errorf("stopped at depth %d, want %d", last.Depth, p.last)
				}
			})
		}
	}
}

func collectBest(t *testing.T, pos string) string {
	t.Helper()
	res, err := Best(pvBoard(t, pos), Options{Depth: 4})
	if err != nil {
		t.Fatal(err)
	}
	return res.Action.String()
}

// 読んだ深さより長い詰みでは、やめないこと。
func TestDoneNeedsProof(t *testing.T) {
	for _, tc := range []struct {
		stop         bool
		depth, score int
		want         bool
	}{
		{true, 3, MateScore - 3, true},
		{true, 4, MateScore - 3, true},
		{true, 2, MateScore - 3, false},
		{true, 2, -(MateScore - 2), true},
		{true, 1, -(MateScore - 2), false},
		{true, 9, 5000, false},
		{false, 3, MateScore - 3, false},
	} {
		if got := (Options{StopAtMate: tc.stop}).done(tc.depth, tc.score); got != tc.want {
			t.Errorf("stop=%v depth=%d score=%d: %v, want %v", tc.stop, tc.depth, tc.score, got, tc.want)
		}
	}
}
