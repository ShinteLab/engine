package main

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShinteLab/engine"
	"github.com/ShinteLab/engine/cmd/shinte-engine/internal/log"
	"github.com/ShinteLab/engine/search"
)

const (
	engineName   = "shinte-engine"
	engineAuthor = "ShinteLab"

	//読む深さの上限。DepthLimit が 0(上限なし)でもここで止まる。
	maxDepth = 127
	//詰み探索の手数の上限。実際には持ち時間か stop で先に終わる
	mateMaxDepth = 99
	//いつまで読むかが何も決まっていない go で使う時間
	defaultThinkTime = 10 * time.Second
)

// option の名前。やねうら王などで使われている名前に合わせる。
const (
	optThreads    = "Threads"
	optHash       = "USI_Hash"
	optDepthLimit = "DepthLimit"
	optMultiPV    = "MultiPV"
	optResign     = "ResignValue"
)

// resignNever は ResignValue の既定値で、投了しないことを表す(詰まされたときは投了する)。
const resignNever = 99999

// settings は setoption で変わる値。
type settings struct {
	threads    int //並列に読む数
	hashMB     int //置換表の大きさ(MB)
	depthLimit int //読む深さの上限。0 なら上限なし
	multiPV    int //候補の手をいくつ出すか
	resign     int //評価値が -resign 以下なら投了する。resignNever なら投了しない
}

// engine は配布用のエンジン本体。
//
// 設定(setoption・usinewgame)はコマンドを読む goroutine から、探索は別の
// goroutine から来る。探索中に設定が変わっても混ざらないよう、共有する値は mu で守り、
// 探索は始めに写しを取って使う。探索どうしは USI 層が重ならないようにしている。
type engine struct {
	version   string
	thinkTime time.Duration //テストで差し替える
	watch     *watch        //応答が止まったときの見張り。無くてもよい

	mu      sync.Mutex
	set     settings
	newGame bool //usinewgame を受けたが、まだ置換表を消していない

	//置換表。手をまたいで使い回す。触るのは探索の goroutine だけ
	table   *search.Table
	tableMB int
}

// 実装するインターフェースの確認
var (
	_ shogi.ContextEngine  = (*engine)(nil)
	_ shogi.OptionEngine   = (*engine)(nil)
	_ shogi.OptionDeclarer = (*engine)(nil)
	_ shogi.NewGameEngine  = (*engine)(nil)
	_ shogi.MateEngine     = (*engine)(nil)
)

func newEngine(version string) *engine {
	return &engine{
		version:   version,
		thinkTime: defaultThinkTime,
		set: settings{
			threads: min(runtime.NumCPU(), 8),
			hashMB:  16,
			multiPV: 1,
			resign:  resignNever,
		},
	}
}

// USI には版を返す行が無いので、名前に付けて見せる。
func (e *engine) GetName() string    { return engineName + " " + e.version }
func (e *engine) GetVersion() string { return e.version }
func (e *engine) GetAuthor() string  { return engineAuthor }

// Options は受け付ける option の宣言。既定値は newEngine の値。
func (e *engine) Options() []shogi.Option {
	def := newEngine("").set
	spin := func(name string, def, lo, hi int) shogi.Option {
		return shogi.Option{
			Name: name, Type: shogi.OptionSpin, Default: strconv.Itoa(def), Min: lo, Max: hi,
		}
	}
	return []shogi.Option{
		spin(optThreads, def.threads, 1, 256),
		spin(optHash, def.hashMB, 1, 1024),
		spin(optDepthLimit, def.depthLimit, 0, maxDepth),
		spin(optMultiPV, def.multiPV, 1, 128),
		spin(optResign, def.resign, 0, resignNever),
	}
}

// SetOption は設定を変える。次の探索から効く。
// 範囲の外の値は端に丸め、数でない値は無視する。
func (e *engine) SetOption(name, value string) {

	for _, o := range e.Options() {
		if o.Name != name {
			continue
		}

		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			log.Warn("option の値が数ではないので無視します", "name", name, "value", value)
			return
		}
		//桁があふれた値は Atoi が int の端にするので、そのまま丸められる
		if v := max(o.Min, min(n, o.Max)); v != n {
			log.Warn("option の値を範囲に収めます", "name", name, "value", value, "use", v)
			n = v
		}

		e.mu.Lock()
		defer e.mu.Unlock()
		switch name {
		case optThreads:
			e.set.threads = n
		case optHash:
			e.set.hashMB = n
		case optDepthLimit:
			e.set.depthLimit = n
		case optMultiPV:
			e.set.multiPV = n
		case optResign:
			e.set.resign = n
		}
		return
	}
	//宣言していない option(GUI が常に送る USI_Ponder など)は無視する。
	//受け取った行は USI のやり取りのログに残っている
}

// NewGame は次の探索の前に置換表を消すように頼む。
// 探索中に呼ばれることもあるので、ここでは消さない。
func (e *engine) NewGame() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.newGame = true
}

// begin は探索を始めるときに呼び、その探索で使う設定と置換表を返す。
func (e *engine) begin() (settings, *search.Table) {

	e.mu.Lock()
	set, newGame := e.set, e.newGame
	e.newGame = false
	e.mu.Unlock()

	switch {
	case e.table == nil || e.tableMB != set.hashMB:
		//新旧の表が同時にメモリに載らないよう、古い表を先に手放す
		e.table = nil
		e.table = search.NewTable(set.hashMB)
		e.tableMB = set.hashMB
	case newGame:
		e.table.Clear()
	}
	return set, e.table
}

func (e *engine) GetBest(b *shogi.Board) (*shogi.Action, error) {
	return e.GetBestContext(context.Background(), b, nil)
}

// GetBestContext は ctx の期限(持ち時間)か stop まで、DepthLimit の深さを上限に読む。
// go depth / go nodes があれば、その上限でも止まる。
// 詰みを証明できたときと、対局で合法手が 1 つしか無いときは、時間が余っていても指す。
// ただし検討で複数の候補を出しているときは、1 番手が詰みでも、残りの候補を読み続ける。
// 対局で ResignValue より悪ければ投了する。
func (e *engine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {

	e.watch.begin(ctx)
	set, table := e.begin()
	limits := shogi.GoLimits(ctx)
	onlyMove := len(b.Candidate()) == 1

	opt := search.Options{
		Depth:    maxDepth,
		Parallel: set.threads > 1,
		Workers:  set.threads,
		Table:    table,
		MultiPV:  set.multiPV,
		Nodes:    limits.Nodes,

		StopAtMate: shogi.InGame(ctx) || set.multiPV == 1 || onlyMove,
	}
	if shogi.InGame(ctx) && onlyMove {
		//選びようが無い。評価値を出すために 1 手だけ読む
		opt.Depth = 1
	} else {
		for _, d := range []int{set.depthLimit, limits.Depth} {
			if d > 0 {
				opt.Depth = min(opt.Depth, d)
			}
		}
		_, deadline := ctx.Deadline()
		if !deadline && !shogi.Infinite(ctx) && set.depthLimit == 0 && limits == (shogi.Limits{}) {
			//go だけ・持ち時間が全部 0 など、止まるきっかけが何も無い
			opt.Movetime = e.thinkTime
		}
	}
	var scores []int //深さごとの、1 番手の評価値
	opt.Info = func(i search.Info) {
		if i.MultiPV <= 1 {
			scores = append(scores, i.ScoreCP)
		}
		if info != nil {
			info(shogi.Info{
				Depth:    i.Depth,
				SelDepth: i.SelDepth,
				MultiPV:  i.MultiPV,
				ScoreCP:  i.ScoreCP,
				Nodes:    i.Nodes,
				PV:       i.PV,
				Mate:     i.Mate,
				HashFull: i.HashFull,
			})
		}
	}

	res, err := search.BestContext(ctx, b, opt)
	if errors.Is(err, search.ErrNoMoves) {
		//合法手が無い(詰んでいる)
		return shogi.ResignAction(), nil
	}
	if err != nil {
		return nil, err
	}
	if shogi.InGame(ctx) && shouldResign(scores, set.resign) {
		log.Info("ResignValue より悪いので投了します", "score", res.Score, "ResignValue", set.resign)
		return shogi.ResignAction(), nil
	}
	return res.Action, nil
}

// shouldResign は、深さごとの評価値 scores から、投了してよいかを返す。
//
// 時間で打ち切られた最後の深さは、良い手を読む前に止まって、悪い手の値だけが残っていることがある。
// それで投了しないよう、1 つ前の深さでも同じくらい悪いことを確かめる。
// 詰まされる読みも評価値が大きく負なので、ここに含まれる。
func shouldResign(scores []int, value int) bool {
	n := len(scores)
	return value < resignNever && n >= 2 && scores[n-1] <= -value && scores[n-2] <= -value
}

// GetMate は go mate の詰み探索。
// 時間切れや手数の上限で分からなかったときはエラーになり、USI では timeout と答える。
func (e *engine) GetMate(ctx context.Context, b *shogi.Board) ([]*shogi.Action, error) {
	e.watch.begin(ctx)
	moves, _, err := search.Mate(ctx, b, mateMaxDepth)
	return moves, err
}
