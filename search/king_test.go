package search

import (
	"testing"

	"github.com/ShinteLab/engine"
)

const (
	//相手は初期配置の居玉。違うのは先手の玉の周りだけ
	castleMino    = "sfen lnsgkgsnl/1r5b1/ppppppppp/9/9/9/PPPPPPPPP/1BR2GSK1/LNSG3NL b - 1"
	castleYagura  = "sfen lnsgkgsnl/1r5b1/ppppppppp/9/9/2PP5/PPSGPPPPP/1KG4R1/LN3BSNL b - 1"
	castleNone    = "sfen lnsgkgsnl/1r5b1/ppppppppp/9/9/9/PPPPPPPPP/1B5R1/LNSGKGSNL b - 1"
	castleExposed = "sfen lnsgkgsnl/1r5b1/ppppppppp/9/4K4/9/PPPPPPPPP/1B5R1/LNSG1GSNL b - 1"
	castleInvaded = "sfen lnsgkgsnl/7b1/ppppppppp/9/9/9/PPPPPP1PP/4+r4/LNSGK1SNL b - 1"
)

func kingDiff(t *testing.T, pos string) int {
	t.Helper()
	b := pvBoard(t, pos)
	return kingScore(b, b.Turn()) - kingScore(b, b.Turn().Next())
}

// 囲った玉は居玉より良く、裸の玉と攻め込まれた玉は悪いこと。
func TestKingScoreOrder(t *testing.T) {
	none := kingDiff(t, castleNone)
	if none != 0 {
		t.Errorf("both kings at home: %d, want 0", none)
	}
	for name, pos := range map[string]string{"美濃": castleMino, "矢倉": castleYagura} {
		if got := kingDiff(t, pos); got <= none {
			t.Errorf("%s: %d, want better than an uncastled king (%d)", name, got, none)
		}
	}
	for name, pos := range map[string]string{"裸の玉": castleExposed, "攻め込まれた玉": castleInvaded} {
		if got := kingDiff(t, pos); got >= none-300 {
			t.Errorf("%s: %d, want much worse than %d", name, got, none)
		}
	}
}

// 盤を 180 度回して先後を入れ替えても、手番側から見た評価値が同じこと。
func TestEvalIsSymmetric(t *testing.T) {
	for _, tc := range []struct{ black, white string }{
		{castleMino, "sfen ln3gsnl/1ksg2rb1/ppppppppp/9/9/9/PPPPPPPPP/1B5R1/LNSGKGSNL w - 1"},
		{"sfen 4k4/9/4P4/9/9/9/9/9/4K4 b G 1", "sfen 4k4/9/9/9/9/9/4p4/9/4K4 w g 1"},
		{"sfen 3pk1p2/3p1pp2/9/9/9/9/9/9/R7K b G 1", "sfen k7r/9/9/9/9/9/9/2PP1P3/2P1KP3 w g 1"},
	} {
		if got, want := eval(pvBoard(t, tc.white)), eval(pvBoard(t, tc.black)); got != want {
			t.Errorf("%s: %d, %s: %d", tc.white, got, tc.black, want)
		}
	}
}

// 玉が盤に無い側があっても計算できること(詰将棋では攻方の玉が無い)。
func TestKingScoreWithoutKing(t *testing.T) {
	b := pvBoard(t, "sfen 4k4/9/4P4/9/9/9/9/9/9 b G 1")
	if got := kingPlace(b, shogi.TurnBlack); got != 0 {
		t.Errorf("place=%d, want 0", got)
	}
	if kingScore(b, shogi.TurnBlack) <= 0 {
		t.Error("the pawn attacks the king, but the score is not positive")
	}
}
