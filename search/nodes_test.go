package search

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/ShinteLab/engine"
)

// 探索して、結果と全部の Info を文字列にして返す。
func nodesRun(t *testing.T, pos string, opt Options) (string, Result, int64) {
	t.Helper()
	b := pvBoard(t, pos)
	hash := b.Hash()
	out := ""
	var total int64
	opt.Info = func(i Info) {
		out += fmt.Sprintf("%+v\n", i)
		total = i.Nodes
	}
	res, err := BestContext(context.Background(), b, opt)
	if err != nil {
		t.Fatal(err)
	}
	if b.Hash() != hash {
		t.Fatal("the board is not restored after the search")
	}
	legal := slices.ContainsFunc(b.Candidate(), func(a *shogi.Action) bool { return a.String() == res.Action.String() })
	if !legal {
		t.Fatalf("illegal move %s", res.Action)
	}
	return fmt.Sprintf("%s%s %d %d", out, res.Action, res.Score, res.Nodes), res, total
}

// 逐次では、何ノードで打ち切っても、何度読んでも完全に同じ結果になり、上限を超えないこと。
func TestNodesIsDeterministic(t *testing.T) {
	for _, pos := range []string{shogi.StartPos, pvMate3, bishopsInHand} {
		for _, n := range []int64{1, 2, 59, 60, 61, 500, 1023, 1024, 1025, 4097, 20000} {
			for _, multiPV := range []int{1, 3} {
				opt := Options{Depth: 50, TT: true, Nodes: n, MultiPV: multiPV}
				first, _, total := nodesRun(t, pos, opt)
				if total > n {
					t.Errorf("%s nodes=%d: visited %d", pos, n, total)
				}
				if again, _, _ := nodesRun(t, pos, opt); again != first {
					t.Errorf("%s nodes=%d multipv=%d: results differ\n%s\n%s", pos, n, multiPV, first, again)
				}
			}
		}
	}
}

// 上限まで使い切ること。上限ちょうどで読み終わる探索は打ち切られず、上限なしと同じになること。
func TestNodesStopsExactly(t *testing.T) {
	b := pvBoard(t, shogi.StartPos)
	for _, n := range []int64{1, 777, 5000} {
		s := newSearcher(NewTable(1))
		ctx, cancel := context.WithCancel(context.Background())
		s.limit = newNodeLimit(n, cancel, nil)
		if _, err := iterativeDeepen(ctx, b, b.Candidate(), 50, s, Options{}); err != nil {
			t.Fatal(err)
		}
		if s.nodes != n || ctx.Err() == nil {
			t.Errorf("limit %d: visited %d, ctx=%v", n, s.nodes, ctx.Err())
		}
		cancel()
	}

	free, _, total := nodesRun(t, shogi.StartPos, Options{Depth: 3, TT: true})
	if exact, _, _ := nodesRun(t, shogi.StartPos, Options{Depth: 3, TT: true, Nodes: total}); exact != free {
		t.Errorf("limit = all nodes:\n%s\nwant\n%s", exact, free)
	}
	if less, _, _ := nodesRun(t, shogi.StartPos, Options{Depth: 3, TT: true, Nodes: total - 1}); less == free {
		t.Error("limit = all nodes - 1 did not cut the search off")
	}
}

// 打ち切った後は、途中までの値を置換表に残さないこと。
func TestNodesDoesNotStoreAfterCut(t *testing.T) {
	for _, n := range []int64{100, 1000, 3000} {
		table := NewTable(1)
		var atCut []ttEntry
		ctx, cancel := context.WithCancel(context.Background())
		s := newSearcher(table)
		s.limit = newNodeLimit(n, func() {
			if atCut == nil {
				atCut = slices.Clone(table.entries)
			}
			cancel()
		}, nil)
		s.negamax(ctx, pvBoard(t, shogi.StartPos), 4, 1, -infScore, infScore, &s.nodes)
		if atCut == nil {
			t.Fatalf("n=%d: the search finished before the cut", n)
		}
		if !slices.Equal(table.entries, atCut) {
			t.Errorf("n=%d: the table changed after the cut", n)
		}
	}
}

// 並列では全 worker の合計で止まり、大きくは超えないこと。
func TestNodesParallel(t *testing.T) {
	const workers = 4
	for _, n := range []int64{1, 100, 5000, 50000} {
		searchers := make([]*searcher, workers)
		for w := range searchers {
			searchers[w] = newSearcher(nil)
		}
		every := newNodeLimit(n, nil, searchers).every
		if slack := every * workers; slack > max(n/8, workers) {
			t.Errorf("limit %d: may overrun by %d", n, slack)
		}

		_, _, total := nodesRun(t, shogi.StartPos, Options{Depth: 50, TT: true, Parallel: true, Workers: workers, Nodes: n})
		if over := n + every*workers; total > over {
			t.Errorf("limit %d: visited %d, want at most %d", n, total, over)
		}
	}
}
