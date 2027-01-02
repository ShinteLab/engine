// Package search は shogi パッケージの Board を対象にした
// Negamax + αβ 枝刈り + 反復深化による簡易な指し手探索を提供する。
package search

import (
	"cmp"
	"context"
	"errors"
	"math"
	"runtime"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ShinteLab/engine"
)

// 反復深化の各深さ完了時に呼ばれる情報コールバック向けの構造体。
// Options.MultiPV が 2 以上なら、1 つの深さにつき候補の数だけ、順位の順に呼ばれる。
type Info struct {
	Depth    int // この候補を読んだ深さ。打ち切られた深さでは、候補ごとに違うことがある
	SelDepth int // この候補の探索で到達した最大の手数(静止探索を含む。Parallel 時は worker0 の分)
	MultiPV  int // 候補の順位(1 が最善)。Options.MultiPV が 2 以上のときだけ入る。それ以外は 0
	ScoreCP  int
	Nodes    int64           // 深さ 1 からの合計(Parallel 時は全 worker の合計。候補ごとではない)
	PV       []*shogi.Action // 読み筋。1 手目は候補の手で、続きは置換表から復元する(置換表なしなら 1 手)
	Mate     int             // 詰みまでの手数。正=手番側の勝ち、負=負け、0=詰みではない
	HashFull int             // 置換表の使用率(千分率。置換表なしなら 0)
}

// line は 1 つの深さで読んだ候補 1 つ。
type line struct {
	action   *shogi.Action
	score    int
	depth    int
	selDepth int
	pv       []*shogi.Action
}

// 探索オプション
type Options struct {
	Depth    int  // 探索深さ(0以下の場合は3を使う)
	Parallel bool // Lazy SMP(複数workerが共有TTを使って同じ局面を探索)を行うか
	Workers  int  // Parallel時のworker数(0以下ならruntime.NumCPU()と8の小さい方)
	TT       bool // 置換表を使うか(ゼロ値=false で無効)。探索ごとに 16MB の表を作る

	// 使い回す置換表。渡せば TT の値によらずこれを使い、中身は消さずに残す。
	// 前の探索の結果も使うので、関係の無い局面に移るときは Clear すること。
	Table *Table

	// 候補の手をいくつ読むか。0 と 1 は最善手だけ。合法手より多ければ合法手の数になる。
	// 2 番手以降も正確な評価値を付けるため、増やした分だけ同じ時間で読める深さは浅くなる。
	MultiPV int

	// 最善手で勝ち負けの詰みを証明できたら、それより深くは読まずに返す。
	// MultiPV が 2 以上でも、2 番手以降の詰みは待たない。
	StopAtMate bool

	// 結果が変わりうる枝刈り(null move・LMR)を使わず、αβ だけで読む。遅いので検証用。
	// 枝刈りをすると、1 手ずつ独立に読んだ値などとは一致しなくなる。
	Exact bool

	// 読むノード数の上限。0 は無制限。Parallel でなければ、ちょうどこの数で打ち切るので、
	// 同じ局面・同じ置換表から読めば、実行のたびに同じ結果になる。
	// Parallel なら全 worker の合計で見る(worker ごとにときどき数えるので、少し超える)。
	Nodes int64

	Movetime time.Duration // 0=無制限。指定時は BestContext 内で ctx に deadline を重ねる
	Info     func(Info)    // 反復深化の各深さ完了時に、候補の数だけ呼ばれる(nilなら未使用)
}

// この探索で使う置換表。使わないなら nil。
func (o Options) table() *Table {
	if o.Table != nil {
		return o.Table
	}
	if o.TT {
		return NewTable(defaultTableMB)
	}
	return nil
}

// 候補をいくつ読むか。
func (o Options) lineCount(actions []*shogi.Action) int {
	return min(max(o.MultiPV, 1), len(actions))
}

// 1 つの深さの候補を、順位の順に Info へ渡す。nodes は深さ 1 からの合計。
func (o Options) report(lines []line, nodes int64, tt *Table) {
	if o.Info == nil {
		return
	}
	hashFull := tt.hashFull()
	for i, l := range lines {
		info := Info{
			Depth:    l.depth,
			SelDepth: l.selDepth,
			ScoreCP:  l.score,
			Nodes:    nodes,
			PV:       l.pv,
			Mate:     mateIn(l.score),
			HashFull: hashFull,
		}
		if o.MultiPV >= 2 {
			info.MultiPV = i + 1
		}
		o.Info(info)
	}
}

// 深さ depth の結果 score で、読むのをやめてよいか。
// 深さ depth では depth 手以内の詰みをほぼ調べ終えているので、それ以内の詰みが出たらやめてよい
// (null move で見落とすことがあるのは「まだ詰みを見つけていない」ほうだけで、出た詰みは正しい)。
// 置換表や静止探索から出た depth より長い詰みは、もっと短い詰みが残りうるのでやめない。
func (o Options) done(depth, score int) bool {
	m := mateIn(score)
	return o.StopAtMate && m != 0 && max(m, -m) <= depth
}

// 探索結果
type Result struct {
	Action *shogi.Action
	Score  int
	Nodes  int64 // 訪問ノード数(最後に完了した深さの、全部の候補の分)
}

// 合法手が1つも無い(詰み/ステイルメイト相当)場合に返すエラー
var ErrNoMoves = errors.New("search: no legal moves")

// Material の最大値より十分大きい詰みスコアの基準値
const MateScore = 1 << 20

// 内部でのαβ初期窓の上下限(詰みスコアより広く取る)
const infScore = MateScore + 1

// ctx.Err() を確認するノード数間隔
const cancelCheckInterval = 1024

// killer手を記録するply(ルートからの手数)の上限。
// これを超えるplyでは記録・参照をスキップする(安全側に倒す)。
const maxKillerPly = 128

// 1回の探索インスタンス(BestContext呼び出し1回、またはルート並列時は
// goroutine 1つ)が持つ可変状態。置換表・killer手・historyテーブルは
// 反復深化の各深さを通じて使い回すが、並列ルート間では共有しない
// (goroutineごとに newSearcher する)。
type searcher struct {
	//訪問ノード数(深さ 1 からの合計)。書くのは持ち主の goroutine だけだが、
	//Lazy SMP では worker0 が合計を出すために読むので atomic に扱う。
	//atomic の整列のため先頭に置く。
	nodes int64

	tt *Table

	//ノード数の上限。無ければ nil
	limit *nodeLimit

	//Options.Exact
	exact bool

	//次に入るノードが null move の直後か。入ったノードが読んですぐ戻す
	afterNull bool

	//今の候補の探索で到達した最大の ply。searchRoot の始めに戻す
	selDepth int

	//今の候補の読み筋。searchRoot が最善手を決めるたびに控える
	pv []*shogi.Action

	//ply毎の killer 手(beta カットを起こした捕獲でも ttBest でもない手)。
	//同一手の重複記録はしない。
	killer [maxKillerPly][2]*shogi.Action

	//手番Index × 移動元sq × 移動先sq の点数(historyIndex)。読みを打ち切らせた静かな手ほど高い。
	//打つ手は、移動元の代わりに駒の種類で分ける(81 から先の 7 行)。
	history [2][81 + 7][81]int

	//並べ替えの作業領域。並べ終えてから次の深さへ進むので、1 つを使い回せる
	orderBuf []scoredAction
}

func newSearcher(tt *Table) *searcher {
	return &searcher{tt: tt}
}

// nodeLimit は Options.Nodes の上限。達したら ctx をキャンセルするので、
// その後の扱い(途中の値を捨てる・置換表に残さない)は時間切れや stop と同じになる。
type nodeLimit struct {
	max    int64
	cancel context.CancelFunc

	//並列のときだけ使う。合計を見る相手と、何ノードごとに見るか。
	//毎回見ると、ほかの worker のカウンタを読む分だけ遅くなる
	all   []*searcher
	every int64
}

// newNodeLimit は探索ごとの上限を作る。all は並列なら全 worker、逐次なら nil。
func newNodeLimit(max int64, cancel context.CancelFunc, all []*searcher) *nodeLimit {
	l := &nodeLimit{max: max, cancel: cancel, all: all}
	if len(all) > 0 {
		//小さい上限で大きく超えないように、上限に合わせて細かく見る
		l.every = min(cancelCheckInterval, max/int64(len(all)*16)+1)
	}
	return l
}

// reached は、n ノードを読み終えた searcher が次のノードに進んではいけないかを返す。
// 数える前に見るので、逐次ではノード数が上限を超えない。キャンセルは同期的に効く。
func (l *nodeLimit) reached(n int64) bool {
	if n >= l.max || (l.all != nil && n%l.every == 0 && totalNodes(l.all) >= l.max) {
		l.cancel()
		return true
	}
	return false
}

// ply まで読んだことを記録する。
func (s *searcher) reach(ply int) {
	if ply > s.selDepth {
		s.selDepth = ply
	}
}

// 全 worker の訪問ノード数の合計。探索中の worker の分も入る。
func totalNodes(searchers []*searcher) int64 {
	var sum int64
	for _, s := range searchers {
		sum += atomic.LoadInt64(&s.nodes)
	}
	return sum
}

// 最善手 best から置換表をたどり、読み筋を最大 depth 手まで復元する。
//
// 使うのは値が確定した(ttExact)エントリの手だけで、無ければそこで止める。
// 置換表は上書きされ、ハッシュの衝突もありうるので、取り出した手は必ず
// その局面の合法手と照合する。b は抜けるときに元へ戻す。
func (s *searcher) principalVariation(b *shogi.Board, best *shogi.Action, depth int) []*shogi.Action {

	pv := []*shogi.Action{best}
	if s.tt == nil {
		return pv
	}

	var undos []shogi.Undo
	defer func() {
		for i := len(undos) - 1; i >= 0; i-- {
			b.UndoMove(undos[i])
		}
	}()

	for len(pv) < depth {

		u, ok := b.DoMove(pv[len(pv)-1])
		if !ok {
			break
		}
		undos = append(undos, u)

		if b.Repetition() != shogi.RepetitionNone {
			break
		}

		next := findAction(b.Candidate(), s.tt.exactMove(b.Hash()))
		if next == nil {
			break
		}
		pv = append(pv, next)
	}

	return pv
}

// actions の中から a と同じ手を探す。無ければ nil。
func findAction(actions []*shogi.Action, a *shogi.Action) *shogi.Action {
	if a == nil {
		return nil
	}
	for _, c := range actions {
		if c.Equal(a) {
			return c
		}
	}
	return nil
}

// Best は BestContext(context.Background(), b, opt) の薄いラッパ。
func Best(b *shogi.Board, opt Options) (Result, error) {
	return BestContext(context.Background(), b, opt)
}

// BestContext は現局面の最善手を Negamax + αβ + 反復深化で探索して返す。
// ctx がキャンセルされた場合、探索を打ち切って「完了した最後の深さの結果」
// (それすら無ければ先頭手)を返す。必ず有効な Action を返す(合法手が
// 1つも無い場合を除く)。
//
// opt.Movetime > 0 の場合、ctx に対して deadline を重ねる。
// opt.Nodes > 0 の場合、そのノード数を読んだところで ctx のキャンセルと同じように打ち切る。
// opt.TT が true の場合、置換表を使う(opt.Table があればそれを使い回す)。
// opt.Parallel が true の場合、Lazy SMP(opt.Workers 個の worker が
// 同一の共有置換表を使って同じルート局面を独立に反復深化探索する。
// worker0 が主で、その結果・Info コールバックのみを採用する)で探索する。
// opt.MultiPV が 2 以上の場合、上位の候補をその数だけ読んで Info に渡す
// (返すのは 1 番手だけ)。
// 静止探索(quiesce)は常時有効(depth==0でevalの代わりに呼ぶ)。
func BestContext(ctx context.Context, b *shogi.Board, opt Options) (Result, error) {

	depth := opt.Depth
	if depth <= 0 {
		depth = 3
	}

	if opt.Movetime > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opt.Movetime)
		defer cancel()
	}

	actions := b.Candidate()
	if len(actions) == 0 {
		return Result{}, ErrNoMoves
	}

	orderMoves(actions, nil)

	if opt.Parallel {
		return bestLazySMP(ctx, b, actions, depth, opt)
	}

	s := newSearcher(opt.table())
	s.exact = opt.Exact
	if opt.Nodes > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		s.limit = newNodeLimit(opt.Nodes, cancel, nil)
	}

	return iterativeDeepen(ctx, b, actions, depth, s, opt)
}

// 単一スレッドの反復深化ループ本体(Parallel=false の BestContext)。
func iterativeDeepen(ctx context.Context, b *shogi.Board, actions []*shogi.Action, maxDepth int, s *searcher, opt Options) (Result, error) {

	var final Result
	var lines []line
	for d := 1; d <= maxDepth; d++ {

		//深さ1は(呼び出し元がすでに期限切れのctxを渡していても)必ず
		//試みる。それ以外は開始前にキャンセルを確認して打ち切る。
		if d > 1 && ctx.Err() != nil {
			break
		}

		next, res := s.searchDepth(ctx, b, actions, d, opt.lineCount(actions), lines)
		if next == nil {
			continue
		}
		lines, final = next, res
		actions = reorderWithLines(actions, lines)

		opt.report(lines, atomic.LoadInt64(&s.nodes), s.tt)
		if opt.done(d, res.Score) {
			break
		}
	}

	if final.Action == nil {
		//深さ1すら完走できなかった場合(ctxが最初から期限切れ等)でも
		//必ず有効な手を返す: 先頭手(捕獲優先で並べ替え済み)を返す。
		final.Action = actions[0]
	}

	return final, nil
}

// Lazy SMP: opt.Workers 個の worker(0なら runtime.NumCPU() と 8 の
// 小さい方)が、同一の共有置換表を使って同じルート局面を独立に
// 反復深化探索する。各 worker はルート局面を1回だけ Copy() して
// 専用インスタンスを持ち(盤面は共有しない)、DoMove/UndoMove で
// 掘り下げる。共有するのは置換表のみで、killer/history は
// worker ごとに独立した searcher が持つ(共有すると data race になる
// ため)。
//
// worker0 が主で、各深さを完了するたびにその結果を採用し Info を発火する。
// 他 worker は開始深さを +1 ずつずらして探索することで置換表の
// カバー範囲を広げる(標準的な Lazy SMP)。worker0 が目標深さを完了したら
// 全 worker をまとめてキャンセルする。
func bestLazySMP(ctx context.Context, b *shogi.Board, actions []*shogi.Action, depth int, opt Options) (Result, error) {

	workers := opt.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
		if workers > 8 {
			workers = 8
		}
	}
	if workers < 1 {
		workers = 1
	}

	tt := opt.table()

	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()

	var mu sync.Mutex
	var final Result
	haveResult := false

	//worker0 が全 worker のノード数を読むので、起動前に全部作っておく
	searchers := make([]*searcher, workers)
	for w := range searchers {
		searchers[w] = newSearcher(tt)
		searchers[w].exact = opt.Exact
	}
	if opt.Nodes > 0 {
		limit := newNodeLimit(opt.Nodes, cancelWorkers, searchers)
		for _, s := range searchers {
			s.limit = limit
		}
	}

	var wg sync.WaitGroup
	wg.Add(workers)

	for w := 0; w < workers; w++ {
		go func(w int) {
			defer wg.Done()

			nb := b.Copy()
			s := searchers[w]

			localActions := make([]*shogi.Action, len(actions))
			copy(localActions, actions)

			//worker0は1から、他workerは開始深さを+1ずつずらす
			startDepth := 1 + w
			var lines []line

			for d := startDepth; d <= depth; d++ {

				if d > startDepth && workerCtx.Err() != nil {
					break
				}

				//補助の worker も同じ数の候補を読み、2 番手以降の置換表も埋める
				next, res := s.searchDepth(workerCtx, nb, localActions, d, opt.lineCount(localActions), lines)
				if next == nil {
					continue
				}
				lines = next
				localActions = reorderWithLines(localActions, lines)

				if w == 0 {
					mu.Lock()
					final = res
					haveResult = true
					mu.Unlock()

					opt.report(lines, totalNodes(searchers), tt)

					if d == depth || opt.done(d, res.Score) {
						//主workerが目標深さを完了した(か、詰みを証明した)ので全workerを打ち切る
						cancelWorkers()
					}
				}
			}
		}(w)
	}

	wg.Wait()

	mu.Lock()
	defer mu.Unlock()

	if !haveResult || final.Action == nil {
		//主workerが1手も確定できなかった場合(ctxが最初から期限切れ等)
		//でも必ず有効な手を返す。
		return Result{Action: actions[0]}, nil
	}

	return final, nil
}

// 1 つの深さを探索し、上位 n 個の候補を返す。prev は前の深さの候補。
//
// αβ では最善手以外の値は上限しか分からないので、上位 n 個を拾うだけでは順位も評価値も
// 正しくならない。k 番目の候補は、それまでに選んだ手を除いて、全幅の窓で読み直して決める。
//
// 途中で打ち切られたときは、1 番手は読めた範囲の最善を使い(actions の先頭は前の深さの
// 最善手なので、それより悪い手にはならない)、2 番手以降は読み終えたものだけを使う。
// 足りない分は prev で埋める。新しい候補が 1 つも無ければ nil を返す。
//
// Result は 1 番手。Nodes は全部の候補の合計。
func (s *searcher) searchDepth(ctx context.Context, b *shogi.Board, actions []*shogi.Action, depth, n int, prev []line) ([]line, Result) {

	before := atomic.LoadInt64(&s.nodes)
	lines := make([]line, 0, n)

	rest := actions
	for len(lines) < n {
		res := searchRoot(ctx, b, rest, depth, s)
		canceled := ctx.Err() != nil
		if res.Action == nil || (canceled && len(lines) > 0) {
			break
		}
		lines = append(lines, line{
			action: res.Action, score: res.Score, depth: depth, pv: s.pv,
			//ほかの worker や前の候補が読んだ値が置換表にあると、自分ではほとんど読まずに済む。
			//それでも読み筋の長さまでは読まれている
			selDepth: max(s.selDepth, len(s.pv)),
		})
		if canceled {
			break
		}
		if len(lines) < n {
			rest = without(rest, res.Action)
		}
	}
	if len(lines) == 0 {
		return nil, Result{}
	}

	//置換表の値は読んだ順で変わるので、後の候補のほうが高くなることがある
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].score > lines[j].score })

	return fillLines(lines, prev, n), Result{
		Action: lines[0].action,
		Score:  lines[0].score,
		Nodes:  atomic.LoadInt64(&s.nodes) - before,
	}
}

// 候補が n 個に足りなければ、前の深さの候補から、まだ無い手を順に足す。
// 足した候補の深さは前のままで、評価値も前の深さのものなので、降順に並ぶとは限らない。
func fillLines(lines, prev []line, n int) []line {
	for _, p := range prev {
		if len(lines) >= n {
			break
		}
		if !slices.ContainsFunc(lines, func(l line) bool { return l.action == p.action }) {
			lines = append(lines, p)
		}
	}
	return lines
}

// 単一スレッドでのルート探索
func searchRoot(ctx context.Context, b *shogi.Board, actions []*shogi.Action, depth int, s *searcher) Result {

	before := atomic.LoadInt64(&s.nodes)
	s.selDepth = 0
	s.pv = nil
	alpha := -infScore
	beta := infScore

	var bestAction *shogi.Action
	bestScore := -infScore

	for _, a := range actions {

		if ctx.Err() != nil {
			break
		}

		u, ok := b.DoMove(a)
		if !ok {
			continue
		}

		score := -s.negamax(ctx, b, depth-1, 1, -beta, -alpha, &s.nodes)

		b.UndoMove(u)

		if ctx.Err() != nil {
			//この手の探索はキャンセルにより途中で打ち切られた可能性があり、
			//スコアの信頼性が無いので採用しない。
			break
		}

		if bestAction == nil || score > bestScore {
			bestScore = score
			bestAction = a
			//残りの手を読む間に置換表が上書きされて途中で切れるので、ここで控える
			s.pv = s.principalVariation(b, a, depth)
		}
		if score > alpha {
			alpha = score
		}
	}

	return Result{Action: bestAction, Score: bestScore, Nodes: atomic.LoadInt64(&s.nodes) - before}
}

// Negamax + αβ枝刈り本体。
// depth は残り探索深さ、ply はルートからの手数(詰みスコアの補正に使う)。
// s.tt が nil の場合は置換表を使わない。
func (s *searcher) negamax(ctx context.Context, b *shogi.Board, depth, ply int, alpha, beta int, nodes *int64) int {

	afterNull := s.afterNull
	s.afterNull = false

	if s.limit != nil && s.limit.reached(atomic.LoadInt64(nodes)) {
		return 0
	}
	n := atomic.AddInt64(nodes, 1)
	if n%cancelCheckInterval == 0 && ctx.Err() != nil {
		//打ち切り: 値に意味は無いが、呼び出し元がctx.Err()を見て
		//この結果を破棄する前提で即座に返す。
		return 0
	}
	s.reach(ply)

	//千日手判定(TTより先に見る: 千日手のスコアはこの局面固有の性質であり、
	//深さに依らないため置換表を経由する必要が無い)。
	switch b.Repetition() {
	case shogi.RepetitionDraw:
		return 0
	case shogi.RepetitionPerpetualLose:
		//現局面の手番側が王手を掛け続けた側で、その側の負け。
		//mate と同様、ply が小さい(=早く負けが確定する)ほど絶対値が大きくなる。
		return -(MateScore - ply)
	}

	origAlpha := alpha
	var ttBest *shogi.Action

	if s.tt != nil {
		if score, best, ok := s.tt.probe(b.Hash(), depth, ply, alpha, beta); ok {
			return score
		} else {
			ttBest = best
		}
	}

	if depth == 0 {
		//静止探索(常時有効): 水平線効果を防ぐため捕獲の応酬が
		//収まるまで追加で読む。
		return s.quiesce(ctx, b, alpha, beta, ply, 0, nodes)
	}

	if !afterNull && s.nullMoveCutoff(ctx, b, depth, ply, beta, nodes) {
		return beta
	}

	actions := b.Candidate()
	if len(actions) == 0 {
		//合法手が無い場合は詰み(王手されていない場合もステイルメイト相当として
		//同じ負け値を返す)。ply が小さい(=早い詰み)ほど評価値の絶対値が
		//大きくなるようにして、早い詰みを優先する。
		return -(MateScore - ply)
	}

	moverIdx := b.Turn().Index()
	s.orderMovesWithHeuristics(b, actions, ttBest, ply, moverIdx)

	//王手されているときは、どの手も玉の生き死にに関わるので浅くしない
	canReduce := !s.exact && depth >= lmrMinDepth && len(actions) > lmrMinMoves && !b.InCheck()

	best := -infScore
	var bestMove *shogi.Action
	for i, a := range actions {
		u, ok := b.DoMove(a)
		if !ok {
			continue
		}

		reduction := 0
		if canReduce && i >= lmrMinMoves && a.Enemy() == nil && !a.Promotes() && !b.InCheck() {
			reduction = lmrReduction(depth, i)
		}
		score := 0
		if reduction > 0 {
			//alpha を超えるかどうかだけを、浅く読んで確かめる
			score = -s.negamax(ctx, b, max(depth-1-reduction, 0), ply+1, -alpha-1, -alpha, nodes)
		}
		if reduction == 0 || (score > alpha && ctx.Err() == nil) {
			score = -s.negamax(ctx, b, depth-1, ply+1, -beta, -alpha, nodes)
		}

		b.UndoMove(u)

		if score > best {
			best = score
			bestMove = a
		}
		if best > alpha {
			alpha = best
		}
		if alpha >= beta {
			//βカット: 捕獲でない手なら killer/history を更新する。
			if a.Enemy() == nil {
				s.recordKiller(ply, a)
				s.rewardHistory(moverIdx, actions[:i+1], depth)
			}
			break
		}

		if ctx.Err() != nil {
			break
		}
	}

	//打ち切られた後の値は途中までのものなので残さない(表は次の探索でも使われうる)
	if s.tt != nil && ctx.Err() == nil {
		flag := ttExact
		if best <= origAlpha {
			flag = ttUpper
		} else if best >= beta {
			flag = ttLower
		}
		s.tt.store(b.Hash(), depth, ply, best, flag, bestMove)
	}

	return best
}

const (
	//LMR(late move reductions)を使う、残りの深さの下限
	lmrMinDepth = 2
	//並べ替えた順で、ここまでの手は浅くしない
	lmrMinMoves = 4
)

// lmrTable は、残りの深さと手の順番ごとの、浅くする手数。
var lmrTable = func() (t [32][128]int) {
	for d := 1; d < len(t); d++ {
		for i := 1; i < len(t[d]); i++ {
			t[d][i] = max(1, int(0.5+math.Log(float64(d))*math.Log(float64(i))/2))
		}
	}
	return t
}()

// lmrReduction は LMR で何手浅く読むかを返す。手は良さそうな順に並べてあるので、
// 後ろの静かな手(取らない・成らない・王手でない手)が最善なことは少ない。
// 浅く読んで alpha を超えたら、元の深さで読み直すので、良い手を見落としにくい。
func lmrReduction(depth, index int) int {
	return lmrTable[min(depth, len(lmrTable)-1)][min(index, len(lmrTable[0])-1)]
}

const (
	//null move を試す、残りの深さの下限
	nullMoveMinDepth = 2
	//null move の後を、残りの深さからさらに何手浅く読むか
	nullMoveReduction = 3
)

// nullMoveCutoff は null move 枝刈り。手番を相手に渡して浅く読んでも beta 以上なら、
// 実際に指せばもっと良くなるはずなので、この局面は読まなくてよい(true を返す)。
//
// 使わない場面:
//   - 王手されているとき(パスすると玉を取られる)
//   - 直前も null move だったとき(手番が戻って、同じ局面を浅く読むだけになる)
//   - beta が詰みの値のとき。パスの結果で詰みを決めると、詰みの手数が嘘になる
//   - 今の評価値が beta に届いていないとき。パスして届くことはまず無い
//
// 将棋には、動くと損になるだけの局面(チェスの zugzwang)がほとんど無いので、
// パスして良いなら指しても良い、と考えてよい。
func (s *searcher) nullMoveCutoff(ctx context.Context, b *shogi.Board, depth, ply, beta int, nodes *int64) bool {

	if s.exact || depth < nullMoveMinDepth || beta >= mateThreshold || beta <= -mateThreshold {
		return false
	}
	if b.InCheck() || eval(b) < beta {
		return false
	}

	b.DoNullMove()
	s.afterNull = true
	score := -s.negamax(ctx, b, max(depth-1-nullMoveReduction, 0), ply+1, -beta, -beta+1, nodes)
	b.UndoNullMove()

	return score >= beta && ctx.Err() == nil
}

// ply における killer 手を記録する(先頭2枠、同一手の重複記録はしない)。
func (s *searcher) recordKiller(ply int, a *shogi.Action) {
	if ply < 0 || ply >= maxKillerPly {
		return
	}
	if s.killer[ply][0] != nil && s.killer[ply][0].Equal(a) {
		return
	}
	s.killer[ply][1] = s.killer[ply][0]
	s.killer[ply][0] = a
}

const (
	//history の点数の上限(絶対値)。killer や取る手の点数より小さくしておく
	historyMax = 1 << 14
	//1 回の加点・減点の上限
	historyMaxBonus = 1 << 11
)

// historyIndex は history の行と列。打つ手は、移動元の代わりに駒の種類で分ける。
func historyIndex(a *shogi.Action) (from, to int) {
	tx, ty := a.AfterXY()
	to = squareIndex(tx, ty)
	if a.Hit() {
		return 81 + int(a.HitType()), to
	}
	fx, fy := a.BeforeXY()
	return squareIndex(fx, fy), to
}

// rewardHistory は、読みを打ち切らせた手(tried の最後)に加点し、先に読んで外れた静かな手を減点する。
// 上限に近いほど動きを小さくするので、長く読んでも点数が膨らまず、最近の傾向に追従する。
func (s *searcher) rewardHistory(moverIdx int, tried []*shogi.Action, depth int) {
	bonus := min(32*depth*depth, historyMaxBonus)
	for i, a := range tried {
		if a.Enemy() != nil {
			continue
		}
		d := -bonus
		if i == len(tried)-1 {
			d = bonus
		}
		from, to := historyIndex(a)
		h := &s.history[moverIdx][from][to]
		*h += d - *h*bonus/historyMax
	}
}

func squareIndex(x, y int) int {
	return (y-1)*9 + (x - 1)
}

// 手番側から見た「自分の駒価値の合計 - 相手の駒価値の合計」+ PST。
// (eval() 本体は search/eval.go)

// scoredAction は並べ替えに使う、点数を付けた手。
type scoredAction struct {
	action *shogi.Action
	score  int
}

// sortByScore は点数の高い順に actions を並べ替える。同点なら元の順のまま。
// 点数は手ごとに 1 回だけ計算する(比べるたびに計算すると、読む時間の 4 割ほどを使う)。
// buf は使い回す作業領域で、広げたものを返す。
func sortByScore(actions []*shogi.Action, buf []scoredAction, score func(*shogi.Action) int) []scoredAction {
	buf = buf[:0]
	for _, a := range actions {
		buf = append(buf, scoredAction{a, score(a)})
	}
	slices.SortStableFunc(buf, func(x, y scoredAction) int { return cmp.Compare(y.score, x.score) })
	for i := range buf {
		actions[i] = buf[i].action
	}
	return buf
}

// 手の並べ替え(ルート用・置換表無し): 捕獲手(取る駒の価値降順)を先頭に。
func orderMoves(actions []*shogi.Action, ttBest *shogi.Action) {
	sortByScore(actions, nil, func(a *shogi.Action) int { return moveOrderValue(a, ttBest) })
}

const ttBestOrderValue = 1 << 30

func moveOrderValue(a, ttBest *shogi.Action) int {
	if ttBest != nil && a.Equal(ttBest) {
		return ttBestOrderValue
	}
	return captureValue(a)
}

// captureOrder は取る手どうしの順。取れる駒が高い順で、同じなら安い駒で取る手を先にする。
func captureOrder(b *shogi.Board, a *shogi.Action) int {
	//駒の価値は 100 の倍数。取る側の差が、取れる駒の差をひっくり返さないようにする
	return captureValue(a)*16 - b.MoverType(a).Value()/100
}

func captureValue(a *shogi.Action) int {
	e := a.Enemy()
	if e == nil {
		return -1
	}
	return e.Type().Value()
}

// negamax内の手の並べ替え: ttBest > 損をしない捕獲(価値降順) > killer1/killer2 >
// history降順 > 損をする捕獲(Board.SEE)。同点なら元の順序を維持する。
func (s *searcher) orderMovesWithHeuristics(b *shogi.Board, actions []*shogi.Action, ttBest *shogi.Action, ply, moverIdx int) {
	s.orderBuf = sortByScore(actions, s.orderBuf, func(a *shogi.Action) int {
		return s.heuristicOrderValue(b, a, ttBest, ply, moverIdx)
	})
}

const (
	captureOrderBase = 1 << 20
	killer1Value     = 1 << 19
	killer2Value     = killer1Value - 1
)

func (s *searcher) heuristicOrderValue(b *shogi.Board, a, ttBest *shogi.Action, ply, moverIdx int) int {

	if ttBest != nil && a.Equal(ttBest) {
		return ttBestOrderValue
	}

	if a.Enemy() != nil {
		//取り返されて損をする手は、静かな手よりも後に読む
		if see := b.SEE(a); see < 0 {
			return see - captureOrderBase
		}
		return captureOrderBase + captureOrder(b, a)
	}

	if ply >= 0 && ply < maxKillerPly {
		if k := s.killer[ply][0]; k != nil && a.Equal(k) {
			return killer1Value
		}
		if k := s.killer[ply][1]; k != nil && a.Equal(k) {
			return killer2Value
		}
	}

	from, to := historyIndex(a)
	return s.history[moverIdx][from][to]
}

// 反復深化用: 前の深さの候補を順位の順で先頭に並べ替える(それ以外の順序は維持)。
func reorderWithLines(actions []*shogi.Action, lines []line) []*shogi.Action {

	out := make([]*shogi.Action, 0, len(actions))
	for _, l := range lines {
		out = append(out, l.action)
	}
	top := out
	for _, a := range actions {
		if !slices.Contains(top, a) {
			out = append(out, a)
		}
	}
	return out
}

// actions から a を除いたものを返す(actions は変えない)。
func without(actions []*shogi.Action, a *shogi.Action) []*shogi.Action {
	out := make([]*shogi.Action, 0, len(actions))
	for _, c := range actions {
		if c != a {
			out = append(out, c)
		}
	}
	return out
}
