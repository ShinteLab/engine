package shogi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/xerrors"
)

type USI struct {
	out  io.Writer
	recv *bufio.Scanner

	sender chan string
	engine Engine

	nowBoard *Board

	options map[string]string

	//Start が動いている間だけ生きる。探索の ctx は全部これの子
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	current *searchHandle //今動いている探索。探索中でなければ nil
}

// searchHandle は実行中の探索 1 回分を指す。
type searchHandle struct {
	cancel context.CancelFunc
	done   chan struct{} //この探索が応答を送り終えたら閉じる
}

func NewUSI(out io.Writer, in io.Reader, en Engine) *USI {
	var inst USI
	inst.out = out

	inst.sender = make(chan string)

	inst.recv = bufio.NewScanner(in)
	inst.engine = en
	inst.options = make(map[string]string)
	inst.ctx, inst.cancel = context.WithCancel(context.Background())
	return &inst
}

var Quit = fmt.Errorf("quit")

func (usi *USI) Start() error {

	logger().Info("usi start")

	//Start が先に抜けても読む側のゴルーチンが止まらないようにバッファを持たせる
	quit := make(chan error, 1)

	//抜けたら探索を全部キャンセルする
	defer usi.cancel()

	defer func() {
		err := recover()
		if err != nil {
			logger().Error(fmt.Sprintf("Panic:\n%+v", err))
		}
	}()

	go func() {
		for {
			err := usi.Wait()
			if err != nil {
				quit <- err
				return
			}
		}
	}()

	//コマンド送信側に送る
	for {
		select {
		case cmd := <-usi.sender:
			err := usi.sendCommand(cmd)
			if err != nil {
				//quit を受けるのはこのループ自身なので、送らずにここで抜ける
				logger().Error(fmt.Sprintf("%+v", err))
				return xerrors.Errorf("sendCommand() error: %w", err)
			}
		case err := <-quit:
			if errors.Is(err, Quit) {
				return nil
			} else if err != nil {
				logger().Error(fmt.Sprintf("%+v", err))
				return xerrors.Errorf("Wait() error: %w", err)
			}
			return nil
		}
	}
}

func (usi *USI) Wait() error {

	line, err := usi.wait()
	if err != nil {
		return xerrors.Errorf("usi.wait() error: %w", err)
	}

	logger().Debug(fmt.Sprintf("USER> [%s]", line))

	//strings.Fields は連続する空白・前後の余分な空白を無視してトークン化する。
	//strings.Split(line," ")では末尾の空白等が空文字列トークンを生み、
	//下流(NewBoard等)でのインデックス範囲外パニックにつながるため使わない。
	cmds := strings.Fields(line)
	if len(cmds) == 0 {
		return nil
	}
	var args []string
	cmd := cmds[0]
	if len(cmds) >= 2 {
		args = cmds[1:]
	}

	return usi.run(cmd, args...)
}

// 応答 1 行を Start のループへ渡す。Start が抜けた後は受ける側がいないので捨てる。
func (usi *USI) send(line string) {
	select {
	case usi.sender <- line:
	case <-usi.ctx.Done():
	}
}

func (usi *USI) sendCommand(cmd string) error {

	logger().Debug(fmt.Sprintf("USER< [%s]", cmd))

	var buf bytes.Buffer
	_, err := buf.WriteString(cmd + "\n")
	if err != nil {
		return err
	}

	_, err = buf.WriteTo(usi.out)
	return err
}

func (usi *USI) run(cmd string, args ...string) error {

	switch cmd {
	case "quit":
		return Quit
	case "usi":
		return usi.sendInformation()
	case "setoption":
		return usi.setOption(args)
	case "isready":
		return usi.sendReady()
	case "usinewgame":
		if ne, ok := usi.engine.(NewGameEngine); ok {
			ne.NewGame()
		}
		return nil
	case "position":
		return usi.setBoard(args)
	case "gameover":

		//msg="receive command[gameover lose]"
		//対局結果の通知。現状は特に何もしない(無視する)。
		return nil

	case "go":

		//msg="receive command[go btime 559935 wtime 600000 byoyomi 30000]"
		//
		// go ponder -> 予想局面
		// go ponderhit -> 予想があったった
		// stop -> 外れた場合
		// go mate <ms>/go mate infinite -> 詰め将棋探索
		//     checkmate <手順> / checkmate nomate / checkmate timeout
		if len(args) > 0 && args[0] == "mate" {
			return usi.mateCommand(args[1:])
		}
		return usi.goCommand(args)
	case "stop":
		usi.stopSearch()
		return nil
	}

	//知らないコマンド(未対応の ponderhit を含む)は読み飛ばす。
	//GUI が独自のコマンドを送ってきただけでエンジンを終わらせない。
	logger().Warn(fmt.Sprintf("unknown command [%s]", cmd))
	return nil
}

func (usi *USI) wait() (string, error) {
	ok := usi.recv.Scan()
	if !ok {
		//Scanner は入力の終わりではエラーを返さないので io.EOF にする
		if err := usi.recv.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
	return usi.recv.Text(), nil
}

func (usi *USI) sendInformation() error {

	usi.send("id name " + usi.engine.GetName())
	usi.send("id author " + usi.engine.GetAuthor())
	if od, ok := usi.engine.(OptionDeclarer); ok {
		for _, o := range od.Options() {
			usi.send(o.String())
		}
	}
	usi.send("usiok")

	return nil
}

func (usi *USI) sendReady() error {
	usi.send("readyok")
	return nil
}

// setoption name <id> value <x> をパースして保持する。
// エンジンが OptionEngine を実装していれば転送する。
// 宣言していない option(USI_Ponder など、GUI が常に送るもの)も転送する。
func (usi *USI) setOption(args []string) error {

	if len(args) == 0 || args[0] != "name" {
		//フォーマット不正は無視する(最小実装)
		return nil
	}

	valueIdx := -1
	for i, a := range args {
		if a == "value" {
			valueIdx = i
			break
		}
	}

	var name, value string
	if valueIdx == -1 {
		name = strings.Join(args[1:], " ")
	} else {
		name = strings.Join(args[1:valueIdx], " ")
		value = strings.Join(args[valueIdx+1:], " ")
	}

	if name == "" {
		return nil
	}

	usi.options[name] = value

	if oe, ok := usi.engine.(OptionEngine); ok {
		oe.SetOption(name, value)
	}

	return nil
}

func (usi *USI) setBoard(args []string) error {

	leng := len(args)
	if leng == 0 {
		return fmt.Errorf("position arguments error[zero]")
	}
	var err error
	usi.nowBoard, err = NewBoard(strings.Join(args, " "))
	if err != nil {
		return fmt.Errorf("SFEN parse error: %w", err)
	}
	return nil
}

const (
	Resign     = "resign"
	DeclareWin = "win" //入玉宣言勝ち
)

// infiniteKey は go infinite の ctx に付ける印。
type infiniteKey struct{}

// Infinite は ctx が go infinite の探索のものかを返す。
// 期限の無い ctx でも、go infinite(stop まで答えなくてよい)と、時間指定の無い go
// (自分で切り上げないと終わらない)は違うので、エンジンが見分けるために使う。
func Infinite(ctx context.Context) bool {
	v, _ := ctx.Value(infiniteKey{}).(bool)
	return v
}

// gameKey は対局用の go の ctx に付ける印。
type gameKey struct{}

// InGame は ctx が、持ち時間の付いた対局用の go の探索のものかを返す。
// go movetime・go infinite・時間指定の無い go(go depth / go nodes だけのものも)は
// 検討とみなすので false。
// 対局なら考えるまでもない局面で早く指してよいが、検討では評価値と読み筋が要るので、
// エンジンが見分けるために使う。
func InGame(ctx context.Context) bool {
	v, _ := ctx.Value(gameKey{}).(bool)
	return v
}

// Limits は go depth / go nodes で決められた、読む量の上限。0 は上限なし。
type Limits struct {
	Depth int   //読む深さ
	Nodes int64 //読むノード数
}

// limitsKey は go depth / go nodes の上限を ctx に載せる鍵。
type limitsKey struct{}

// GoLimits は ctx の探索に付いた、go depth / go nodes の上限を返す(無ければゼロ値)。
//
// 時間と違って USI 層では止められないので、守るのはエンジンの役目。見ないエンジンは
// 上限が無いものとして動く。時間や stop も一緒に効くので、どれか早いほうで止まる。
func GoLimits(ctx context.Context) Limits {
	l, _ := ctx.Value(limitsKey{}).(Limits)
	return l
}

// 現在探索中であればキャンセルする。探索中でなければ何もしない。
func (usi *USI) stopSearch() {
	usi.mu.Lock()
	h := usi.current
	usi.mu.Unlock()

	if h != nil {
		h.cancel()
	}
}

// 探索を開始する。search は応答の 1 行を返す。
//
// 前の探索があればキャンセルし、その応答が送られるのを待ってから search を呼ぶ。
// 応答は go 1 回に 1 つ、go を受けた順に返す(打ち切った探索の応答も捨てない)。
//
// 待つのは新しいゴルーチンの中で、コマンドを読む側では待たない。
// 読む側が止まると stop / quit / isready が効かなくなるため。
// 持ち時間(limit。0 以下は無制限)は go を受け取った時から数える。
// 相手の時計は順番を待っている間も進むので、待った分だけ探索が短くなる。
func (usi *USI) startSearch(limit time.Duration, search func(ctx context.Context) string) {

	var ctx context.Context
	var cancel context.CancelFunc
	if limit > 0 {
		ctx, cancel = context.WithTimeout(usi.ctx, limit)
	} else {
		ctx, cancel = context.WithCancel(usi.ctx)
	}

	h := &searchHandle{cancel: cancel, done: make(chan struct{})}

	usi.mu.Lock()
	//prev は h に持たせない(終わった探索が鎖になって残らないようにする)
	prev := usi.current
	usi.current = h
	usi.mu.Unlock()

	if prev != nil {
		prev.cancel()
	}

	go func() {
		defer usi.endSearch(h)

		if prev != nil {
			select {
			case <-prev.done:
			case <-usi.ctx.Done():
			}
		}
		//Start が抜けた後は探索しない
		if usi.ctx.Err() != nil {
			return
		}

		usi.send(search(ctx))
	}()
}

// 終わった探索 h を後片付けする。
//
// current は自分を指しているときだけ nil に戻す。次の go は前の探索が
// 終わる前にも届くので、この後片付けより先に次の探索が登録されうる。
// 無条件に消すと次の探索に stop が効かなくなる。
// done は最後に閉じて、順番を待っている次の探索を始めさせる。
func (usi *USI) endSearch(h *searchHandle) {
	usi.mu.Lock()
	if usi.current == h {
		usi.current = nil
	}
	usi.mu.Unlock()
	h.cancel()
	close(h.done)
}

// go コマンドを処理する。既に探索中なら前の探索をキャンセルし、
// その bestmove を送ってから新しい探索を開始する(startSearch)。
//
// 探索は非同期(goroutine)に実行し、bestmove は探索完了時に送出する。
// engine が ContextEngine を実装していれば GetBestContext を呼び、
// info コールバックを出力へ転送する。
// 従来の Engine のみ実装している場合は GetBest を呼ぶ
// (stop によるキャンセルは効かない)。
//
// go infinite は、エンジンが先に読み終えても stop(または次の go・quit)まで
// bestmove を送らない。info は待たずに流す。
//
// 対局用の go で入玉宣言ができる局面なら、探索せずに bestmove win を返す。
// それ以外の go は検討とみなし、宣言できても読み筋と評価値を出す。
func (usi *USI) goCommand(args []string) error {

	if usi.nowBoard == nil {
		return fmt.Errorf("go error: position is not set")
	}

	game := isGameGo(args)
	if game && usi.nowBoard.CanDeclareWin() {
		usi.startSearch(0, func(context.Context) string {
			return "bestmove " + DeclareWin
		})
		return nil
	}

	limit := parseGoTime(args, usi.nowBoard.Turn())
	infinite := slices.Contains(args, "infinite")
	limits := parseGoLimits(args)

	//探索は DoMove/UndoMove で盤を直接動かすのでコピーを渡す。
	//nowBoard は次の go でも手番の読み取りなどに使う。
	board := usi.nowBoard.Copy()

	usi.startSearch(limit, func(ctx context.Context) string {

		ctx = context.WithValue(ctx, limitsKey{}, limits)
		if !infinite {
			return usi.searchBest(context.WithValue(ctx, gameKey{}, game), board)
		}
		best := usi.searchBest(context.WithValue(ctx, infiniteKey{}, true), board)
		//読み終えても stop(または次の go・quit)までは答えない
		<-ctx.Done()
		return best
	})

	return nil
}

// エンジンに 1 手を選ばせ、bestmove の行を返す。info は出た順に送る。
func (usi *USI) searchBest(ctx context.Context, board *Board) string {

	var action *Action
	var err error

	//順番待ちを含めず、探索を始めた時点から測る
	start := time.Now()

	if ce, ok := usi.engine.(ContextEngine); ok {
		action, err = ce.GetBestContext(ctx, board, func(info Info) {
			usi.send(formatInfo(info, time.Since(start)))
		})
	} else {
		action, err = usi.engine.GetBest(board)
	}

	//go には必ず bestmove を 1 つ返す。返さないと相手は待ち続ける。
	//合法手が無い(詰み)ときの USI の答えは resign。エンジンが手を出せなかった
	//ときも、代わりの手を作ると読みの結果に見えてしまうので resign にする。
	if err != nil {
		logger().Error(fmt.Sprintf("GetBest error: %v", err))
		return "bestmove " + Resign
	}
	if action == nil {
		logger().Error("GetBest returned nil action")
		return "bestmove " + Resign
	}

	logger().Debug(fmt.Sprintf("Ans:%v", action))
	return "bestmove " + action.String()
}

// go mate <ms> / go mate infinite を処理する。
// engine が MateEngine を実装していなければ "checkmate notimplemented" を
// 送出する。実装していれば goroutine で GetMate を実行し、
// 詰みあり: "checkmate <手順>"、詰みなし: "checkmate nomate"、
// タイムアウト/キャンセル: "checkmate timeout" を送出する。
// 応答の順番と stop は通常探索と同じ扱い(startSearch)。
func (usi *USI) mateCommand(args []string) error {

	me, ok := usi.engine.(MateEngine)
	if !ok {
		//position が無くても返す。前の探索の応答より先に出さないよう順番は守る
		usi.startSearch(0, func(context.Context) string {
			return "checkmate notimplemented"
		})
		return nil
	}

	if usi.nowBoard == nil {
		return fmt.Errorf("go mate error: position is not set")
	}

	var limit time.Duration
	if len(args) > 0 && args[0] != "infinite" {
		if ms, err := strconv.ParseInt(args[0], 10, 64); err == nil && ms > 0 {
			limit = time.Duration(ms) * time.Millisecond
		}
	}

	//goCommand と同じ理由でコピーを渡す
	board := usi.nowBoard.Copy()

	usi.startSearch(limit, func(ctx context.Context) string {

		moves, err := me.GetMate(ctx, board)

		if err != nil {
			logger().Error(fmt.Sprintf("GetMate error: %v", err))
			return "checkmate timeout"
		}

		if len(moves) == 0 {
			return "checkmate nomate"
		}

		strs := make([]string, 0, len(moves))
		for _, m := range moves {
			if m == nil {
				continue
			}
			strs = append(strs, m.String())
		}
		return "checkmate " + strings.Join(strs, " ")
	})

	return nil
}

// info 行を USI プロトコル形式にフォーマットする。
// elapsed は探索を始めてからの経過時間。1ms に満たない間は nps を省く。
// seldepth・multipv・hashfull は 0 なら省く。
// pv は行末まで手が並ぶ項目なので、必ず最後に置く。
func formatInfo(info Info, elapsed time.Duration) string {

	pvStrs := make([]string, 0, len(info.PV))
	for _, a := range info.PV {
		if a == nil {
			continue
		}
		pvStrs = append(pvStrs, a.String())
	}

	score := fmt.Sprintf("cp %d", info.ScoreCP)
	if info.Mate != 0 {
		score = fmt.Sprintf("mate %d", info.Mate)
	}

	ms := elapsed.Milliseconds()
	buf := fmt.Sprintf("info depth %d", info.Depth)
	if info.SelDepth > 0 {
		buf += fmt.Sprintf(" seldepth %d", info.SelDepth)
	}
	if info.MultiPV > 0 {
		buf += fmt.Sprintf(" multipv %d", info.MultiPV)
	}
	buf += fmt.Sprintf(" score %s nodes %d time %d", score, info.Nodes, ms)
	if ms > 0 {
		buf += fmt.Sprintf(" nps %d", info.Nodes*1000/ms)
	}
	if info.HashFull > 0 {
		buf += fmt.Sprintf(" hashfull %d", info.HashFull)
	}
	if len(pvStrs) > 0 {
		buf += " pv " + strings.Join(pvStrs, " ")
	}
	return buf
}

// 対局用の go か。持ち時間(btime/wtime/byoyomi/binc/winc)の指定があるものを
// 対局とみなす。infinite・movetime は検討、ponder は相手の手番の先読みなので除く。
func isGameGo(args []string) bool {

	clock := false
	for i, a := range args {
		switch a {
		case "infinite", "movetime", "ponder":
			return false
		case "btime", "wtime", "byoyomi", "binc", "winc":
			if i+1 < len(args) {
				if _, err := strconv.ParseInt(args[i+1], 10, 64); err == nil {
					clock = true
				}
			}
		}
	}
	return clock
}

// go depth <n> / go nodes <n> をパースする。正の数でないものは指定が無いのと同じ。
func parseGoLimits(args []string) Limits {

	var l Limits
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "depth":
			if v, err := strconv.Atoi(args[i+1]); err == nil && v > 0 {
				l.Depth = v
			}
		case "nodes":
			if v, err := strconv.ParseInt(args[i+1], 10, 64); err == nil && v > 0 {
				l.Nodes = v
			}
		}
	}
	return l
}

// go の時間指定をパースし、この 1 手に使う時間を返す。
// infinite があれば、他の時間指定があっても 0(無制限)を返す。
// movetime があればその時間をそのまま使う(他の時間指定より優先する)。
// 無ければ btime/wtime/byoyomi/binc/winc から簡易な時間配分で計算する:
// 持ち時間/40 + (byoyomi + increment)の80%。全部使うと、持ち時間が尽きたときに
// 応答の遅れの分だけ時間切れになる。
// パースできる時間指定が無ければ 0(無制限)を返す。
func parseGoTime(args []string, turn TurnType) time.Duration {

	if slices.Contains(args, "infinite") {
		return 0
	}

	var btime, wtime, byoyomi, binc, winc, movetime int64
	for i := 0; i < len(args)-1; i++ {
		v, err := strconv.ParseInt(args[i+1], 10, 64)
		if err != nil {
			continue
		}
		switch args[i] {
		case "btime":
			btime = v
		case "wtime":
			wtime = v
		case "byoyomi":
			byoyomi = v
		case "binc":
			binc = v
		case "winc":
			winc = v
		case "movetime":
			movetime = v
		}
	}

	if movetime > 0 {
		return time.Duration(movetime) * time.Millisecond
	}

	var own, inc int64
	if turn == TurnBlack {
		own = btime
		inc = binc
	} else {
		own = wtime
		inc = winc
	}

	if own <= 0 && byoyomi <= 0 && inc <= 0 {
		return 0
	}

	//残りがわずかで 0 になっても、0 は無制限の意味なので返さない
	ms := max(own/40+(byoyomi+inc)*80/100, 1)

	return time.Duration(ms) * time.Millisecond
}
