package search

import "testing"

// 使う範囲では必ず 1 手以上削り、残りの深さと手の順番が大きいほど減らないこと。
func TestLMRReduction(t *testing.T) {
	for d := lmrMinDepth; d <= 200; d++ {
		for i := lmrMinMoves; i <= 600; i++ {
			r := lmrReduction(d, i)
			if r < 1 {
				t.Fatalf("depth %d move %d: reduction=%d", d, i, r)
			}
			if r < lmrReduction(d-1, i) || r < lmrReduction(d, i-1) && i > lmrMinMoves {
				t.Fatalf("depth %d move %d: reduction=%d is smaller than a neighbour's", d, i, r)
			}
		}
	}
	//変えたら対局で確かめ直すこと
	for _, tc := range []struct{ depth, index, want int }{
		{2, 4, 1}, {2, 100, 2}, {3, 10, 1}, {3, 50, 2}, {5, 50, 3}, {8, 100, 5},
	} {
		if got := lmrReduction(tc.depth, tc.index); got != tc.want {
			t.Errorf("depth %d move %d: %d, want %d", tc.depth, tc.index, got, tc.want)
		}
	}
}

// 枝刈りで読む量が減ること(深く読むほど差は開く。ここでは、効かなくなったことに気付ければよい)。
func TestPruningReducesNodes(t *testing.T) {
	for _, pos := range []string{bishopsInHand, "startpos moves 7g7f 3c3d 2g2f 8c8d"} {
		last := func(exact bool) int64 {
			infos, _ := collectInfos(t, pos, Options{Depth: 4, TT: true, Exact: exact})
			return infos[3].Nodes
		}
		if pruned, exact := last(false), last(true); pruned > exact*9/10 {
			t.Errorf("%s: %d nodes, want at least 10%% fewer than %d", pos, pruned, exact)
		}
	}
}
