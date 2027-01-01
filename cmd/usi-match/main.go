// Command usi-match は、2 つの USI エンジンを何局も対局させて、どちらが強いかを調べる開発用の道具。
//
// 探索や評価関数を変えたとき、変更の前後の exe を戦わせて、本当に強くなったかを確かめるのに使う:
//
//	usi-match -a new/shinte-engine.exe -b old/shinte-engine.exe -a-opt Threads=1 -b-opt Threads=1
//
// 既定では 1 手のノード数を決めて読ませる(go nodes)。エンジンを 1 スレッドにすれば、
// 混み具合や並列数に左右されず、何度でも同じ対局になる。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func main() {
	//2 回目の Ctrl+C では、後始末を待たずに終わる
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	go func() {
		<-ctx.Done()
		stop()
	}()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// config は 1 回の実行の設定。
type config struct {
	a, b player

	goArgs string     //go に続ける文字列。tc を使うなら空
	tc     *timeLimit //持ち時間。使わないなら nil

	pairs        int //2 局 1 組の数
	concurrency  int //同時に進める組の数
	seed         uint64
	openingPlies int
	maxPlies     int
	moveTimeout  time.Duration
	out          string //棋譜を書くファイル。空なら書かない
}

// timeLimit は持ち時間(ミリ秒)。加算は指すたびに増える。
type timeLimit struct {
	base, inc int64
}

const (
	exitOK          = 0
	exitError       = 1
	exitUsage       = 2
	exitInterrupted = 130
)

// run は終了コードを返す。結果は stdout、途中経過とエラーは stderr に出す。
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {

	cfg, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		fmt.Fprintln(stderr, "usi-match:", err)
		return exitUsage
	}

	var record io.Writer
	if cfg.out != "" {
		f, err := os.Create(cfg.out)
		if err != nil {
			fmt.Fprintln(stderr, "usi-match:", err)
			return exitError
		}
		defer f.Close()
		record = f
	}

	//option の名前の誤りなどに、何局も指してから気付くことが無いように、先に 1 度だけ繋ぐ
	for _, p := range []*player{&cfg.a, &cfg.b} {
		if err := p.check(ctx, cfg.moveTimeout); err != nil {
			fmt.Fprintf(stderr, "usi-match: %s: %v\n", p.label, err)
			return exitError
		}
	}
	fmt.Fprintf(stderr, "A: %s (%s)\nB: %s (%s)\n", cfg.a.name, cfg.a.path, cfg.b.name, cfg.b.path)

	m := newMatch(cfg, record, stderr)
	err = m.play(ctx)
	m.total.print(stdout, cfg)
	if err != nil {
		fmt.Fprintln(stderr, "usi-match:", err)
		return exitError
	}
	if ctx.Err() != nil {
		fmt.Fprintln(stderr, "usi-match: 中断しました。ここまでの結果です")
		return exitInterrupted
	}
	return exitOK
}

func parseFlags(args []string, stderr io.Writer) (config, error) {

	fs := flag.NewFlagSet("usi-match", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfg config
	fs.StringVar(&cfg.a.path, "a", "", "エンジン A の実行ファイル(必須)")
	fs.StringVar(&cfg.b.path, "b", "", "エンジン B の実行ファイル(必須)")
	aOpt := fs.String("a-opt", "", "A の option。`名前=値` を , で区切る")
	bOpt := fs.String("b-opt", "", "B の option。`名前=値` を , で区切る")
	fs.StringVar(&cfg.goArgs, "go", "nodes 20000", "1 手ごとに送る go の後に続ける`文字列`")
	tc := fs.String("tc", "", "持ち時間 `持ち時間ms+加算ms`。指定すると -go の代わりに時計を使い、時間切れは負けにする")
	games := fs.Int("games", 100, "対局数。先後を入れ替えた 2 局を 1 組にするので、奇数なら 1 局増やす")
	fs.IntVar(&cfg.concurrency, "c", 0, "同時に進める組の数(0 なら、-go では CPU の数の 1/4、-tc では 1)")
	fs.Uint64Var(&cfg.seed, "seed", 1, "序盤を決める乱数の種")
	fs.IntVar(&cfg.openingPlies, "opening-plies", 8, "序盤として勝手に指しておく手数")
	fs.IntVar(&cfg.maxPlies, "max-plies", 320, "この手数で決着が付かなければ引き分け")
	fs.DurationVar(&cfg.moveTimeout, "move-timeout", 60*time.Second, "1 手の応答を待つ上限。超えたら負け")
	fs.StringVar(&cfg.out, "o", "", "棋譜を 1 局 1 行で書く`ファイル`")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		return config{}, fmt.Errorf("余分な引数があります: %s", strings.Join(fs.Args(), " "))
	}

	cfg.a.label, cfg.b.label = "A", "B"
	if cfg.a.path == "" || cfg.b.path == "" {
		return config{}, errors.New("-a と -b に実行ファイルを指定してください")
	}
	var err error
	if cfg.a.options, err = parseOptions(*aOpt); err != nil {
		return config{}, fmt.Errorf("-a-opt: %w", err)
	}
	if cfg.b.options, err = parseOptions(*bOpt); err != nil {
		return config{}, fmt.Errorf("-b-opt: %w", err)
	}

	if *tc != "" {
		goSet := false
		fs.Visit(func(f *flag.Flag) { goSet = goSet || f.Name == "go" })
		if goSet {
			return config{}, errors.New("-go と -tc は同時に使えません")
		}
		if cfg.tc, err = parseTimeLimit(*tc); err != nil {
			return config{}, fmt.Errorf("-tc: %w", err)
		}
		cfg.goArgs = ""
	}

	if *games < 1 || cfg.openingPlies < 0 || cfg.maxPlies <= cfg.openingPlies || cfg.moveTimeout <= 0 || cfg.concurrency < 0 {
		return config{}, errors.New("-games・-opening-plies・-max-plies・-move-timeout・-c の値を確かめてください")
	}
	cfg.pairs = (*games + 1) / 2
	if cfg.concurrency == 0 {
		cfg.concurrency = 1
		if cfg.tc == nil {
			cfg.concurrency = max(1, runtime.NumCPU()/4)
		}
	}
	cfg.concurrency = min(cfg.concurrency, cfg.pairs)
	return cfg, nil
}

// option は setoption で送る 1 つ。
type option struct {
	name, value string
}

// parseOptions は "Threads=1,Book File=a b.db" の形を読む。送る順は書いた順。
func parseOptions(s string) ([]option, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var rtn []option
	for _, kv := range strings.Split(s, ",") {
		name, value, ok := strings.Cut(kv, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || strings.ContainsAny(kv, "\r\n") {
			return nil, fmt.Errorf("%q は 名前=値 の形ではありません", kv)
		}
		rtn = append(rtn, option{name, value})
	}
	return rtn, nil
}

func parseTimeLimit(s string) (*timeLimit, error) {
	base, inc, _ := strings.Cut(s, "+")
	var tc timeLimit
	var err error
	if tc.base, err = strconv.ParseInt(base, 10, 64); err != nil {
		return nil, fmt.Errorf("%q は 持ち時間ms+加算ms の形ではありません", s)
	}
	if inc != "" {
		if tc.inc, err = strconv.ParseInt(inc, 10, 64); err != nil {
			return nil, fmt.Errorf("%q は 持ち時間ms+加算ms の形ではありません", s)
		}
	}
	if tc.base < 0 || tc.inc < 0 || tc.base+tc.inc == 0 {
		return nil, fmt.Errorf("%q では指す時間がありません", s)
	}
	return &tc, nil
}
