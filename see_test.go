package shogi

import (
	"math/rand"
	"testing"
)

func seeOf(t *testing.T, pos, move string) int {
	t.Helper()
	b, err := NewBoard(pos)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range b.Candidate() {
		if a.String() == move {
			return b.SEE(a)
		}
	}
	t.Fatalf("%s is not legal in %s", move, pos)
	return 0
}

func TestSEE(t *testing.T) {
	const (
		p, l, s, g, r, b = 200, 600, 1000, 1200, 2000, 1600 //取られたときに開く差(盤と持ち駒)
	)
	for _, tc := range []struct {
		name, pos, move string
		want            int
	}{
		{"ただで取れる", "sfen 4k4/9/9/9/4p4/4P4/9/9/4K4 b - 1", "5f5e", p},
		{"歩で取って歩で取り返される", "sfen 4k4/9/9/4p4/4s4/4P4/9/9/4K4 b - 1", "5f5e", s - p},
		{"飛車で歩を取ると取り返される", "sfen 4k4/9/9/4p4/4p4/9/9/4R4/4K4 b - 1", "5h5e", p - r},
		{"裏の飛車が効く", "sfen 4k4/9/9/4p4/4s4/4L4/9/4R4/4K4 b - 1", "5f5e", s - l + p},
		{"相手は損な取り返しをしない", "sfen 4k4/9/4r4/9/4p4/4P4/9/4R4/4K4 b - 1", "5f5e", p},
		{"玉で取り返される", "sfen 9/4k4/4p4/9/9/9/9/4R4/4K4 b - 1", "5h5c", p - r},
		{"玉で取り返される(成り)", "sfen 9/4k4/4p4/9/9/9/9/4R4/4K4 b - 1", "5h5c+", p + 500 - (1500 + 1000)},
		{"利きがあれば玉では取れない", "sfen 9/4k4/4p4/4S4/9/9/9/4R4/4K4 b - 1", "5d5c", p},
		{"打った駒を取られる", "sfen 4k4/9/9/4p4/9/9/9/9/4K4 b G 1", "G*5e", -g},
		{"取られない所に打つ", "sfen 4k4/9/9/4p4/9/9/9/9/4K4 b G 1", "G*5f", 0},
		{"角の取り合い", "sfen 4k4/9/9/3p5/3b5/9/5B3/9/4K4 b - 1", "4g6e", b - b},
		{"後手番", "sfen 4k4/4r4/9/4p4/4P4/4P4/9/9/4K4 w - 1", "5d5e", p - p + p},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := seeOf(t, tc.pos, tc.move); got != tc.want {
				t.Errorf("SEE(%s) = %d, want %d", tc.move, got, tc.want)
			}
		})
	}
}

// 盤を変えないことと、駒を 1 つずつ本当に動かして数える素朴な計算と同じ値になること。
func TestSEEMatchesNaive(t *testing.T) {
	r := rand.New(rand.NewSource(20270106))
	captures, losing := 0, 0
	for g := 0; g < 12; g++ {
		b, err := NewBoard(StartPos)
		if err != nil {
			t.Fatal(err)
		}
		for p := 0; p < 120; p++ {
			actions := b.Candidate()
			if len(actions) == 0 {
				break
			}
			hash := b.Hash()
			for _, a := range b.Captures() {
				got, want := b.SEE(a), naiveSEE(b, a)
				if got != want {
					t.Fatalf("game %d ply %d: SEE(%s) = %d, want %d\n%#v", g, p, a, got, want, b)
				}
				captures++
				if got < 0 {
					losing++
				}
			}
			if b.computeHash() != hash || b.Hash() != hash {
				t.Fatal("the board changed")
			}
			b.Action(actions[r.Intn(len(actions))])
		}
	}
	if captures < 500 || losing < 50 {
		t.Errorf("not covered: %d captures, %d losing", captures, losing)
	}
}

// naiveSEE は、軽い盤の写しで駒を本当に動かしながら、安い駒から順に取り合わせる。
func naiveSEE(b *Board, a *Action) int {
	nb := b.copyCore()
	gain := 0
	if a.Enemy() != nil {
		gain = exchangeValue(a.Enemy().Type())
	}
	t := nb.MoverType(a)
	if a.Promotes() {
		gain += t.Growth().Value() - t.Value()
	}
	if !nb.actionLite(a) {
		panic("illegal move")
	}
	x, y := a.AfterXY()
	return gain - naiveReply(nb, x, y)
}

// naiveReply は、手番側が (x, y) の駒を取って得られる値(取らないなら 0)。
func naiveReply(b *Board, x, y int) int {
	own := b.camps[b.turn.Index()]
	occ := own.board
	occ.or(&own.enemy.board)
	for _, t := range seeOrder {
		for sq := range 81 {
			if !own.typBoards[t].getSq(sq) {
				continue
			}
			reach := attacks(own.ownTurn, t, sq, &occ)
			if !reach.getSq(squareOf(x, y)) {
				continue
			}
			victim := own.enemy.Get(x, y).Type()
			nb := b.copyCore()
			fx, fy := sqXY(sq)
			a := newMoveAction(newPos(fx, fy), newPos(x, y), false)
			if !nb.actionLite(a) {
				panic("cannot move")
			}
			if t == King && nb.IsCheck(own.ownTurn) {
				return 0
			}
			return max(0, exchangeValue(victim)-naiveReply(nb, x, y))
		}
	}
	return 0
}
