package search

import "github.com/ShinteLab/engine"

// 玉の守りの評価。
//
// 玉の周りのマスに、味方の利きが多いほど良く、相手の利きが多いほど悪いとみなす。金銀で固めた玉は高く、
// 攻め込まれた玉は低くなる。利きだけでは「その場の堅さ」しか分からず、初期配置の居玉が美濃より高く
// なってしまうので、戦場から遠い良さを玉の位置の点数で足す。
//
// 値は手で決めたもの。変えたら usi-match で確かめること。

var (
	//玉からの距離ごとの、利き 1 つの点数(歩 1 枚が 100)を 16 倍したもの
	kingDefense [shogi.KingRings]int //自玉の周りの、味方の利き
	kingAttack  [shogi.KingRings]int //相手玉の周りの、味方の利き
)

func init() {
	for d := range shogi.KingRings {
		kingDefense[d] = 75 * 16 / (d + 1)
		kingAttack[d] = 107 * 16 / (d + 1)
	}
}

// kingHome は、自陣にいる玉の位置の点数。[一番下の段からの段数][centerness(端が 0、中央が 4)]。
// 中央は戦場に近く、端に寄るほど攻めが遠い。
var kingHome = [3][5]int{
	{340, 320, 200, 80, 0},
	{300, 320, 200, 80, 0},
	{120, 130, 90, 40, 0},
}

// kingScore は手番 t から見た、自玉の守りと相手玉への攻めの点数を返す。
func kingScore(b *shogi.Board, t shogi.TurnType) int {
	own, enemy := b.KingEffects(t)
	sum := 0
	for d := range own {
		sum += own[d]*kingDefense[d] + enemy[d]*kingAttack[d]
	}
	return sum/16 + kingPlace(b, t)
}

// kingPlace は手番 t の玉の位置の点数を返す。自陣の外と、玉が盤に無いときは 0。
func kingPlace(b *shogi.Board, t shogi.TurnType) int {
	sq := b.KingSquare(t)
	if sq < 0 {
		return 0
	}
	if t == shogi.TurnWhite {
		sq = 80 - sq
	}
	x, y := pstXY(sq)
	row := 9 - y
	if row >= len(kingHome) {
		return 0
	}
	return kingHome[row][centerness(x)]
}
