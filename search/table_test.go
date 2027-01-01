package search

import (
	"context"
	"errors"
	"slices"
	"testing"
	"unsafe"

	"github.com/ShinteLab/engine"
)

// 使い回す置換表(Table)と、打ち切り・手数の上限のテスト。

func TestNewTableSize(t *testing.T) {
	if got := unsafe.Sizeof(ttEntry{}); got != ttEntrySize {
		t.Fatalf("sizeof(ttEntry)=%d, want %d", got, ttEntrySize)
	}
	for _, tc := range []struct{ mb, entries int }{
		{-1, 1 << 16}, {0, 1 << 16}, {1, 1 << 16}, {2, 1 << 17}, {3, 1 << 17}, {4, 1 << 18},
		{defaultTableMB, 1 << 20}, {31, 1 << 20}, {32, 1 << 21},
	} {
		tt := NewTable(tc.mb)
		if len(tt.entries) != tc.entries || tt.mask != uint64(tc.entries-1) {
			t.Errorf("NewTable(%d): %d entries, mask=%#x, want %d entries", tc.mb, len(tt.entries), tt.mask, tc.entries)
		}
	}
}

// 見本より小さい表でも、使用率が千分率になること。
func TestHashFullSmallTable(t *testing.T) {
	tt := newTable(4)
	for i := uint64(0); i < 8; i++ {
		tt.store(1<<40|i, 1, 0, 0, ttExact, nil)
	}
	if got := tt.hashFull(); got != 500 {
		t.Errorf("half: %d, want 500", got)
	}
	for i := uint64(0); i < 16; i++ {
		tt.store(1<<40|i, 1, 0, 0, ttExact, nil)
	}
	if got := tt.hashFull(); got != 1000 {
		t.Errorf("full: %d, want 1000", got)
	}
}

// 渡した表が探索をまたいで使われ、Clear で最初の状態に戻ること。
func TestTableIsReused(t *testing.T) {
	//初期局面は null move で 1 回目から読む量が少なく、使い回した差が見えにくい
	const pos = "startpos moves 7g7f 3c3d 2g2f 8c8d"
	table := NewTable(1)
	total := func() int64 {
		//TT を立てなくても、渡した表が使われる
		infos, _ := collectInfos(t, pos, Options{Depth: 4, Table: table})
		return infos[len(infos)-1].Nodes
	}
	first := total()
	if table.hashFull() == 0 {
		t.Fatal("the table is not used")
	}
	if second := total(); second >= first/2 {
		t.Errorf("the second search visited %d nodes, the first %d: the table is not reused", second, first)
	}
	table.Clear()
	if got := table.hashFull(); got != 0 {
		t.Errorf("hashfull after Clear: %d, want 0", got)
	}
	if again := total(); again != first {
		t.Errorf("after Clear: %d nodes, want %d", again, first)
	}
}

// 並列でも渡した表を使えること。
func TestTableWithParallel(t *testing.T) {
	table := NewTable(1)
	for range 2 {
		collectInfos(t, shogi.StartPos, Options{Depth: 4, Parallel: true, Workers: 4, Table: table})
	}
	if table.hashFull() == 0 {
		t.Error("the table is not used")
	}
}

// Err を n 回呼ばれたらキャンセル済みになる ctx。なった瞬間に onCancel を 1 回呼ぶ。
type countdownCtx struct {
	context.Context
	n        int
	onCancel func()
}

func (c *countdownCtx) Err() error {
	if c.n > 0 {
		c.n--
		return nil
	}
	if c.onCancel != nil {
		c.onCancel()
		c.onCancel = nil
	}
	return context.Canceled
}

// 打ち切られた後は、途中までの値を置換表に残さないこと。
func TestCancelledSearchDoesNotStore(t *testing.T) {
	for _, n := range []int{0, 100, 500, 1000} {
		table := NewTable(1)
		var atCancel []ttEntry
		ctx := &countdownCtx{Context: context.Background(), n: n, onCancel: func() {
			atCancel = slices.Clone(table.entries)
		}}
		b := pvBoard(t, shogi.StartPos)
		var nodes int64
		newSearcher(table).negamax(ctx, b, 4, 1, -infScore, infScore, &nodes)

		if atCancel == nil {
			t.Fatalf("n=%d: the search finished before the cancel", n)
		}
		if n > 100 && !slices.ContainsFunc(atCancel, func(e ttEntry) bool { return e != ttEntry{} }) {
			t.Errorf("n=%d: nothing was stored before the cancel", n)
		}
		if !slices.Equal(table.entries, atCancel) {
			t.Errorf("n=%d: the table changed after the cancel", n)
		}
	}
}

// 手数の上限で分からなかったことと、詰まないことを区別すること。
func TestMateDepthLimit(t *testing.T) {
	ctx := context.Background()

	_, found, err := Mate(ctx, pvBoard(t, pvMate3), 1)
	if found || !errors.Is(err, ErrMateDepth) {
		t.Errorf("mate in 3, limit 1: found=%v err=%v, want ErrMateDepth", found, err)
	}
	moves, found, err := Mate(ctx, pvBoard(t, pvMate3), 99)
	if !found || err != nil || len(moves) != 3 {
		t.Errorf("mate in 3, limit 99: moves=%v found=%v err=%v", moves, found, err)
	}

	//王手はあるが、全部調べ切れて詰まない局面(王手は金打ちだけで、取られて終わる)
	for _, pos := range []string{shogi.StartPos, "sfen 4k4/9/9/9/9/9/9/9/4K4 b G 1"} {
		moves, found, err = Mate(ctx, pvBoard(t, pos), 99)
		if found || err != nil {
			t.Errorf("%s: moves=%v found=%v err=%v, want a proven no-mate", pos, moves, found, err)
		}
	}
}
