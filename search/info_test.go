package search_test

import (
	"testing"

	"github.com/ShinteLab/engine"
	"github.com/ShinteLab/engine/search"
)

func TestMateIn(t *testing.T) {
	cases := []struct{ score, want int }{
		{0, 0},
		{7130, 0},
		{-7130, 0},
		{search.MateScore - 1, 1},
		{search.MateScore - 3, 3},
		{-(search.MateScore - 2), -2},
		{-(search.MateScore - 4), -4},
	}
	for _, tc := range cases {
		if got := search.ExportMateIn(tc.score); got != tc.want {
			t.Errorf("mateIn(%d) = %d, want %d", tc.score, got, tc.want)
		}
	}
}

// 逐次・Lazy SMP のどちらでも、最後の Info に詰みまでの手数が符号付きで入ること。
// Nodes は深さ 1 からの合計なので、深さが進むたびに増えること。
func TestInfoMate(t *testing.T) {
	const mate3 = "sfen 3pk1p2/3p1pp2/9/9/9/9/9/9/R7K b G 1"

	//3 手詰めの初手を指した局面 = 手番側が 2 手で詰まされる局面
	b, err := shogi.NewBoard(mate3)
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}
	res, err := search.Best(b, search.Options{Depth: 4})
	if err != nil {
		t.Fatalf("Best() error: %v", err)
	}
	lose := mate3 + " moves " + res.Action.String()

	positions := []struct {
		name, pos string
		want      int
	}{
		{"win in 1", "sfen 3pkp3/3s1s3/4S4/9/9/9/9/9/9 b G 1", 1},
		{"win in 3", mate3, 3},
		{"lose in 2", lose, -2},
		{"no mate", shogi.StartPos, 0},
	}
	modes := []struct {
		name string
		opt  search.Options
	}{
		{"sequential", search.Options{Depth: 4}},
		{"sequential TT", search.Options{Depth: 4, TT: true}},
		{"SMP", search.Options{Depth: 4, TT: true, Parallel: true, Workers: 4}},
	}

	for _, p := range positions {
		for _, m := range modes {
			t.Run(p.name+"/"+m.name, func(t *testing.T) {
				b, err := shogi.NewBoard(p.pos)
				if err != nil {
					t.Fatalf("NewBoard() error: %v", err)
				}

				var infos []search.Info
				opt := m.opt
				opt.Info = func(i search.Info) { infos = append(infos, i) }
				res, err := search.BestContext(t.Context(), b, opt)
				if err != nil {
					t.Fatalf("BestContext() error: %v", err)
				}
				if len(infos) != opt.Depth {
					t.Fatalf("got %d infos, want %d", len(infos), opt.Depth)
				}

				last := infos[len(infos)-1]
				if last.Mate != p.want {
					t.Errorf("Mate = %d, want %d (score=%d)", last.Mate, p.want, last.ScoreCP)
				}
				if last.ScoreCP != res.Score {
					t.Errorf("ScoreCP = %d, want %d", last.ScoreCP, res.Score)
				}
				for i := 1; i < len(infos); i++ {
					if infos[i].Nodes <= infos[i-1].Nodes {
						t.Errorf("Nodes did not grow: depth %d = %d, depth %d = %d",
							infos[i-1].Depth, infos[i-1].Nodes, infos[i].Depth, infos[i].Nodes)
					}
				}
			})
		}
	}
}
