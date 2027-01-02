package shogi

import (
	"math/rand"
	"testing"
)

// マスごとに、駒を 1 枚ずつ調べて数えた結果と同じこと。
func TestKingEffectsMatchesNaive(t *testing.T) {
	r := rand.New(rand.NewSource(20270107))
	nonzero := 0
	for g := 0; g < 8; g++ {
		start := StartPos
		if g%4 == 3 {
			start = "sfen 4k4/1r5b1/ppppppppp/9/9/9/PPPPPPPPP/1B5R1/LNSG1GSNL b - 1" //先手の玉が無い
		}
		b, err := NewBoard(start)
		if err != nil {
			t.Fatal(err)
		}
		for p := 0; p < 100; p++ {
			for _, turn := range []TurnType{TurnBlack, TurnWhite} {
				own, enemy := b.KingEffects(turn)
				wantOwn, wantEnemy := naiveKingEffects(b, turn, turn), naiveKingEffects(b, turn, turn.Next())
				if own != wantOwn || enemy != wantEnemy {
					t.Fatalf("game %d ply %d %v: got %v %v, want %v %v\n%#v", g, p, turn, own, enemy, wantOwn, wantEnemy, b)
				}
				if enemy[1] > 0 {
					nonzero++
				}
			}
			actions := b.Candidate()
			if len(actions) == 0 {
				break
			}
			a := actions[r.Intn(len(actions))]
			if a.Enemy() != nil && a.Enemy().Type() == King {
				break
			}
			b.Action(a)
		}
	}
	if nonzero < 50 {
		t.Errorf("only %d positions have effects next to the enemy king", nonzero)
	}
}

// naiveKingEffects は、side の駒の利きを、king 側の玉からの距離ごとに数える。
func naiveKingEffects(b *Board, side, king TurnType) (n [KingRings]int) {
	camp := b.camps[side.Index()]
	occ := camp.board
	occ.or(&camp.enemy.board)
	k := b.KingSquare(king)
	if k < 0 {
		return n
	}
	kx, ky := sqXY(k)
	for dst := range 81 {
		x, y := sqXY(dst)
		d := max(x-kx, kx-x, y-ky, ky-y)
		if d >= KingRings {
			continue
		}
		b.PieceSquares(side, func(pt PieceType, sq int) {
			reach := attacks(side, pt, sq, &occ)
			if pt != King && reach.getSq(dst) {
				n[d]++
			}
		})
	}
	return n
}
