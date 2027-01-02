package search

import (
	"context"
	"math/rand"
	"slices"
	"sort"
	"testing"

	"github.com/ShinteLab/engine"
)

// 点数の高い順で、同点なら元の順のままに並ぶこと(比べるたびに点数を計算する素朴な並べ替えと同じ)。
// 順番が変わると、読む手の数も指し手も変わる。
func TestOrderMovesMatchesNaive(t *testing.T) {
	r := rand.New(rand.NewSource(20270104))
	for _, pos := range multiPVPositions {
		b := pvBoard(t, pos)
		actions := b.Candidate()
		for range 20 {
			s := newSearcher(nil)
			ply, mover := 3, b.Turn().Index()
			pick := func() *shogi.Action { return actions[r.Intn(len(actions))] }
			for range 6 {
				if a := pick(); a.Enemy() == nil {
					s.recordKiller(ply, a)
					s.rewardHistory(mover, []*shogi.Action{pick(), pick(), a}, 1+r.Intn(3))
				}
			}
			var ttBest *shogi.Action
			if r.Intn(3) > 0 {
				ttBest = shogi.NewAction(pick().String())
			}

			want := slices.Clone(actions)
			sort.SliceStable(want, func(i, j int) bool {
				return s.heuristicOrderValue(b, want[i], ttBest, ply, mover) > s.heuristicOrderValue(b, want[j], ttBest, ply, mover)
			})
			got := slices.Clone(actions)
			s.orderMovesWithHeuristics(b, got, ttBest, ply, mover)
			if !slices.Equal(got, want) {
				t.Fatalf("%s: got %v, want %v", pos, got, want)
			}
			if ttBest != nil && !got[0].Equal(ttBest) {
				t.Errorf("%s: %s is first, want %s", pos, got[0], ttBest)
			}
		}
	}
}

// 打ち切らせた手だけが上がり、先に読んで外れた静かな手が下がり、取る手には触らないこと。
// 打つ手は駒の種類ごとに分けて覚えること。何度繰り返しても、killer や取る手の点数に届かないこと。
func TestRewardHistory(t *testing.T) {
	s := newSearcher(nil)
	b := pvBoard(t, "sfen 4k4/9/9/9/4p4/4P4/9/9/4K4 b SG 1")
	find := func(m string) *shogi.Action {
		t.Helper()
		a := findAction(b.Candidate(), shogi.NewAction(m))
		if a == nil {
			t.Fatalf("%s is not legal", m)
		}
		return a
	}
	capture, missed, best, other := find("5f5e"), find("S*5d"), find("G*5d"), find("5i5h")
	value := func(a *shogi.Action) int {
		from, to := historyIndex(a)
		return s.history[0][from][to]
	}

	for i := range 10000 {
		s.rewardHistory(0, []*shogi.Action{capture, missed, best}, 1+i%20)
		if v := value(best); v <= 0 || v > historyMax {
			t.Fatalf("round %d: best=%d", i, v)
		}
		if v := value(missed); v >= 0 || v < -historyMax {
			t.Fatalf("round %d: missed=%d", i, v)
		}
	}
	if value(capture) != 0 || value(other) != 0 {
		t.Errorf("capture=%d other=%d, want 0", value(capture), value(other))
	}
	if historyMax >= killer2Value || killer1Value >= captureOrderBase {
		t.Error("history can outrank killers, or killers can outrank captures")
	}
	//外れ続けた後に良くなれば、上がり直すこと
	for range 200 {
		s.rewardHistory(0, []*shogi.Action{best, missed}, 8)
	}
	if value(missed) <= 0 || value(best) >= 0 {
		t.Errorf("missed=%d best=%d after the tables turned", value(missed), value(best))
	}
}

// 損をしない取る手、静かな手、取り返されて損をする手の順に並ぶこと。同じ駒なら安い駒で取る手が先。
func TestCaptureOrder(t *testing.T) {
	//5五の銀は歩で守られていて、歩・飛車で取れる。2四の歩は守られておらず、角で取れる
	b := pvBoard(t, "sfen 4k4/9/9/4p2p1/4s4/4PB3/9/4R4/4K4 b - 1")
	actions := b.Candidate()
	s := newSearcher(nil)
	s.orderMovesWithHeuristics(b, actions, nil, 1, 0)

	at := func(m string) int {
		t.Helper()
		i := slices.IndexFunc(actions, func(a *shogi.Action) bool { return a.String() == m })
		if i < 0 {
			t.Fatalf("%s is not legal: %v", m, actions)
		}
		return i
	}
	pawn, free, quiet := at("5f5e"), at("4f2d"), at("5i4i")
	if !(pawn < free && free < quiet) {
		t.Errorf("order: 5f5e=%d 4f2d=%d 5i4i=%d", pawn, free, quiet)
	}

	//角で取ると、歩で取り返されて損(銀と角の交換)
	losing := at("4f5e")
	if losing <= quiet || losing != len(actions)-1 {
		t.Errorf("the losing capture is at %d of %d, want last", losing, len(actions))
	}
}

// 静止探索は、損をする取る手を読まない(Exact では読む)。評価値は、その局面では変わらない。
func TestQuiesceSkipsLosingCaptures(t *testing.T) {
	//角で取れるのは、歩に守られた歩だけ
	const pos = "sfen 4k4/9/9/4p4/4p4/5B3/9/9/4K4 b - 1"
	run := func(exact bool) (score int, nodes int64) {
		s := newSearcher(nil)
		s.exact = exact
		score = s.quiesce(context.Background(), pvBoard(t, pos), -infScore, infScore, 0, 0, &nodes)
		return score, nodes
	}
	score, nodes := run(false)
	exactScore, exactNodes := run(true)
	if nodes != 1 || exactNodes <= 1 {
		t.Errorf("nodes=%d (Exact %d), want 1 and more", nodes, exactNodes)
	}
	if score != exactScore {
		t.Errorf("score=%d, Exact %d", score, exactScore)
	}
}
