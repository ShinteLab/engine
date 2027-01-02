package shogi

// 取り合いの計算(SEE: static exchange evaluation)。
//
// 駒を取る手のあと、同じマスで互いに取り返し合ったときの損得を、盤を動かさずに計算する。
// どちらも安い駒から順に使い、損になるなら途中でやめる、と考える。
// 王手・ピン・取り返すときの成りは見ない目安なので、合法手の判定や評価値には使わないこと。

// 取り合いに使う順。取られたときの損が小さい駒から。
var seeOrder = [...]PieceType{
	Pawn, Lance, GrowthPawn, Knight, GrowthLance, Silver, GrowthKnight, GrowthSilver, Gold,
	Bishop, GrowthBishop, Rook, GrowthRook, King,
}

// exchangeValue は駒を取られたときに開く差。盤から消えるうえに、相手の持ち駒になる。
func exchangeValue(t PieceType) int {
	return t.Value() + t.Base().Value()
}

// typeAtSq は sq にある自分の駒の種類を返す。無ければ PieceTypeNotFound。
func (b *CampBoard) typeAtSq(sq int) PieceType {
	for t := range b.typBoards {
		if b.typBoards[t].getSq(sq) {
			return PieceType(t)
		}
	}
	return PieceTypeNotFound
}

// MoverType は a で動かす駒の種類(成る前)を返す。打つ手なら打つ駒。a はこの局面の手であること。
func (b *Board) MoverType(a *Action) PieceType {
	if a.Hit() {
		return a.HitType()
	}
	x, y := a.before.XY()
	return b.camps[b.turn.Index()].typeAtSq(squareOf(x, y))
}

// SEE は a を指して、行き先のマスで取り合いを続けたときの、手番側の損得を返す。
func (b *Board) SEE(a *Action) int {

	own := b.camps[b.turn.Index()]
	occ := own.board
	occ.or(&own.enemy.board)

	x, y := a.after.XY()
	dst := squareOf(x, y)

	//gain[i] は i 手目に取った側の、そこまでの得。取り合いは盤の駒の数だけしか続かない
	var gain [40]int
	if e := a.Enemy(); e != nil {
		gain[0] = exchangeValue(e.Type())
	}

	//今そのマスにいる駒
	on := b.MoverType(a)
	if !a.Hit() {
		bx, by := a.before.XY()
		occ.clear(bx, by)
		if a.growth {
			gain[0] += on.Growth().Value() - on.Value()
			on = on.Growth()
		}
	}

	side := own.enemy
	n := 0
	for n+1 < len(gain) {
		t, sq := side.leastAttacker(dst, &occ)
		if t == PieceTypeNotFound {
			break
		}
		if t == King {
			//相手の利きが残っていれば、玉では取れない
			without := occ
			kx, ky := sqXY(sq)
			without.clear(kx, ky)
			if r, _ := side.enemy.leastAttacker(dst, &without); r != PieceTypeNotFound {
				break
			}
		}
		n++
		gain[n] = exchangeValue(on) - gain[n-1]
		on = t
		sx, sy := sqXY(sq)
		occ.clear(sx, sy)
		side = side.enemy
	}

	//後ろから、取るのをやめたほうが得なら取らない
	for ; n > 0; n-- {
		gain[n-1] = -max(-gain[n-1], gain[n])
	}
	return gain[0]
}

// leastAttacker は dst に利いている自分の駒のうち、一番安いものと、そのマスを返す。
// occ に無い駒(取り合いで使った駒)は数えない。裏に隠れていた走り駒は、前の駒が消えれば見つかる。
func (b *CampBoard) leastAttacker(dst int, occ *BitBoard) (PieceType, int) {
	for _, t := range seeOrder {
		bit := &b.typBoards[t]
		if bit.isZero() {
			continue
		}
		//相手の向きで dst から利きを伸ばせば、dst に利いている駒に当たる
		from := attacks(b.enemy.ownTurn, t, dst, occ)
		from.and(bit)
		from.and(occ)
		if from.isZero() {
			continue
		}
		found := -1
		from.forEach(func(sq int) {
			if found < 0 {
				found = sq
			}
		})
		return t, found
	}
	return PieceTypeNotFound, -1
}
