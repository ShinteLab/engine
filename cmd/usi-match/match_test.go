package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ShinteLab/engine"
)

// テストバイナリ自身を偽のエンジンとして起動し、対局の進め方と判定を確かめる。

// fakeEnv が立っていれば、テストの代わりに偽のエンジンとして動く。
const fakeEnv = "USI_MATCH_FAKE_ENGINE"

func TestMain(m *testing.M) {
	if os.Getenv(fakeEnv) != "" {
		fakeEngine()
		return
	}
	os.Setenv(fakeEnv, "1") //ここから起動する子プロセスのため
	quitWait, interruptGrace = 300*time.Millisecond, 50*time.Millisecond

	//一時フォルダをここに作らせて、残っていないことを最後に確かめる
	tmp, err := os.MkdirTemp("", "usi-match-test-")
	if err != nil {
		panic(err)
	}
	for _, k := range []string{"TMP", "TEMP", "TMPDIR"} {
		os.Setenv(k, tmp)
	}
	code := m.Run()
	if left, _ := filepath.Glob(filepath.Join(tmp, "usi-match-*")); len(left) != 0 {
		fmt.Println("FAIL: temporary folders are left:", left)
		code = 1
	}
	os.RemoveAll(tmp)
	os.Exit(code)
}

// fakeEngine は option Mode で振る舞いを変えるエンジン。
func fakeEngine() {

	//渡されたフォルダのファイルを開いたままにする。Windows では、終わらせずに消そうとすると失敗する
	if dir, err := os.UserCacheDir(); err == nil && strings.Contains(dir, "usi-match-") {
		os.Create(filepath.Join(dir, fmt.Sprintf("fake-%d.log", os.Getpid())))
	}

	opts := map[string]string{}
	var b *shogi.Board
	for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
		cmd, rest, _ := strings.Cut(sc.Text(), " ")
		switch cmd {
		case "usi":
			fmt.Println("id name fake\noption name Mode type string default normal\noption name Book File type string default <empty>\nusiok")
		case "setoption":
			name, value, _ := strings.Cut(strings.TrimPrefix(rest, "name "), " value ")
			opts[name] = value
		case "isready":
			if opts["Mode"] == "crash at start" {
				os.Exit(3)
			}
			fmt.Println("readyok")
		case "position":
			b, _ = shogi.NewBoard(rest)
		case "quit":
			if opts["Mode"] == "hang" {
				select {}
			}
			return
		case "go":
			switch opts["Mode"] {
			case "resign":
				fmt.Println("bestmove resign")
			case "illegal":
				fmt.Println("bestmove 5e5d")
			case "broken move":
				fmt.Println("bestmove xyz")
			case "win":
				fmt.Println("bestmove win")
			case "silent", "hang":
			case "crash":
				fmt.Fprintln(os.Stderr, "fake crash")
				os.Exit(3)
			case "expect":
				//Book File に書かれたとおりの go が来なければ反則手を返す
				if rest != opts["Book File"] {
					fmt.Println("bestmove 5e5d")
					continue
				}
				fakeMove(b)
			case "slow":
				time.Sleep(60 * time.Millisecond)
				fakeMove(b)
			case "shuffle":
				for _, m := range []string{"2h3h", "3h2h", "8b7b", "7b8b"} {
					if b.Copy().Move(shogi.NewAction(m)) == nil {
						fmt.Println("bestmove " + m)
						break
					}
				}
			default:
				fakeMove(b)
			}
		}
	}
}

// fakeMove は、文字列の順で最初の合法手を指す。
func fakeMove(b *shogi.Board) {
	var moves []string
	for _, a := range b.Candidate() {
		moves = append(moves, a.String())
	}
	fmt.Println("info depth 1 score cp 0 pv " + slices.Min(moves))
	fmt.Println("bestmove " + slices.Min(moves))
}

func fakePlayer(label, mode string) player {
	return player{label: label, path: os.Args[0], name: "fake", options: []option{{"Mode", mode}}}
}

func fakeConfig(a, b string) config {
	return config{
		a: fakePlayer("A", a), b: fakePlayer("B", b),
		goArgs: "nodes 1", pairs: 1, concurrency: 1, seed: 1, maxPlies: 6, moveTimeout: 5 * time.Second,
	}
}

// 残した記録のフォルダを途中経過から読み、中身を確かめてから消す。フォルダの数を返す。
func takeRecords(t *testing.T, log string) int {
	t.Helper()
	n := 0
	for l := range strings.Lines(log) {
		_, dir, ok := strings.Cut(strings.TrimSpace(l), "記録を残しました: ")
		if !ok {
			continue
		}
		n++
		state, err := os.ReadFile(filepath.Join(dir, "usi-match.txt"))
		if err != nil {
			t.Errorf("no state: %v", err)
		}
		for _, want := range []string{"position startpos", "goroutine "} {
			if !strings.Contains(string(state), want) {
				t.Errorf("no %q in usi-match.txt:\n%.400s", want, state)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, stderrName("A"))); err != nil {
			t.Error(err)
		}
		if !strings.HasPrefix(filepath.Base(dir), "usi-match-") {
			t.Fatalf("unexpected folder: %s", dir)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err) //エンジンが残っていると消せない
		}
	}
	return n
}

// 1 組を指させて、結果・棋譜・途中経過を返す。
func playFake(t *testing.T, cfg config) (*match, string, string, error) {
	t.Helper()
	var record, log bytes.Buffer
	m := newMatch(cfg, &record, &log)
	err := m.play(t.Context())
	return m, record.String(), log.String(), err
}

// 決着の付き方ごとに、勝敗と理由が正しいこと。A の先手番と後手番の両方で見る。
func TestOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, a, b      string
		tc              *timeLimit
		win, loss, draw int
		reason          string
	}{
		{"投了", "resign", "normal", nil, 0, 2, 0, reasonResign},
		{"相手が投了", "normal", "resign", nil, 2, 0, 0, reasonResign},
		{"反則手", "illegal", "normal", nil, 0, 2, 0, reasonIllegal},
		{"読めない手", "normal", "broken move", nil, 2, 0, 0, reasonIllegal},
		{"成立しない宣言", "win", "normal", nil, 0, 2, 0, reasonFalseDeclare},
		{"手数の上限", "normal", "normal", nil, 0, 0, 2, reasonMaxPlies},
		{"時間切れ", "slow", "normal", &timeLimit{20, 10}, 0, 2, 0, reasonTime},
		{"時間内", "normal", "normal", &timeLimit{5000, 0}, 0, 0, 2, reasonMaxPlies},
		//動かなくなったら、その組は 1 局で終える
		{"応答なし", "silent", "normal", nil, 0, 1, 0, reasonNoResponse},
		{"quit も読まない", "normal", "hang", nil, 1, 0, 0, reasonNoResponse},
		{"異常終了", "normal", "crash", nil, 1, 0, 0, reasonExited},
		{"始める前に異常終了", "crash at start", "normal", nil, 0, 1, 0, reasonExited},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := fakeConfig(tc.a, tc.b)
			cfg.tc = tc.tc
			if tc.reason == reasonNoResponse {
				cfg.moveTimeout = 500 * time.Millisecond
			}
			m, _, log, err := playFake(t, cfg)
			if err != nil {
				t.Fatal(err)
			}
			g := m.total
			if g.win != tc.win || g.loss != tc.loss || g.draw != tc.draw || g.reasons[tc.reason] != g.games() {
				t.Errorf("%d-%d-%d %v, want %d-%d-%d %s", g.win, g.loss, g.draw, g.reasons, tc.win, tc.loss, tc.draw, tc.reason)
			}
			//負けた側に問題があったときは、途中経過にも出す
			noted := tc.reason != reasonResign && tc.reason != reasonMaxPlies
			if strings.Contains(log, tc.reason) != noted {
				t.Errorf("log: %q", log)
			}
			//動かなくなった組だけ、記録を残す
			want := 0
			if tc.reason == reasonNoResponse || tc.reason == reasonExited {
				want = 1
			}
			if got := takeRecords(t, log); got != want {
				t.Errorf("%d records are kept, want %d\n%s", got, want, log)
			}
		})
	}
}

// 同じ手の繰り返しは千日手で引き分けること。
func TestRepetitionGame(t *testing.T) {
	t.Parallel()
	cfg := fakeConfig("shuffle", "shuffle")
	cfg.maxPlies = 100
	m, record, _, err := playFake(t, cfg)
	if err != nil || m.total.draw != 2 || m.total.reasons[reasonRepetition] != 2 {
		t.Errorf("err=%v %+v\n%s", err, m.total, record)
	}
}

// go の内容と、空白を含む option がそのまま届くこと。
func TestGoArguments(t *testing.T) {
	for _, tc := range []struct {
		goArgs string
		tc     *timeLimit
		want   string
	}{
		{"depth 3", nil, "depth 3"},
		{"", &timeLimit{60000, 0}, "btime 60000 wtime 60000 binc 0 winc 0"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()
			cfg := fakeConfig("expect", "normal")
			cfg.goArgs, cfg.tc = tc.goArgs, tc.tc
			cfg.a.options = append(cfg.a.options, option{"Book File", tc.want})
			cfg.maxPlies = 1 //時計が減る前の 1 手だけ
			m, _, log, err := playFake(t, cfg)
			if err != nil || m.total.draw != 2 {
				t.Errorf("err=%v %+v\n%s", err, m.total, log)
			}
		})
	}
}

// 同じ設定なら、並列数によらず同じ棋譜が同じ順に出ること。2 局 1 組で序盤が同じで、先後が入れ替わること。
func TestRecordDoesNotDependOnConcurrency(t *testing.T) {
	t.Parallel()
	cfg := fakeConfig("normal", "normal")
	cfg.pairs, cfg.openingPlies, cfg.maxPlies = 6, 6, 9
	_, serial, _, err := playFake(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.concurrency = 4
	if _, parallel, _, err := playFake(t, cfg); err != nil || parallel != serial {
		t.Errorf("err=%v\n%s\nwant\n%s", err, parallel, serial)
	}

	lines := strings.Split(strings.TrimSpace(serial), "\n")
	if len(lines) != 12 {
		t.Fatalf("%d lines:\n%s", len(lines), serial)
	}
	openings := map[string]bool{}
	for i := 0; i < len(lines); i += 2 {
		x, y := strings.Split(lines[i], "\t"), strings.Split(lines[i+1], "\t")
		if x[0] != fmt.Sprint(i/2+1) || y[0] != x[0] || x[1] != "A=先手" || y[1] != "A=後手" {
			t.Errorf("pair %d:\n%s\n%s", i/2+1, lines[i], lines[i+1])
		}
		ox, oy := strings.Fields(x[4])[:2+6], strings.Fields(y[4])[:2+6]
		if !slices.Equal(ox, oy) {
			t.Errorf("pair %d: openings differ: %v %v", i/2+1, ox, oy)
		}
		openings[strings.Join(ox, " ")] = true
	}
	if len(openings) < 5 {
		t.Errorf("only %d different openings", len(openings))
	}
}

// 続けて動かなくなったら止まること。
func TestStopsWhenEnginesKeepBreaking(t *testing.T) {
	t.Parallel()
	cfg := fakeConfig("normal", "crash")
	cfg.pairs = 20
	m, _, log, err := playFake(t, cfg)
	if n := takeRecords(t, log); n != m.total.win {
		t.Errorf("%d records for %d broken pairs", n, m.total.win)
	}
	if err != errTooManyBroken || m.total.win < maxBrokenPairs || m.total.win > maxBrokenPairs+cfg.concurrency {
		t.Errorf("err=%v %+v", err, m.total)
	}
}

// 落ちたエンジンの標準エラーと、止まったときに書き出させる時間が渡ること。
func TestBrokenPairKeepsEvidence(t *testing.T) {
	t.Parallel()
	r := playPair(t.Context(), fakeConfig("normal", "crash"), 0)
	if r.kept == "" || r.err != nil {
		t.Fatalf("%+v", r)
	}
	defer os.RemoveAll(r.kept)
	if b, err := os.ReadFile(filepath.Join(r.kept, "usi-match.txt")); err != nil || !strings.Contains(string(b), `最後に送った行 "go nodes 1"`) {
		t.Errorf("state: %.300s %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(r.kept, stderrName("B"))); err != nil || !strings.Contains(string(b), "fake crash") {
		t.Errorf("stderr: %q %v", b, err)
	}
	for timeout, want := range map[time.Duration]time.Duration{time.Minute: 30 * time.Second, time.Second: time.Second} {
		if got := stallAfter(timeout); got != want {
			t.Errorf("stallAfter(%v) = %v, want %v", timeout, got, want)
		}
	}
}

// 中断すると、終わった対局の結果を残してすぐ戻ること。
func TestInterrupt(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, log bytes.Buffer
	time.AfterFunc(700*time.Millisecond, cancel)
	begin := time.Now()
	code := run(ctx, []string{
		"-a", os.Args[0], "-b", os.Args[0], "-a-opt", "Mode=silent", "-c", "2", "-opening-plies", "0",
	}, &out, &log)
	if d := time.Since(begin); code != exitInterrupted || d > 4*time.Second {
		t.Errorf("code=%d after %v", code, d)
	}
	if !strings.Contains(out.String(), "対局数        0") || !strings.Contains(log.String(), "中断") {
		t.Errorf("%s\n%s", out.String(), log.String())
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	record := filepath.Join(t.TempDir(), "games.txt")
	var out, log bytes.Buffer
	code := run(t.Context(), []string{
		"-a", os.Args[0], "-b", os.Args[0], "-b-opt", "Mode=resign, Book File=a b", "-games", "3", "-o", record,
	}, &out, &log)
	if code != exitOK {
		t.Fatalf("code=%d\n%s", code, log.String())
	}
	for _, want := range []string{"対局数        4", "4 勝 0 敗 0 分(先手で 2/2 勝、後手で 2/2 勝)", "100.0%", "求められません", "投了 4", "Book File=a b"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out.String())
		}
	}
	if b, err := os.ReadFile(record); err != nil || strings.Count(string(b), "A の勝ち\t投了\tstartpos moves ") != 4 {
		t.Errorf("record: %v\n%s", err, b)
	}
}

// 設定の誤りは、対局を始める前にエラーにすること。
func TestRunRejectsBadSettings(t *testing.T) {
	t.Parallel()
	self := os.Args[0]
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{nil, exitUsage, "-a と -b"},
		{[]string{"-a", self, "-b", self, "-a-opt", "Threads"}, exitUsage, "名前=値"},
		{[]string{"-a", self, "-b", self, "-go", "depth 1", "-tc", "1000+0"}, exitUsage, "同時に"},
		{[]string{"-a", self, "-b", self, "-tc", "0+0"}, exitUsage, "指す時間"},
		{[]string{"-a", self, "-b", self, "-tc", "fast"}, exitUsage, "持ち時間ms"},
		{[]string{"-a", self, "-b", self, "-games", "0"}, exitUsage, "-games"},
		{[]string{"-a", self, "-b", self, "extra"}, exitUsage, "extra"},
		{[]string{"-a", self, "-b", self, "-b-opt", "Threads=1"}, exitError, `B: option "Threads" は宣言されていません`},
		{[]string{"-a", self + ".missing", "-b", self}, exitError, "A: "},
	} {
		var out, log bytes.Buffer
		if code := run(t.Context(), tc.args, &out, &log); code != tc.code || !strings.Contains(log.String(), tc.want) {
			t.Errorf("%v: code=%d, want %d with %q\n%s", tc.args, code, tc.code, tc.want, log.String())
		}
	}
}

// 指させる前の判定。
func TestAdjudicate(t *testing.T) {
	const perpetual = "sfen 5R3/9/9/9/4k4/9/9/9/8K b - 1 moves" +
		" 4a5a 5e4e 5a4a 4e5e 4a5a 5e4e 5a4a 4e5e 4a5a 5e4e 5a4a 4e5e"
	for _, tc := range []struct {
		name, pos string
		plies     int
		winner    int
		reason    string
	}{
		{"続く", "startpos", 5, 0, ""},
		{"上限", "startpos", 6, draw, reasonMaxPlies},
		{"後手が詰み", "sfen 4k4/4G4/4P4/9/9/9/9/9/4K4 w - 1", 6, 0, reasonMate},
		{"先手が詰み", "sfen 4k4/9/9/9/9/9/4p4/4g4/4K4 b - 1", 0, 1, reasonMate},
		{"先手が宣言できる", "sfen PPPPPPPPP/P3K4/9/9/9/9/9/9/8k b 2R8G 1", 0, 0, reasonDeclare},
		{"後手が宣言できる", "sfen 8K/9/9/9/9/9/9/p3k4/ppppppppp w 2r7g 1", 0, 1, reasonDeclare},
		{"先手の連続王手", perpetual, 0, 1, reasonPerpetual},
	} {
		b, err := shogi.NewBoard(tc.pos)
		if err != nil {
			t.Fatal(err)
		}
		winner, reason, over := adjudicate(b, tc.plies, 6)
		if winner != tc.winner || reason != tc.reason || over != (tc.reason != "") {
			t.Errorf("%s: %d %q %v, want %d %q", tc.name, winner, reason, over, tc.winner, tc.reason)
		}
	}
}

// 序盤は種と組の番号だけで決まり、そこから普通に指せる局面であること。
func TestMakeOpening(t *testing.T) {
	seen := map[string]int{}
	for pair := range 10 {
		moves := makeOpening(1, pair, 8)
		if len(moves) != 8 || !slices.Equal(moves, makeOpening(1, pair, 8)) {
			t.Fatalf("pair %d: %v", pair, moves)
		}
		b, err := shogi.NewBoard(shogi.StartPos)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range moves {
			if err := b.Move(shogi.NewAction(m)); err != nil {
				t.Fatalf("pair %d: %v", pair, err)
			}
		}
		if _, _, over := adjudicate(b, 8, 100); over || b.InCheck() {
			t.Errorf("pair %d: unusable position %v", pair, moves)
		}
		seen[strings.Join(moves, " ")]++
	}
	if len(seen) < 9 {
		t.Errorf("only %d different openings", len(seen))
	}
	if slices.Equal(makeOpening(1, 0, 8), makeOpening(2, 0, 8)) {
		t.Error("the seed is not used")
	}
	if got := makeOpening(1, 0, 0); len(got) != 0 {
		t.Errorf("no plies: %v", got)
	}
}
