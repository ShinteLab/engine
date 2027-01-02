package shogi_test

import (
	"math/rand"
	"testing"

	"github.com/ShinteLab/engine"
)

func TestAction(t *testing.T) {
	shogi.NewAction("1h1g")
	shogi.NewAction("1g#")
}

// BenchmarkNewAction-20           49494740                25.20 ns/op
func BenchmarkNewAction(b *testing.B) {
	for i := 0; i < b.N; i++ {
		shogi.NewAction("1a1b")
	}
}

// Equal が、文字列で比べた結果といつも同じこと。文字列から作った手(置換表から戻した手など)とも比べる。
func TestActionEqual(t *testing.T) {
	r := rand.New(rand.NewSource(20270104))
	same, drops, promotes := 0, 0, 0
	for g := 0; g < 5; g++ {
		b, err := shogi.NewBoard(shogi.StartPos)
		if err != nil {
			t.Fatal(err)
		}
		for p := 0; p < 150; p++ {
			actions := b.Candidate()
			if len(actions) == 0 {
				break
			}
			x := actions[r.Intn(len(actions))]
			if x.Hit() {
				drops++
			}
			if x.Promotes() {
				promotes++
			}
			parsed := shogi.NewAction(x.String())
			for _, y := range actions {
				want := x.String() == y.String()
				if want {
					same++
				}
				if x.Equal(y) != want || y.Equal(x) != want || parsed.Equal(y) != want || y.Equal(parsed) != want {
					t.Fatalf("%s and %s: want %v", x, y, want)
				}
			}
			if x.Equal(shogi.ResignAction()) || !shogi.ResignAction().Equal(shogi.ResignAction()) {
				t.Fatal("resign")
			}
			b.Action(x)
		}
	}
	if same == 0 || drops == 0 || promotes == 0 {
		t.Errorf("not covered: same=%d drops=%d promotes=%d", same, drops, promotes)
	}
}
