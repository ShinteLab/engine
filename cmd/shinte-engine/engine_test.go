package main

import (
	"bufio"
	"io"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ShinteLab/core/usi"
	"github.com/ShinteLab/engine"
)

const waitLimit = 10 * time.Second

// session は io.Pipe で動かすエンジン。
type session struct {
	t     *testing.T
	in    *io.PipeWriter
	lines chan string
	infos []usi.Info //expect が読み飛ばした info。次の go で消す
}

func start(t *testing.T, en shogi.Engine) *session {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(prev) })

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &session{t: t, in: inW, lines: make(chan string, 4096)}
	finished := make(chan struct{})
	go func() {
		shogi.NewUSI(outW, inR, en).Start()
		outW.Close()
		close(finished)
	}()
	go func() {
		for sc := bufio.NewScanner(outR); sc.Scan(); {
			s.lines <- sc.Text()
		}
	}()
	t.Cleanup(func() {
		inW.Close()
		select {
		case <-finished:
		case <-time.After(waitLimit):
			t.Error("the engine did not stop")
		}
	})
	return s
}

func (s *session) send(lines ...string) {
	s.t.Helper()
	for _, l := range lines {
		if strings.HasPrefix(l, "go") {
			s.infos = nil
		}
		if _, err := io.WriteString(s.in, l+"\n"); err != nil {
			s.t.Fatalf("send %q: %v", l, err)
		}
	}
}

// next は次の行を返す。
func (s *session) next() string {
	s.t.Helper()
	select {
	case l := <-s.lines:
		return l
	case <-time.After(waitLimit):
		s.t.Fatal("timeout waiting for the engine")
		return ""
	}
}

// answer は info を溜めながら、info 以外の次の行を返す。
func (s *session) answer() string {
	s.t.Helper()
	for {
		l := s.next()
		in, ok := usi.ParseInfo(l)
		if !ok {
			return l
		}
		s.infos = append(s.infos, in)
	}
}

func (s *session) lastInfo() usi.Info {
	s.t.Helper()
	if len(s.infos) == 0 {
		s.t.Fatal("no info")
	}
	return s.infos[len(s.infos)-1]
}

func TestUSIResponse(t *testing.T) {
	s := start(t, newEngine("1.2.3"))
	s.send("usi")
	if got := s.answer(); got != "id name shinte-engine 1.2.3" {
		t.Errorf("got %q", got)
	}
	if got := s.answer(); got != "id author ShinteLab" {
		t.Errorf("got %q", got)
	}
	want := []struct {
		name         string
		def          string
		lower, upper int
	}{
		{"Threads", strconv.Itoa(newEngine("").set.threads), 1, 256},
		{"USI_Hash", "16", 1, 1024},
		{"DepthLimit", "0", 0, 127},
		{"MultiPV", "1", 1, 128},
		{"ResignValue", "99999", 0, 99999},
	}
	for _, w := range want {
		line := s.answer()
		o, ok := usi.ParseOption(line)
		if !ok || o.Name != w.name || o.Type != "spin" || o.Default != w.def || o.Min != w.lower || o.Max != w.upper {
			t.Errorf("got %q, want %+v", line, w)
		}
	}
	if got := s.answer(); got != "usiok" {
		t.Errorf("got %q", got)
	}
}

func TestSetOption(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	defer slog.SetDefault(prev)

	base := settings{threads: 2, hashMB: 32, depthLimit: 5, multiPV: 2, resign: 3000}
	for _, tc := range []struct {
		name, value string
		want        settings
	}{
		{"Threads", "4", settings{4, 32, 5, 2, 3000}},
		{"Threads", "0", settings{1, 32, 5, 2, 3000}},
		{"Threads", "1000", settings{256, 32, 5, 2, 3000}},
		{"USI_Hash", "64", settings{2, 64, 5, 2, 3000}},
		{"USI_Hash", "-5", settings{2, 1, 5, 2, 3000}},
		{"USI_Hash", "99999999999999999999999", settings{2, 1024, 5, 2, 3000}},
		{"USI_Hash", "-99999999999999999999999", settings{2, 1, 5, 2, 3000}},
		{"DepthLimit", "0", settings{2, 32, 0, 2, 3000}},
		{"DepthLimit", "128", settings{2, 32, 127, 2, 3000}},
		{"MultiPV", "3", settings{2, 32, 5, 3, 3000}},
		{"MultiPV", "0", settings{2, 32, 5, 1, 3000}},
		{"MultiPV", "500", settings{2, 32, 5, 128, 3000}},
		{"ResignValue", "2500", settings{2, 32, 5, 2, 2500}},
		{"ResignValue", "-1", settings{2, 32, 5, 2, 0}},
		{"ResignValue", "100000", settings{2, 32, 5, 2, 99999}},
		//数でない値と、知らない名前は無視する
		{"Threads", "", base},
		{"Threads", "many", base},
		{"USI_Hash", "1.5", base},
		{"USI_Ponder", "true", base},
		{"threads", "4", base},
	} {
		e := newEngine("")
		e.set = base
		e.SetOption(tc.name, tc.value)
		if e.set != tc.want {
			t.Errorf("SetOption(%q, %q) = %+v, want %+v", tc.name, tc.value, e.set, tc.want)
		}
	}
}

// 置換表は手をまたいで残り、usinewgame の後の最初の探索で消え、大きさが変われば作り直すこと。
func TestTableLifetime(t *testing.T) {
	e := newEngine("")
	s := start(t, e)

	//最初の深さの hashfull は、前の探索が残っていれば 0 より大きい
	first := func(cmds ...string) int {
		t.Helper()
		s.send(cmds...)
		s.send("position startpos", "go")
		if got := s.answer(); !strings.HasPrefix(got, "bestmove ") {
			t.Fatalf("got %q", got)
		}
		return s.infos[0].HashFullPerMille
	}

	if got := first("setoption name USI_Hash value 1", "setoption name DepthLimit value 4", "setoption name Threads value 1"); got != 0 {
		t.Errorf("first search: hashfull=%d, want 0", got)
	}
	table := e.table
	if got := first(); got == 0 {
		t.Error("the table is not reused in the next search")
	}
	if got := first("usinewgame"); got != 0 {
		t.Errorf("after usinewgame: hashfull=%d, want 0", got)
	}
	if got := first(); got == 0 {
		t.Error("usinewgame cleared the table twice")
	}
	if e.table != table {
		t.Error("the table was replaced although its size did not change")
	}
	if got := first("setoption name USI_Hash value 2"); got != 0 {
		t.Errorf("after the size change: hashfull=%d, want 0", got)
	}
	if e.table == table || e.tableMB != 2 {
		t.Errorf("the table was not rebuilt (tableMB=%d)", e.tableMB)
	}
}

// 探索中に設定と usinewgame が来ても、探索は続き、次の探索から効くこと(-race でも見る)。
func TestSettingsDuringSearch(t *testing.T) {
	s := start(t, newEngine(""))
	s.send("setoption name USI_Hash value 1", "position startpos", "go infinite")
	for range 20 {
		s.send("setoption name USI_Hash value 2", "setoption name Threads value 1",
			"setoption name DepthLimit value 2", "usinewgame")
	}
	s.send("isready")
	if got := s.answer(); got != "readyok" {
		t.Fatalf("got %q", got)
	}
	s.send("stop")
	if got := s.answer(); !strings.HasPrefix(got, "bestmove ") {
		t.Fatalf("got %q", got)
	}
	s.send("go")
	s.answer()
	if got := s.lastInfo().Depth; got != 2 {
		t.Errorf("depth=%d, want 2", got)
	}
}

// 止まるきっかけが無い go は、決めた時間で指すこと。
func TestGoWithoutLimit(t *testing.T) {
	for _, cmd := range []string{"go", "go btime 0 wtime 0", "go btime 0 wtime 0 byoyomi 0"} {
		t.Run(cmd, func(t *testing.T) {
			e := newEngine("")
			e.thinkTime = 50 * time.Millisecond
			s := start(t, e)
			s.send("position startpos")
			begin := time.Now()
			s.send(cmd)
			if got := s.answer(); !strings.HasPrefix(got, "bestmove ") {
				t.Fatalf("got %q", got)
			}
			if d := time.Since(begin); d < e.thinkTime {
				t.Errorf("answered after %v, want at least %v", d, e.thinkTime)
			}
		})
	}
}

// go infinite と DepthLimit には、その時間を使わないこと。
func TestThinkTimeIsNotUsed(t *testing.T) {
	e := newEngine("")
	e.thinkTime = time.Nanosecond
	s := start(t, e)
	s.send("position startpos", "go infinite")
	for {
		in, ok := usi.ParseInfo(s.next())
		if !ok {
			t.Fatal("go infinite answered without stop")
		}
		if in.Depth >= 4 {
			break
		}
	}
	s.send("stop")
	s.answer()

	s.send("setoption name DepthLimit value 4", "go")
	s.answer()
	if got := s.lastInfo().Depth; got != 4 {
		t.Errorf("DepthLimit 4: depth=%d", got)
	}
}

// 持ち時間があれば、DepthLimit が 0 なら期限まで読むこと。
func TestUsesClock(t *testing.T) {
	s := start(t, newEngine(""))
	s.send("position startpos")
	begin := time.Now()
	s.send("go movetime 300")
	s.answer()
	if d := time.Since(begin); d < 300*time.Millisecond {
		t.Errorf("answered after %v", d)
	}
}

// info の項目が全部届くこと。
func TestInfoFields(t *testing.T) {
	s := start(t, newEngine(""))
	s.send("setoption name USI_Hash value 1", "setoption name Threads value 1", mate3Position, "go")
	if got := s.answer(); got != "bestmove 9i5i" {
		t.Errorf("got %q", got)
	}
	in := s.lastInfo()
	if in.Depth != 3 || in.SelDepth < 3 || in.Nodes == 0 || in.ScoreMate != 3 ||
		in.HashFullPerMille == 0 || len(in.PV) == 0 {
		t.Errorf("info=%+v", in)
	}
}

func TestResignWhenMated(t *testing.T) {
	s := start(t, newEngine(""))
	s.send("position sfen 4k4/4G4/4P4/9/9/9/9/9/4K4 w - 1", "go")
	if got := s.answer(); got != "bestmove resign" {
		t.Errorf("got %q", got)
	}
}

func TestGoMate(t *testing.T) {
	s := start(t, newEngine(""))
	for _, tc := range []struct{ position, cmd, want string }{
		{"sfen 4k4/9/4P4/9/9/9/9/9/4K4 b G 1", "go mate infinite", "checkmate G*5b"},
		{"startpos", "go mate infinite", "checkmate nomate"},
		//王手が続いて、とても読み切れない局面
		{"sfen 4k4/9/9/9/9/9/9/9/4K4 b RB 1", "go mate 100", "checkmate timeout"},
	} {
		s.send("position "+tc.position, tc.cmd)
		if got := s.answer(); got != tc.want {
			t.Errorf("%s / %s: got %q, want %q", tc.position, tc.cmd, got, tc.want)
		}
	}
}

// 既定値が宣言した範囲に入っていること。
func TestDefaultsAreInRange(t *testing.T) {
	for _, o := range newEngine("").Options() {
		n, err := strconv.Atoi(o.Default)
		if err != nil || n < o.Min || n > o.Max {
			t.Errorf("%+v", o)
		}
	}
}

const (
	mate3Position = "position sfen 3pk1p2/3p1pp2/9/9/9/9/9/9/R7K b G 1"
	//王手されていて、飛車を取るしかない
	onlyMovePosition = "position sfen 4k4/9/9/9/9/9/9/1r7/K8 b - 1"
)

// 詰みを証明したら、時間が余っていても指すこと。
func TestAnswersEarlyOnMate(t *testing.T) {
	for _, cmd := range []string{"go byoyomi 60000", "go movetime 60000", "go"} {
		t.Run(cmd, func(t *testing.T) {
			e := newEngine("")
			e.thinkTime = time.Minute
			s := start(t, e)
			s.send(mate3Position, cmd)
			//時間いっぱい読めば waitLimit を超えて落ちる
			if got := s.answer(); got != "bestmove 9i5i" {
				t.Errorf("got %q", got)
			}
			if in := s.lastInfo(); in.ScoreMate != 3 || in.Depth > 3 {
				t.Errorf("info=%+v", in)
			}
		})
	}
}

// 合法手が 1 つなら、対局ではすぐ指し、検討では読み続けること。
func TestOnlyMove(t *testing.T) {
	s := start(t, newEngine(""))

	s.send(onlyMovePosition, "go byoyomi 60000")
	if got := s.answer(); got != "bestmove 9i8h" {
		t.Errorf("got %q", got)
	}
	if in := s.lastInfo(); in.Depth != 1 || len(in.PV) != 1 {
		t.Errorf("info=%+v", in)
	}

	begin := time.Now()
	s.send("go movetime 300")
	s.answer()
	if d := time.Since(begin); d < 300*time.Millisecond || s.lastInfo().Depth <= 1 {
		t.Errorf("movetime: answered after %v at depth %d", d, s.lastInfo().Depth)
	}
}

// go infinite では、詰みを証明しても stop まで答えないこと。
func TestInfiniteHoldsMate(t *testing.T) {
	s := start(t, newEngine(""))
	s.send(mate3Position, "go infinite", "isready")
	if got := s.answer(); got != "readyok" {
		t.Fatalf("got %q", got)
	}
	time.Sleep(200 * time.Millisecond)
	s.send("isready")
	if got := s.answer(); got != "readyok" {
		t.Fatalf("answered before stop: %q", got)
	}
	s.send("stop")
	if got := s.answer(); got != "bestmove 9i5i" {
		t.Errorf("got %q", got)
	}
}

// 最後に出た候補の組を返す。
func (s *session) lastLines() []usi.Info {
	s.t.Helper()
	for i := len(s.infos) - 1; i >= 0; i-- {
		if s.infos[i].MultiPV == 1 {
			return s.infos[i:]
		}
	}
	s.t.Fatal("no multipv info")
	return nil
}

// MultiPV を増やすと候補がその数だけ出て、bestmove が 1 番手と一致し、1 に戻すと元どおりになること。
func TestMultiPV(t *testing.T) {
	s := start(t, newEngine(""))
	s.send("setoption name DepthLimit value 4", "setoption name MultiPV value 3", "position startpos", "go")
	best := s.answer()
	lines := s.lastLines()
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3", len(lines))
	}
	seen := map[string]bool{}
	for k, in := range lines {
		if in.MultiPV != k+1 || in.Depth != 4 || len(in.PV) == 0 || seen[in.PV[0]] {
			t.Errorf("rank %d: %+v", k+1, in)
			continue
		}
		seen[in.PV[0]] = true
	}
	if best != "bestmove "+lines[0].PV[0] {
		t.Errorf("got %q, want rank 1 %s", best, lines[0].PV[0])
	}

	s.send("setoption name MultiPV value 1", "go")
	s.answer()
	for _, in := range s.infos {
		if in.MultiPV != 0 {
			t.Errorf("multipv is sent for a single line: %+v", in)
		}
	}
}

// 複数の候補を出しているとき、1 番手の詰みで止まるのは対局だけで、検討では時間まで読むこと。
func TestMultiPVMate(t *testing.T) {
	s := start(t, newEngine(""))
	s.send("setoption name MultiPV value 3", mate3Position, "go byoyomi 60000")
	//時間いっぱい読めば waitLimit を超えて落ちる
	if got := s.answer(); got != "bestmove 9i5i" {
		t.Errorf("game: got %q", got)
	}

	begin := time.Now()
	s.send("go movetime 300")
	if got := s.answer(); got != "bestmove 9i5i" {
		t.Errorf("analysis: got %q", got)
	}
	if d := time.Since(begin); d < 300*time.Millisecond {
		t.Errorf("analysis: answered after %v", d)
	}
}

// go nodes / go depth の上限で指すこと。期限が無くても 10 秒の打ち切りは付かず、
// 1 スレッドなら何度でも同じ読みになること。
func TestGoLimits(t *testing.T) {
	e := newEngine("")
	e.thinkTime = time.Nanosecond //使われれば深さ 1 で終わる
	s := start(t, e)
	s.send("setoption name Threads value 1", "position startpos")

	var first []usi.Info
	for range 2 {
		s.send("usinewgame", "go nodes 5000")
		s.answer()
		if in := s.lastInfo(); in.Nodes > 5000 || in.Depth < 3 {
			t.Errorf("nodes: %+v", in)
		}
		for i := range s.infos {
			s.infos[i].TimeMS, s.infos[i].NPS = 0, 0
		}
		if first == nil {
			first = s.infos
		} else if !reflect.DeepEqual(first, s.infos) {
			t.Errorf("the second search differs:\n%+v\n%+v", first, s.infos)
		}
	}

	for _, tc := range []struct {
		limit, cmd string
		want       int
	}{
		{"0", "go depth 3", 3},
		{"2", "go depth 3", 2},
		{"4", "go depth 3", 3},
		{"0", "go byoyomi 60000 depth 2", 2},
	} {
		s.send("setoption name DepthLimit value "+tc.limit, tc.cmd)
		s.answer()
		if got := s.lastInfo().Depth; got != tc.want {
			t.Errorf("DepthLimit %s, %s: depth=%d, want %d", tc.limit, tc.cmd, got, tc.want)
		}
	}
}

// 大きく負けているときの投了。対局のときだけで、既定では投了しないこと。
func TestResignValue(t *testing.T) {
	const (
		//後手番。先手の持ち駒が多く、詰んではいないが大差
		losing = "position sfen 4k4/9/9/9/9/9/PPPPPPPPP/9/4K4 w 2R2B2G 1"
		//同じ局面の先手番。大差で勝っている
		winning = "position sfen 4k4/9/9/9/9/9/PPPPPPPPP/9/4K4 b 2R2B2G 1"
	)
	s := start(t, newEngine(""))
	s.send("setoption name DepthLimit value 3", "setoption name Threads value 1")
	for _, tc := range []struct {
		name, position, value, cmd string
		resign                     bool
	}{
		{"既定", losing, "99999", "go byoyomi 1000", false},
		{"対局", losing, "3000", "go byoyomi 1000", true},
		{"持ち時間が 0", losing, "3000", "go btime 0 wtime 0", true},
		{"差が届かない", losing, "50000", "go byoyomi 1000", false},
		{"勝っている", winning, "3000", "go byoyomi 1000", false},
		{"movetime", losing, "3000", "go movetime 1000", false},
		{"nodes", losing, "3000", "go nodes 5000", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.send("setoption name ResignValue value "+tc.value, tc.position, tc.cmd)
			got := s.answer()
			if (got == "bestmove resign") != tc.resign {
				t.Errorf("got %q, last score %d", got, s.lastInfo().ScoreCP)
			}
			//投了するときも、評価値は出す
			if in := s.lastInfo(); in.Depth != 3 {
				t.Errorf("info=%+v", in)
			}
		})
	}

	s.send("setoption name ResignValue value 3000", losing, "go infinite", "stop")
	if got := s.answer(); got == "bestmove resign" {
		t.Error("resigned in analysis")
	}
}

func TestShouldResign(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scores []int
		value  int
		want   bool
	}{
		{"続けて悪い", []int{-100, -3000, -3500}, 3000, true},
		{"詰まされる", []int{-3200, -1048574}, 3000, true},
		{"ちょうど", []int{-3000, -3000}, 3000, true},
		{"最後だけ悪い(打ち切りかもしれない)", []int{-500, -4000}, 3000, false},
		{"持ち直した", []int{-4000, -4000, -2000}, 3000, false},
		{"1 つの深さしか読んでいない", []int{-9000}, 3000, false},
		{"読めていない", nil, 3000, false},
		{"投了しない設定", []int{-1048570, -1048574}, resignNever, false},
		{"互角でも投了する設定", []int{0, 0}, 0, true},
	} {
		if got := shouldResign(tc.scores, tc.value); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
