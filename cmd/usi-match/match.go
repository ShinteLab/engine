package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	//続けてこの数の組でエンジンが動かなくなったら、全体を止める
	maxBrokenPairs = 3
	//途中経過を出す間隔
	progressEvery = 10 * time.Second
)

// gameResult は 1 局の結果。
type gameResult struct {
	outcome
	aIsBlack bool
}

// points は A の得点(勝ち 1、引き分け 0.5)。
func (g gameResult) points() float64 {
	switch {
	case g.winner == draw:
		return 0.5
	case (g.winner == 0) == g.aIsBlack:
		return 1
	}
	return 0
}

// pairResult は 1 組の結果。途中で中断されたり、エンジンが動かなくなったりすると 2 局に満たない。
type pairResult struct {
	index int //0 から
	games []gameResult
	err   error  //対局以前の問題(一時フォルダを作れないなど)
	kept  string //エンジンが動かなくなったときに、消さずに残した一時フォルダ
}

func (p pairResult) broken() bool {
	return slices.ContainsFunc(p.games, func(g gameResult) bool { return g.broken() })
}

// match は全部の対局を進める。
type match struct {
	cfg    config
	record io.Writer //棋譜。nil なら書かない
	log    io.Writer //途中経過
	every  time.Duration
	total  tally

	//棋譜は組の順に書く。先に終わった組はここで待たせる
	waiting map[int]pairResult
	next    int
}

func newMatch(cfg config, record, log io.Writer) *match {
	return &match{cfg: cfg, record: record, log: log, every: progressEvery, waiting: map[int]pairResult{}}
}

var errTooManyBroken = fmt.Errorf("%d 組続けてエンジンが動かなくなったので止めました", maxBrokenPairs)

// play は全部の組を指させ、結果を total に集める。ctx がキャンセルされたら、そこまでで戻る。
func (m *match) play(ctx context.Context) error {

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan int)
	go func() {
		defer close(jobs)
		for i := range m.cfg.pairs {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	results := make(chan pairResult)
	var wg sync.WaitGroup
	for range m.cfg.concurrency {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				results <- playPair(ctx, m.cfg, i)
			}
		})
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	ticker := time.NewTicker(m.every)
	defer ticker.Stop()
	broken := 0
	var fail error
	for {
		select {
		case <-ticker.C:
			fmt.Fprintln(m.log, m.total.progress(m.cfg.pairs))
		case r, ok := <-results:
			if !ok {
				m.flush()
				return fail
			}
			m.add(r)
			if r.broken() {
				broken++
			} else if r.err == nil && len(r.games) == 2 {
				broken = 0
			}
			//止めると決めた後も、動いている組が片付くまでは受け取り続ける
			if fail == nil && (r.err != nil || broken >= maxBrokenPairs) {
				if fail = r.err; fail == nil {
					fail = errTooManyBroken
				}
				cancel()
			}
		}
	}
}

// add は 1 組の結果を集計し、書ける棋譜を書く。
func (m *match) add(r pairResult) {
	m.total.add(r)
	for i, g := range r.games {
		if g.broken() || g.reason == reasonIllegal || g.reason == reasonFalseDeclare || g.reason == reasonTime {
			loser := "B"
			if g.points() == 0 {
				loser = "A"
			}
			detail := g.reason
			if g.detail != "" {
				detail += " " + g.detail
			}
			fmt.Fprintf(m.log, "組 %d の %d 局目: %s の%s(%d 手目)\n", r.index+1, i+1, loser, detail, len(g.moves)+1)
		}
	}
	if r.kept != "" {
		fmt.Fprintf(m.log, "組 %d の記録を残しました: %s\n", r.index+1, r.kept)
	}
	m.waiting[r.index] = r
	for {
		r, ok := m.waiting[m.next]
		if !ok {
			return
		}
		m.write(r)
		delete(m.waiting, m.next)
		m.next++
	}
}

// flush は、途中で止まって順番が来なかった棋譜を書く。
func (m *match) flush() {
	for _, i := range slices.Sorted(maps.Keys(m.waiting)) {
		m.write(m.waiting[i])
	}
	clear(m.waiting)
}

// write は棋譜を 1 局 1 行で書く。タブ区切りで、組・A の手番・結果・理由・position の引数。
func (m *match) write(r pairResult) {
	if m.record == nil {
		return
	}
	for _, g := range r.games {
		side, result := "A=後手", "A の負け"
		if g.aIsBlack {
			side = "A=先手"
		}
		switch g.points() {
		case 1:
			result = "A の勝ち"
		case 0.5:
			result = "引き分け"
		}
		fmt.Fprintln(m.record, strings.Join([]string{
			fmt.Sprint(r.index + 1), side, result, g.reason, positionArgs(g.moves),
		}, "\t"))
	}
}

// playPair は同じ序盤から、先後を入れ替えて 2 局指させる。
//
// エンジンは組ごとに起動し直す。どちらかが動かなくなったら、その対局を負けにして組を終える。
func playPair(ctx context.Context, cfg config, index int) (r pairResult) {

	r.index = index
	dir, remove, err := tempDir()
	if err != nil {
		r.err = err
		return r
	}
	//エンジンを終わらせた後(最後)に動く
	defer func() {
		if r.broken() {
			r.kept = dir
			return
		}
		remove()
	}()

	opening := makeOpening(cfg.seed, index, cfg.openingPlies)
	if len(opening) != cfg.openingPlies {
		r.err = errors.New("使える序盤を作れませんでした。-opening-plies を減らしてください")
		return r
	}

	var engines [2]*process //A, B
	for i, pl := range []player{cfg.a, cfg.b} {
		p, err := pl.open(ctx, dir, cfg.moveTimeout)
		if ctx.Err() != nil {
			if p != nil {
				p.close()
			}
			return r
		}
		if err != nil {
			//始める前に動かなくなった。A を先手として、指せなかった側の負けにする
			reason := reasonExited
			if errors.Is(err, errNoResponse) {
				reason = reasonNoResponse
			}
			o := outcome{winner: 1 - i, reason: reason, detail: err.Error(), moves: opening}
			r.games = append(r.games, gameResult{o, true})
			r.err = saveState(dir, cfg, engines, o)
			return r
		}
		defer p.close()
		engines[i] = p
	}

	for _, aIsBlack := range []bool{true, false} {
		players := engines
		if !aIsBlack {
			players = [2]*process{engines[1], engines[0]}
		}
		o, err := playGame(ctx, cfg, players, opening)
		if err != nil {
			if ctx.Err() == nil {
				r.err = err
			}
			return r
		}
		r.games = append(r.games, gameResult{o, aIsBlack})
		if o.broken() {
			r.err = saveState(dir, cfg, engines, o)
			return r
		}
	}
	return r
}
