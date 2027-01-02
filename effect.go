package shogi

import "math/bits"

// 玉の周りの利き(評価関数用)。

// KingRings は KingEffects が数える距離の段数(0〜KingRings-1)。距離は縦横斜めを 1 と数え、
// 玉のいるマスが 0。広げるほど重くなり、盤全体まで広げても強くならなかった(TODO.md の 6)。
const KingRings = 3

// kingRing[sq][d] は、sq からの距離がちょうど d のマス。
var kingRing [81][KingRings]BitBoard

func init() {
	for k := range 81 {
		kx, ky := sqXY(k)
		for sq := range 81 {
			x, y := sqXY(sq)
			d := max(x-kx, kx-x, y-ky, ky-y)
			if d < KingRings {
				kingRing[k][d].setSq(sq)
			}
		}
	}
}

// KingSquare は手番 t の玉のマス番号(0〜80)を返す。盤に無ければ -1。
func (b *Board) KingSquare(t TurnType) int {
	for w, word := range b.camps[t.Index()].typBoards[King].board {
		if word != 0 {
			return w*64 + bits.TrailingZeros64(word)
		}
	}
	return -1
}

// KingEffects は、手番 t の駒の利きの数を、自分の玉からの距離ごと(own)と、相手の玉からの
// 距離ごと(enemy)に数える。1 つのマスに 2 枚が利いていれば 2 と数える。
// 玉自身の利きは、どこにいてもほぼ同じなので数えない。玉が盤に無い側は 0 のまま。
func (b *Board) KingEffects(t TurnType) (own, enemy [KingRings]int) {

	camp := b.camps[t.Index()]
	occ := camp.board
	occ.or(&camp.enemy.board)

	ownKing, enemyKing := b.KingSquare(t), b.KingSquare(t.Next())

	for i := range camp.typBoards {
		pt := PieceType(i)
		if pt == King {
			continue
		}
		for w, word := range camp.typBoards[i].board {
			for ; word != 0; word &= word - 1 {
				a := attacks(t, pt, w*64+bits.TrailingZeros64(word), &occ)
				if ownKing >= 0 {
					countRings(&own, &a, &kingRing[ownKing])
				}
				if enemyKing >= 0 {
					countRings(&enemy, &a, &kingRing[enemyKing])
				}
			}
		}
	}
	return own, enemy
}

func countRings(n *[KingRings]int, a *BitBoard, rings *[KingRings]BitBoard) {
	for d := range rings {
		n[d] += bits.OnesCount64(a.board[0]&rings[d].board[0]) + bits.OnesCount64(a.board[1]&rings[d].board[1])
	}
}
