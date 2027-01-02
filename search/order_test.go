package search

import (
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
				if a := pick(); !a.Hit() && a.Enemy() == nil {
					s.recordKiller(ply, a)
					s.recordHistory(mover, a, 1+r.Intn(3))
				}
			}
			var ttBest *shogi.Action
			if r.Intn(3) > 0 {
				ttBest = shogi.NewAction(pick().String())
			}

			want := slices.Clone(actions)
			sort.SliceStable(want, func(i, j int) bool {
				return s.heuristicOrderValue(want[i], ttBest, ply, mover) > s.heuristicOrderValue(want[j], ttBest, ply, mover)
			})
			got := slices.Clone(actions)
			s.orderMovesWithHeuristics(got, ttBest, ply, mover)
			if !slices.Equal(got, want) {
				t.Fatalf("%s: got %v, want %v", pos, got, want)
			}
			if ttBest != nil && !got[0].Equal(ttBest) {
				t.Errorf("%s: %s is first, want %s", pos, got[0], ttBest)
			}
		}
	}
}
