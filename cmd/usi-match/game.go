package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/ShinteLab/engine"
	"github.com/ShinteLab/engine/search"
)

// 決着の理由
const (
	reasonResign       = "投了"
	reasonMate         = "詰み"
	reasonDeclare      = "入玉宣言"
	reasonIllegal      = "反則手"
	reasonFalseDeclare = "成立しない入玉宣言"
	reasonPerpetual    = "連続王手の千日手"
	reasonTime         = "時間切れ"
	reasonNoResponse   = "応答なし"
	reasonExited       = "異常終了"
	reasonRepetition   = "千日手"
	reasonMaxPlies     = "手数の上限"
)

// draw は勝者がいないこと。ほかは手番の Index(0=先手、1=後手)。
const draw = -1

// outcome は 1 局の結果。
type outcome struct {
	winner int
	reason string
	detail string   //反則の手など。無ければ空
	moves  []string //序盤も含む全部の手
}

// broken は、対局として成り立たなかった(エンジンが動かなくなった)か。
func (o outcome) broken() bool {
	return o.reason == reasonNoResponse || o.reason == reasonExited
}

func positionArgs(moves []string) string {
	if len(moves) == 0 {
		return shogi.StartPos
	}
	return shogi.StartPos + " " + shogi.Moves + " " + strings.Join(moves, " ")
}

// adjudicate は、手番側に指させる前に決着が付いているかを見る。plies は指した手数。
func adjudicate(b *shogi.Board, plies, maxPlies int) (winner int, reason string, over bool) {

	me := b.Turn().Index()
	switch b.Repetition() {
	case shogi.RepetitionDraw:
		return draw, reasonRepetition, true
	case shogi.RepetitionPerpetualLose:
		//手番側が王手を掛け続けた側
		return 1 - me, reasonPerpetual, true
	}
	if len(b.Candidate()) == 0 {
		return 1 - me, reasonMate, true
	}
	//go nodes ではエンジンが宣言しない(検討とみなすため)ので、こちらで見る
	if b.CanDeclareWin() {
		return me, reasonDeclare, true
	}
	if plies >= maxPlies {
		return draw, reasonMaxPlies, true
	}
	return 0, "", false
}

// playGame は opening の続きを指させる。players は先手・後手の順。
// 中断されたときだけエラーを返す(その対局は無かったことにする)。
func playGame(ctx context.Context, cfg config, players [2]*process, opening []string) (outcome, error) {

	o := outcome{moves: slices.Clone(opening)}
	b, err := shogi.NewBoard(positionArgs(opening))
	if err != nil {
		return o, err
	}
	finish := func(winner int, reason, detail string) (outcome, error) {
		o.winner, o.reason, o.detail = winner, reason, detail
		return o, nil
	}

	for i, p := range players {
		if p.send("usinewgame") != nil {
			if err := p.exitError(ctx); ctx.Err() != nil {
				return o, err
			}
			return finish(1-i, reasonExited, "")
		}
	}

	var clock [2]int64
	if cfg.tc != nil {
		clock = [2]int64{cfg.tc.base, cfg.tc.base}
	}

	for {
		if winner, reason, over := adjudicate(b, len(o.moves), cfg.maxPlies); over {
			return finish(winner, reason, "")
		}

		me := b.Turn().Index()
		goArgs := cfg.goArgs
		if cfg.tc != nil {
			goArgs = fmt.Sprintf("btime %d wtime %d binc %d winc %d", clock[0], clock[1], cfg.tc.inc, cfg.tc.inc)
		}
		move, used, err := players[me].bestmove(ctx, positionArgs(o.moves), goArgs, cfg.moveTimeout)
		switch {
		case ctx.Err() != nil:
			return o, ctx.Err()
		case errors.Is(err, errNoResponse):
			return finish(1-me, reasonNoResponse, "")
		case err != nil:
			return finish(1-me, reasonExited, "")
		}

		if cfg.tc != nil {
			//加算は、これから指す手にも使える(USI の binc の扱い)
			left := clock[me] + cfg.tc.inc - used.Milliseconds()
			if left < 0 {
				return finish(1-me, reasonTime, fmt.Sprintf("%dms 超過", -left))
			}
			clock[me] = left
		}

		switch move {
		case shogi.Resign:
			return finish(1-me, reasonResign, "")
		case shogi.DeclareWin:
			//成立するなら、指させる前に勝ちにしている
			return finish(1-me, reasonFalseDeclare, "")
		}
		a := shogi.NewAction(move)
		if a == nil || b.Move(a) != nil {
			return finish(1-me, reasonIllegal, move)
		}
		o.moves = append(o.moves, a.String())
	}
}

const (
	//序盤の形勢がこれより偏っていたら作り直す(歩 1 枚が 100)
	openingMaxScore = 150
	//何度作り直しても見つからなければ、それまでで一番偏りの小さいものを使う
	openingTries = 300
	//形勢を見る深さ
	openingDepth = 2
)

// makeOpening は seed と組の番号だけから決まる序盤を返す。
// 同じ組の 2 局は先後を入れ替えて同じ序盤から指すので、多少の偏りは打ち消し合う。
func makeOpening(seed uint64, pair, plies int) []string {

	rng := rand.New(rand.NewPCG(seed, uint64(pair)))
	var best []string
	bestScore := -1
	for range openingTries {
		moves, score, ok := tryOpening(rng, plies)
		if !ok {
			continue
		}
		if score <= openingMaxScore {
			return moves
		}
		if bestScore < 0 || score < bestScore {
			best, bestScore = moves, score
		}
	}
	return best
}

// tryOpening は初期局面から plies 手を適当に指し、形勢の偏りを返す。
// 決着が付いた局面と、王手されている局面は使わない。
func tryOpening(rng *rand.Rand, plies int) (moves []string, score int, ok bool) {

	b, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		return nil, 0, false
	}
	moves = make([]string, 0, plies)
	for range plies {
		actions := b.Candidate()
		if len(actions) == 0 {
			return nil, 0, false
		}
		//手の並びが変わっても、同じ種から同じ序盤になるようにする
		slices.SortFunc(actions, func(x, y *shogi.Action) int { return strings.Compare(x.String(), y.String()) })
		a := actions[rng.IntN(len(actions))]
		if !b.Action(a) {
			return nil, 0, false
		}
		moves = append(moves, a.String())
	}
	if _, _, over := adjudicate(b, 0, 1); over || b.InCheck() {
		return nil, 0, false
	}
	res, err := search.Best(b, search.Options{Depth: openingDepth})
	if err != nil {
		return nil, 0, false
	}
	return moves, max(res.Score, -res.Score), true
}
