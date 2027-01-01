package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
)

// tally は A から見た成績。
type tally struct {
	win, loss, draw        int
	blackWin, whiteWin     int //A が先手・後手で勝った数
	blackGames, whiteGames int
	pairs                  []float64 //2 局とも終わった組の得点(0〜1)
	reasons                map[string]int
}

func (t *tally) add(r pairResult) {
	if t.reasons == nil {
		t.reasons = map[string]int{}
	}
	sum := 0.0
	for _, g := range r.games {
		p := g.points()
		sum += p
		switch p {
		case 1:
			t.win++
			if g.aIsBlack {
				t.blackWin++
			} else {
				t.whiteWin++
			}
		case 0:
			t.loss++
		default:
			t.draw++
		}
		if g.aIsBlack {
			t.blackGames++
		} else {
			t.whiteGames++
		}
		t.reasons[g.reason]++
	}
	if len(r.games) == 2 {
		t.pairs = append(t.pairs, sum/2)
	}
}

func (t *tally) games() int { return t.win + t.loss + t.draw }

// score は A の勝率(引き分けは半分)。1 局も無ければ NaN ではなく 0.5 を返す。
func (t *tally) score() float64 {
	if t.games() == 0 {
		return 0.5
	}
	return (float64(t.win) + float64(t.draw)/2) / float64(t.games())
}

// margin は勝率の 95% 区間の幅(片側)。求められなければ false。
//
// 同じ序盤を先後入れ替えて指した 2 局は独立ではない(先手が勝ちやすい序盤なら 1 勝 1 敗に
// なりやすい)。1 局ずつ独立とみなすと区間を誤るので、組の得点のばらつきから求める。
func (t *tally) margin() (float64, bool) {
	n := float64(len(t.pairs))
	if n < 2 {
		return 0, false
	}
	mean := 0.0
	for _, p := range t.pairs {
		mean += p / n
	}
	ss := 0.0
	for _, p := range t.pairs {
		ss += (p - mean) * (p - mean)
	}
	if ss < 1e-12 {
		//どの組も同じ得点。ばらつきが無いのではなく、分かっていない
		return 0, false
	}
	return 1.96 * math.Sqrt(ss/(n-1)/n), true
}

// rating は勝率 s をレーティングの差に直す。0 と 1 では有限の値にならないので false。
func rating(s float64) (float64, bool) {
	if s <= 0 || s >= 1 {
		return 0, false
	}
	return 400 * math.Log10(s/(1-s)), true
}

// signed は符号付きの整数にする(-0 は出さない)。
func signed(r float64) string { return fmt.Sprintf("%+d", int(math.Round(r))) }

// ratingText は「+35 (95% 区間 +3 〜 +68)」の形にする。
func (t *tally) ratingText() string {

	s := t.score()
	center := "勝率が 0% か 100% なので求められません"
	if t.games() == 0 {
		return "対局がありません"
	}
	if r, ok := rating(s); ok {
		center = signed(r)
	}
	m, ok := t.margin()
	if !ok {
		return center + "(95% 区間は、組が少ないか、どの組も同じ得点なので求められません)"
	}
	lo, hi := "下限なし", "上限なし"
	if r, ok := rating(s - m); ok {
		lo = signed(r)
	}
	if r, ok := rating(s + m); ok {
		hi = signed(r)
	}
	return fmt.Sprintf("%s(95%% 区間 %s 〜 %s)", center, lo, hi)
}

// progress は途中経過の 1 行。
func (t *tally) progress(pairs int) string {
	return fmt.Sprintf("%d/%d 局: A の %d 勝 %d 敗 %d 分、勝率 %.1f%%、レーティング差 %s",
		t.games(), pairs*2, t.win, t.loss, t.draw, t.score()*100, t.ratingText())
}

// print は最後の結果を出す。
func (t *tally) print(w io.Writer, cfg config) {

	limit := "go " + cfg.goArgs
	if cfg.tc != nil {
		limit = fmt.Sprintf("持ち時間 %dms + %dms", cfg.tc.base, cfg.tc.inc)
	}
	fmt.Fprintf(w, "A: %s\nB: %s\n", cfg.a.describe(), cfg.b.describe())
	fmt.Fprintf(w, "条件: %s、序盤 %d 手(種 %d)、%d 手で引き分け\n\n", limit, cfg.openingPlies, cfg.seed, cfg.maxPlies)
	fmt.Fprintf(w, "対局数        %d\n", t.games())
	if t.games() == 0 {
		return
	}
	fmt.Fprintf(w, "A の成績      %d 勝 %d 敗 %d 分(先手で %d/%d 勝、後手で %d/%d 勝)\n",
		t.win, t.loss, t.draw, t.blackWin, t.blackGames, t.whiteWin, t.whiteGames)
	fmt.Fprintf(w, "A の勝率      %.1f%%(引き分けは半分)\n", t.score()*100)
	fmt.Fprintf(w, "レーティング差 %s\n", t.ratingText())

	names := slices.SortedFunc(maps.Keys(t.reasons), func(a, b string) int {
		return cmp.Or(cmp.Compare(t.reasons[b], t.reasons[a]), cmp.Compare(a, b))
	})
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = fmt.Sprintf("%s %d", n, t.reasons[n])
	}
	fmt.Fprintf(w, "決着の理由    %s\n", strings.Join(parts, "、"))
}

func (p player) describe() string {
	s := p.name + "  " + p.path
	for _, o := range p.options {
		s += fmt.Sprintf("  %s=%s", o.name, o.value)
	}
	return s
}
