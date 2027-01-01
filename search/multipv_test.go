package search

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ShinteLab/engine"
)

// 両方が角を持っていて手が多く、読むのに時間がかかる。ほかの局面より 1 段浅く読む。
const bishopsInHand = "startpos moves 7g7f 3c3d 8h2b+ 3a2b"

// 候補の数が少ない・王手されている・詰みがある・駒がぶつかっている局面を混ぜる。
var multiPVPositions = []string{
	shogi.StartPos,
	pvMate3,
	pvMate3 + " moves 9i5i",
	bishopsInHand,
	"startpos moves 2g2f 8c8d 2f2e 8d8e 2e2d 2c2d 2h2d",
	"sfen 4k4/9/9/9/9/9/9/1r7/K8 b - 1",
}

// 探索して、Info を候補の組ごとに分けて返す。
func collectLines(t *testing.T, ctx context.Context, pos string, opt Options) ([][]Info, Result) {
	t.Helper()
	b := pvBoard(t, pos)
	hash := b.Hash()

	var groups [][]Info
	opt.Info = func(i Info) {
		if i.MultiPV <= 1 {
			groups = append(groups, nil)
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], i)
	}
	res, err := BestContext(ctx, b, opt)
	if err != nil {
		t.Fatalf("BestContext() error: %v", err)
	}
	if b.Hash() != hash {
		t.Fatal("the board is not restored after the search")
	}
	return groups, res
}

// 1 組の候補が、順位の順に want 個並び、手が重ならず、読み筋が合法なこと。
func checkGroup(t *testing.T, pos string, group []Info, want int) {
	t.Helper()
	if len(group) != want {
		t.Errorf("got %d lines, want %d", len(group), want)
	}
	seen := map[string]bool{}
	for k, i := range group {
		if i.MultiPV != k+1 {
			t.Errorf("rank=%d, want %d", i.MultiPV, k+1)
		}
		if len(i.PV) == 0 || len(i.PV) > i.Depth {
			t.Fatalf("rank %d depth %d: pv=%v", i.MultiPV, i.Depth, i.PV)
		}
		if i.SelDepth < len(i.PV) {
			t.Errorf("rank %d depth %d: seldepth=%d is shorter than pv=%v", i.MultiPV, i.Depth, i.SelDepth, i.PV)
		}
		if m := i.PV[0].String(); seen[m] {
			t.Errorf("%s appears twice", m)
		} else {
			seen[m] = true
		}
		if i.Nodes != group[0].Nodes || i.HashFull != group[0].HashFull {
			t.Errorf("rank %d: nodes or hashfull differ within a depth", i.MultiPV)
		}
		playPV(t, pos, i.PV)
	}
}

// 1 手ずつ独立に読んだ値と、順位ごとの評価値が一致すること。
func TestMultiPVMatchesIndependentSearch(t *testing.T) {
	for _, pos := range multiPVPositions {
		for _, n := range []int{2, 5, 1000} {
			depth := 3
			if n == 1000 || pos == bishopsInHand {
				depth = 2 //1000 は合法手より多い数。全部の手を読み直すので浅くする
			}
			t.Run(fmt.Sprintf("%s/%d", pos, n), func(t *testing.T) {
				t.Parallel()

				b := pvBoard(t, pos)
				exact := map[string]int{}
				var sorted []int
				for _, a := range b.Candidate() {
					u, ok := b.DoMove(a)
					if !ok {
						t.Fatalf("DoMove(%s) failed", a)
					}
					var nodes int64
					score := -(&searcher{exact: true}).negamax(context.Background(), b, depth-1, 1, -infScore, infScore, &nodes)
					b.UndoMove(u)
					exact[a.String()] = score
					sorted = append(sorted, score)
				}
				slices.Sort(sorted)
				slices.Reverse(sorted)

				groups, res := collectLines(t, context.Background(), pos, Options{Depth: depth, MultiPV: n, Exact: true})
				if len(groups) != depth {
					t.Fatalf("got %d depths, want %d", len(groups), depth)
				}
				last := groups[depth-1]
				checkGroup(t, pos, last, min(n, len(sorted)))
				for k, i := range last {
					if i.ScoreCP != sorted[k] {
						t.Errorf("rank %d: score=%d, want %d", k+1, i.ScoreCP, sorted[k])
					}
					if m := i.PV[0].String(); i.ScoreCP != exact[m] {
						t.Errorf("rank %d: %s score=%d, want %d", k+1, m, i.ScoreCP, exact[m])
					}
					if i.Depth != depth || i.SelDepth < 1 || i.Mate != mateIn(i.ScoreCP) {
						t.Errorf("rank %d: %+v", k+1, i)
					}
				}
				if res.Action.String() != last[0].PV[0].String() || res.Score != last[0].ScoreCP {
					t.Errorf("result=%s %d, want rank 1 %s %d", res.Action, res.Score, last[0].PV[0], last[0].ScoreCP)
				}
				//Nodes は最後の深さの全候補の合計
				if want := last[0].Nodes - groups[depth-2][0].Nodes; res.Nodes != want {
					t.Errorf("Result.Nodes=%d, want %d", res.Nodes, want)
				}
			})
		}
	}
}

// 置換表あり・並列でも、候補の並びが崩れないこと。
func TestMultiPVLines(t *testing.T) {
	for _, pos := range multiPVPositions {
		moves := len(pvBoard(t, pos).Candidate())
		depth := 4
		if pos == bishopsInHand {
			depth = 3
		}
		for _, n := range []int{2, 5} {
			for _, parallel := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/parallel=%v", pos, n, parallel), func(t *testing.T) {
					t.Parallel()
					groups, res := collectLines(t, context.Background(), pos,
						Options{Depth: depth, TT: true, MultiPV: n, Parallel: parallel, Workers: 4})
					if len(groups) != depth {
						t.Fatalf("got %d depths, want %d", len(groups), depth)
					}
					for d, g := range groups {
						checkGroup(t, pos, g, min(n, moves))
						for k, i := range g {
							if i.Depth != d+1 {
								t.Errorf("depth=%d, want %d", i.Depth, d+1)
							}
							if k > 0 && i.ScoreCP > g[k-1].ScoreCP {
								t.Errorf("depth %d: rank %d (%d) is better than rank %d (%d)", d+1, k+1, i.ScoreCP, k, g[k-1].ScoreCP)
							}
						}
					}
					if best := groups[depth-1][0].PV[0]; res.Action.String() != best.String() {
						t.Errorf("result=%s, want rank 1 %s", res.Action, best)
					}
				})
			}
		}
	}
}

// 候補が 1 つのときは、MultiPV を足す前とまったく同じ結果になること。
// 値は MultiPV を足す前のコードで採ったもの。枝刈りを足すとノード数は変わるので、Exact で比べる
// (Exact が枝刈りを全部切れていることも、これで分かる)。
func TestSingleLineIsUnchanged(t *testing.T) {
	for _, tc := range []struct {
		pos    string
		tt     bool
		result string //手 評価値 ノード数
		infos  []string
	}{
		{shogi.StartPos, false, "2h5h 5 2095", []string{
			"1 1 9 0 60 0 [2h5h]",
			"2 4 0 0 258 0 [2h5h]",
			"3 5 5 0 2353 0 [2h5h]",
		}},
		{shogi.StartPos, true, "2h5h 0 4275", []string{
			"1 1 9 0 60 0 [2h5h]",
			"2 4 0 0 258 0 [2h5h 8b5b]",
			"3 5 5 0 3102 0 [2h5h 8b5b 9g9f]",
			"4 7 0 0 7377 0 [2h5h 8b5b 9g9f 9c9d]",
		}},
		{pvMate3, false, "9i5i 1048573 8620", []string{
			"1 2 1615 0 191 0 [9i9a+]",
			"2 6 1610 0 534 0 [9i9a+]",
			"3 11 1048573 3 9154 0 [9i5i]",
		}},
		{pvMate3, true, "9i5i 1048573 13113", []string{
			"1 2 1615 0 191 0 [9i9a+]",
			"2 6 1610 0 534 0 [9i9a+ 6b6c]",
			"3 8 1048573 3 8982 0 [9i5i 5a4a G*5a]",
			"4 12 1048573 3 22095 0 [9i5i 5a4a G*5a]",
		}},
		{bishopsInHand, false, "8g8f 2 78513", []string{
			"1 6 12 0 209 0 [B*5e]",
			"2 9 0 0 1707 0 [B*5e]",
			"3 11 2 0 80220 0 [8g8f]",
		}},
		{bishopsInHand, true, "8g8f 2 79911", []string{
			"1 6 12 0 209 0 [B*5e]",
			"2 9 0 0 1707 0 [B*5e B*5d]",
			"3 11 2 0 81618 2 [8g8f B*5e B*6f]",
		}},
		{"startpos moves 2g2f 8c8d 2f2e 8d8e 2e2d 2c2d 2h2d", false, "8e8f -90 6446", []string{
			"1 4 19 0 109 0 [8b5b]",
			"2 10 -15 0 875 0 [8e8f]",
			"3 11 -90 0 7321 0 [8e8f]",
		}},
		{"startpos moves 2g2f 8c8d 2f2e 8d8e 2e2d 2c2d 2h2d", true, "8e8f -90 15538", []string{
			"1 4 19 0 109 0 [8b5b]",
			"2 10 -15 0 875 0 [8e8f P*2c]",
			"3 11 -90 0 4063 0 [8e8f P*2c 8f8g+]",
			"4 12 -90 0 19601 0 [8e8f P*2c 8f8g+ 2c2b+]",
		}},
	} {
		for _, n := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/tt=%v/%d", tc.pos, tc.tt, n), func(t *testing.T) {
				infos, res := collectInfos(t, tc.pos, Options{Depth: len(tc.infos), TT: tc.tt, MultiPV: n, Exact: true})
				if got := fmt.Sprintf("%s %d %d", res.Action, res.Score, res.Nodes); got != tc.result {
					t.Errorf("result=%q, want %q", got, tc.result)
				}
				for k, i := range infos {
					got := fmt.Sprintf("%d %d %d %d %d %d %v", i.Depth, i.SelDepth, i.ScoreCP, i.Mate, i.Nodes, i.HashFull, i.PV)
					if got != tc.infos[k] || i.MultiPV != 0 {
						t.Errorf("info=%q (multipv %d), want %q", got, i.MultiPV, tc.infos[k])
					}
				}
			})
		}
	}
}

func TestFillLines(t *testing.T) {
	a, b, c, d := shogi.NewAction("7g7f"), shogi.NewAction("2g2f"), shogi.NewAction("5g5f"), shogi.NewAction("9g9f")
	l := func(depth int, actions ...*shogi.Action) []line {
		var rtn []line
		for _, a := range actions {
			rtn = append(rtn, line{action: a, depth: depth})
		}
		return rtn
	}
	for _, tc := range []struct {
		name       string
		lines, old []line
		n          int
		want       string
	}{
		{"足りている", l(5, a, b, c), l(4, c, b, a), 3, "7g7f:5 2g2f:5 5g5f:5"},
		{"1 番手だけ・前と同じ手", l(5, a), l(4, a, b, c), 3, "7g7f:5 2g2f:4 5g5f:4"},
		{"1 番手だけ・前の 2 番手", l(5, b), l(4, a, b, c), 3, "2g2f:5 7g7f:4 5g5f:4"},
		{"1 番手だけ・前に無い手", l(5, d), l(4, a, b, c), 3, "9g9f:5 7g7f:4 2g2f:4"},
		{"2 番手まで", l(5, c, a), l(4, a, b, c), 3, "5g5f:5 7g7f:5 2g2f:4"},
		{"前の深さが無い", l(1, a), nil, 3, "7g7f:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			for _, x := range fillLines(tc.lines, tc.old, tc.n) {
				got += fmt.Sprintf("%s:%d ", x.action, x.depth)
			}
			if got != tc.want+" " {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// 打ち切りがどこで起きても、2 番手以降に途中の値を使わず、候補が重ならないこと。
func TestSearchDepthCanceled(t *testing.T) {
	const n = 3
	b := pvBoard(t, shogi.StartPos)
	actions := b.Candidate()
	prev, _ := newSearcher(nil).searchDepth(context.Background(), b, actions, 2, n, nil)

	//打ち切らずに読んで、Err が呼ばれる回数を数える
	const limit = 1 << 30
	count := &countdownCtx{Context: context.Background(), n: limit}
	full, _ := newSearcher(nil).searchDepth(count, b, actions, 3, n, prev)
	total := limit - count.n

	//全体を 40 か所に分けて打ち切る。0 は始まる前、total は読み終えた後
	counts := map[int]int{} //新しく読めた候補の数ごとの回数
	for i := 0; i <= 40; i++ {
		calls := total * i / 40
		done := false
		ctx := &countdownCtx{Context: context.Background(), n: calls, onCancel: func() { done = true }}
		lines, res := newSearcher(nil).searchDepth(ctx, b, actions, 3, n, prev)
		if !done {
			counts[n]++
			continue
		}
		fresh := 0
		for _, l := range lines {
			if l.depth == 3 {
				fresh++
			}
		}
		counts[fresh]++
		if lines == nil {
			if res.Action != nil {
				t.Fatalf("calls=%d: no line but result=%v", calls, res)
			}
			continue
		}
		if len(lines) != n || res.Action != lines[0].action || res.Score != lines[0].score {
			t.Fatalf("calls=%d: %d lines, result=%v", calls, len(lines), res)
		}
		for k, l := range lines {
			if k < fresh != (l.depth == 3) {
				t.Errorf("calls=%d: rank %d has depth %d", calls, k+1, l.depth)
			}
			//1 番手は途中でもよいが、2 つ目以降が読めているなら全部読み終えた値
			if fresh > 1 && k < fresh && l.score != full[k].score {
				t.Errorf("calls=%d: rank %d score=%d, want %d", calls, k+1, l.score, full[k].score)
			}
			for _, o := range lines[:k] {
				if o.action == l.action {
					t.Errorf("calls=%d: %s appears twice", calls, l.action)
				}
			}
		}
	}
	for fresh := 0; fresh <= n; fresh++ {
		if counts[fresh] == 0 {
			t.Errorf("no cancel left %d new lines: %v", fresh, counts)
		}
	}
}

// 実際に時間で打ち切っても、最後の組が揃っていること。
func TestMultiPVMovetime(t *testing.T) {
	const pos, n = bishopsInHand, 4
	for _, parallel := range []bool{false, true} {
		for ms := 20; ms <= 140; ms += 30 {
			groups, res := collectLines(t, context.Background(), pos, Options{
				Depth: 50, TT: true, MultiPV: n, Parallel: parallel, Workers: 4, Movetime: time.Duration(ms) * time.Millisecond,
			})
			if len(groups) == 0 {
				continue //遅い機械では深さ 1 も終わらないことがある
			}
			last := groups[len(groups)-1]
			if len(groups) == 1 && len(last) < n {
				continue //深さ 1 の途中で打ち切られた。埋める候補がまだ無い
			}
			checkGroup(t, pos, last, n)
			for k, i := range last {
				if i.Depth != last[0].Depth && i.Depth != last[0].Depth-1 {
					t.Errorf("rank %d: depth=%d, rank 1 is %d", k+1, i.Depth, last[0].Depth)
				}
			}
			if res.Action.String() != last[0].PV[0].String() {
				t.Errorf("result=%s, want rank 1 %s", res.Action, last[0].PV[0])
			}
		}
	}
}

// StopAtMate は、1 番手の詰みを証明したら、2 番手以降を待たずにやめること。
func TestMultiPVStopAtMate(t *testing.T) {
	groups, res := collectLines(t, context.Background(), pvMate3, Options{Depth: 5, TT: true, MultiPV: 3, StopAtMate: true})
	last := groups[len(groups)-1]
	if len(groups) != 3 || last[0].Mate != 3 || res.Action.String() != "9i5i" {
		t.Errorf("stopped at depth %d: mate=%d result=%s", len(groups), last[0].Mate, res.Action)
	}
	checkGroup(t, pvMate3, last, 3)
}

// 候補の数ごとの速度。
// 2027-01-02: 1=64.4ms(50350 nodes) / 3=77.8ms(54822) / 5=125.5ms(74860)
func BenchmarkMultiPVDepth5TT(b *testing.B) {
	board, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		b.Fatalf("NewBoard() error: %v", err)
	}
	for _, n := range []int{1, 3, 5} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var nodes int64
			for idx := 0; idx < b.N; idx++ {
				Best(board, Options{Depth: 5, TT: true, MultiPV: n, Info: func(i Info) { nodes = i.Nodes }})
			}
			b.ReportMetric(float64(nodes), "nodes")
		})
	}
}
