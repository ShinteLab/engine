package search

import (
	"context"
	"testing"

	"github.com/ShinteLab/engine"
)

// null move を使う・使わない場面。
func TestNullMoveCutoffConditions(t *testing.T) {
	const (
		winning = "sfen 4k4/9/9/9/9/9/9/9/4K4 b 2R2B4G 1"  //先手が大きく得
		losing  = "sfen 4k4/9/9/9/9/9/9/9/4K4 w 2R2B4G 1"  //後手から見ると大きく損
		checked = "sfen 4k4/9/9/9/9/9/9/4r4/4K4 b R2B4G 1" //大きく得だが王手されている
	)
	for _, tc := range []struct {
		name        string
		pos         string
		depth, beta int
		exact       bool
		want        bool
	}{
		{"大きく得", winning, nullMoveMinDepth, 0, false, true},
		{"Exact", winning, nullMoveMinDepth, 0, true, false},
		{"残りが浅い", winning, nullMoveMinDepth - 1, 0, false, false},
		{"評価値が beta に届かない", losing, nullMoveMinDepth, 0, false, false},
		{"王手されている", checked, nullMoveMinDepth, 0, false, false},
		{"beta が勝ちの詰み", winning, nullMoveMinDepth, mateThreshold, false, false},
		{"beta が負けの詰み", winning, nullMoveMinDepth, -mateThreshold, false, false},
		{"beta が無限大", winning, nullMoveMinDepth, infScore, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pvBoard(t, tc.pos)
			hash, turn := b.Hash(), b.Turn()
			s := newSearcher(nil)
			s.exact = tc.exact
			var nodes int64
			if got := s.nullMoveCutoff(context.Background(), b, tc.depth, 1, tc.beta, &nodes); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if b.Hash() != hash || b.Turn() != turn {
				t.Error("the board is not restored")
			}
			if s.afterNull {
				t.Error("afterNull is left set")
			}
		})
	}
}

// null move の直後のノードでは、続けて null move をしないこと。
func TestNoConsecutiveNullMoves(t *testing.T) {
	const pos = "sfen 4k4/9/9/9/9/9/9/9/4K4 b 2R2B4G 1"
	count := func(afterNull bool) int64 {
		s := newSearcher(nil)
		s.afterNull = afterNull
		var nodes int64
		if score := s.negamax(context.Background(), pvBoard(t, pos), nullMoveMinDepth, 1, -1, 0, &nodes); score < 0 {
			t.Errorf("afterNull=%v: score=%d, want a fail high", afterNull, score)
		}
		return nodes
	}
	//使えれば、手を 1 つも読まずに済む
	if with, without := count(false), count(true); with >= without {
		t.Errorf("nodes: %d with null move, %d right after one", with, without)
	}
}

// 枝刈りをしても、詰みの手数と、詰みが無い局面の判断は変わらないこと。
// 読む量は初期局面では減る(読む順が変わるので、どの局面でも減るとは限らない)。
func TestNullMoveKeepsMates(t *testing.T) {
	best := collectBest(t, pvMate3)
	for _, tc := range []struct {
		name, pos string
		mate      int
	}{
		{"win in 1", "sfen 4k4/9/4P4/9/9/9/9/9/4K4 b G 1", 1},
		{"win in 3", pvMate3, 3},
		{"lose in 2", pvMate3 + " moves " + best, -2},
		{"no mate", "startpos moves 2g2f 8c8d 2f2e 8d8e 2e2d 2c2d 2h2d", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pruned, _ := collectInfos(t, tc.pos, Options{Depth: 5, TT: true})
			exact, _ := collectInfos(t, tc.pos, Options{Depth: 5, TT: true, Exact: true})
			p, e := pruned[len(pruned)-1], exact[len(exact)-1]
			if p.Mate != tc.mate || e.Mate != tc.mate {
				t.Errorf("mate=%d (Exact %d), want %d", p.Mate, e.Mate, tc.mate)
			}
		})
	}
	pruned, _ := collectInfos(t, shogi.StartPos, Options{Depth: 5, TT: true})
	exact, _ := collectInfos(t, shogi.StartPos, Options{Depth: 5, TT: true, Exact: true})
	if p, e := pruned[4].Nodes, exact[4].Nodes; p >= e {
		t.Errorf("startpos: nodes=%d, want fewer than %d", p, e)
	}
}
