package main

import (
	"math"
	"strings"
	"testing"
)

// A の得点の並びから 1 組ずつの結果を作る。
func tallyOf(pairs ...[]float64) tally {
	var t tally
	for i, points := range pairs {
		r := pairResult{index: i}
		for k, p := range points {
			g := gameResult{aIsBlack: k == 0, outcome: outcome{winner: draw, reason: "x"}}
			if p != 0.5 {
				g.winner = 0
				if (p == 1) != g.aIsBlack {
					g.winner = 1
				}
			}
			r.games = append(r.games, g)
		}
		t.add(r)
	}
	return t
}

func TestTally(t *testing.T) {
	g := tallyOf([]float64{1, 1}, []float64{1, 0}, []float64{0.5, 0.5}, []float64{0, 0}, []float64{0})
	if g.win != 3 || g.loss != 4 || g.draw != 2 || g.blackWin != 2 || g.whiteWin != 1 || g.blackGames != 5 || g.whiteGames != 4 {
		t.Errorf("%+v", g)
	}
	if want := 4.0 / 9; math.Abs(g.score()-want) > 1e-9 {
		t.Errorf("score=%v, want %v", g.score(), want)
	}
	//組の得点は 1, 0.5, 0.5, 0(1 局だけの組は除く)。
	//平均 0.5、偏差平方和 0.5、不偏分散 1/6、標準誤差 √(1/6/4) = 0.204124
	if m, ok := g.margin(); !ok || math.Abs(m-1.96*0.2041241) > 1e-6 {
		t.Errorf("margin=%v %v", m, ok)
	}
}

// 2 局を独立とみなすと幅が出てしまう 1 勝 1 敗の組ばかりでは、ばらつきが分からないとすること。
func TestMarginNeedsVariation(t *testing.T) {
	for _, g := range []tally{
		{}, tallyOf([]float64{1, 0}), tallyOf([]float64{1, 0}, []float64{0, 1}, []float64{0.5, 0.5}),
		tallyOf([]float64{1, 1}, []float64{1, 1}),
	} {
		if m, ok := g.margin(); ok {
			t.Errorf("%+v: margin=%v", g, m)
		}
	}
}

func TestRating(t *testing.T) {
	for s, want := range map[float64]float64{0.5: 0, 0.75: 190.8485, 0.25: -190.8485, 10.0 / 11: 400} {
		if got, ok := rating(s); !ok || math.Abs(got-want) > 1e-3 {
			t.Errorf("rating(%v)=%v, want %v", s, got, want)
		}
	}
	for _, s := range []float64{0, 1, -0.2, 1.3} {
		if got, ok := rating(s); ok {
			t.Errorf("rating(%v)=%v, want none", s, got)
		}
	}
}

// どんな成績でも、NaN や無限大を出さないこと。
func TestRatingText(t *testing.T) {
	for _, tc := range []struct {
		g    tally
		want []string
	}{
		{tally{}, []string{"対局がありません"}},
		{tallyOf([]float64{1, 1}), []string{"0% か 100%", "95% 区間は"}},
		{tallyOf([]float64{1, 0}, []float64{1, 0}), []string{"+0(", "同じ得点"}},
		{tallyOf([]float64{1, 1}, []float64{1, 1}, []float64{1, 0}), []string{"+280", "〜 上限なし"}},
		{tallyOf([]float64{0, 0}, []float64{0, 0}, []float64{1, 0}), []string{"-280", "区間 下限なし 〜"}},
		{tallyOf([]float64{1, 1}, []float64{1, 0}, []float64{1, 0}, []float64{1, 0}, []float64{1, 0}, []float64{1, 0}, []float64{1, 0}, []float64{1, 0}),
			//平均 0.5625、標準誤差 0.0625。勝率の区間 0.44〜0.685
			[]string{"+44(95% 区間 -42 〜 +135)"}},
	} {
		got := tc.g.ratingText() + tc.g.progress(10)
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%q has no %q", got, w)
			}
		}
		if strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
			t.Errorf("%q", got)
		}
	}
}
