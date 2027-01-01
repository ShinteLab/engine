package shogi_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/ShinteLab/core/usi"
	"github.com/ShinteLab/engine"
)

// option の宣言・usinewgame・go infinite の見分けのテスト。

var allOptions = []struct {
	opt  shogi.Option
	line string
	want usi.Option //core/usi で読み戻した形
}{
	{
		shogi.Option{Name: "USI_Hash", Type: shogi.OptionSpin, Default: "16", Min: 1, Max: 1024},
		"option name USI_Hash type spin default 16 min 1 max 1024",
		usi.Option{Name: "USI_Hash", Type: "spin", Default: "16", HasDefault: true, Min: 1, Max: 1024, HasMin: true, HasMax: true},
	},
	{
		shogi.Option{Name: "Own Book", Type: shogi.OptionCheck, Default: "true"},
		"option name Own Book type check default true",
		usi.Option{Name: "Own Book", Type: "check", Default: "true", HasDefault: true},
	},
	{
		shogi.Option{Name: "Style", Type: shogi.OptionCombo, Default: "Normal", Vars: []string{"Solid", "Normal", "Very Risky"}},
		"option name Style type combo default Normal var Solid var Normal var Very Risky",
		usi.Option{Name: "Style", Type: "combo", Default: "Normal", HasDefault: true, Vars: []string{"Solid", "Normal", "Very Risky"}},
	},
	{
		shogi.Option{Name: "Clear Hash", Type: shogi.OptionButton},
		"option name Clear Hash type button",
		usi.Option{Name: "Clear Hash", Type: "button"},
	},
	{
		shogi.Option{Name: "Comment", Type: shogi.OptionString},
		"option name Comment type string default <empty>",
		usi.Option{Name: "Comment", Type: "string", HasDefault: true},
	},
	{
		shogi.Option{Name: "BookFile", Type: shogi.OptionFilename, Default: "my book.db"},
		"option name BookFile type filename default my book.db",
		usi.Option{Name: "BookFile", Type: "filename", Default: "my book.db", HasDefault: true},
	},
}

func TestOptionString(t *testing.T) {
	for _, tc := range allOptions {
		if got := tc.opt.String(); got != tc.line {
			t.Errorf("got  %q\nwant %q", got, tc.line)
		}
		got, ok := usi.ParseOption(tc.opt.String())
		if !ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ParseOption(%q) = %+v, %v\nwant %+v", tc.opt.String(), got, ok, tc.want)
		}
	}
}

// 宣言と usinewgame を受け取るエンジン
type declaringEngine struct {
	quickEngine
	newGames chan struct{}
}

func (e *declaringEngine) Options() []shogi.Option {
	var opts []shogi.Option
	for _, tc := range allOptions {
		opts = append(opts, tc.opt)
	}
	return opts
}

func (e *declaringEngine) NewGame() { e.newGames <- struct{}{} }

// option の行が、id の後・usiok の前に宣言した順で出ること。
func TestUSIDeclaresOptions(t *testing.T) {
	h := startHarness(t, &declaringEngine{})
	h.send(t, "usi")
	h.expect(t, "id name nomove")
	h.expect(t, "id author test")
	for _, tc := range allOptions {
		h.expect(t, tc.line)
	}
	h.expect(t, "usiok")
}

// 拡張インターフェースを実装していないエンジンの動きは変わらないこと。
func TestUSIWithoutDeclaration(t *testing.T) {
	h := startHarness(t, &quickEngine{})
	h.send(t, "usi")
	h.expect(t, "id name nomove")
	h.expect(t, "id author test")
	h.expect(t, "usiok")
	h.send(t, "usinewgame")
	h.send(t, "isready")
	h.expect(t, "readyok")
}

func TestUSINewGame(t *testing.T) {
	en := &declaringEngine{newGames: make(chan struct{}, 8)}
	h := startHarness(t, en)
	h.send(t, "isready")
	h.expect(t, "readyok")
	if n := len(en.newGames); n != 0 {
		t.Errorf("NewGame was called %d times before usinewgame", n)
	}
	h.send(t, "usinewgame")
	h.send(t, "isready")
	h.expect(t, "readyok")
	if n := len(en.newGames); n != 1 {
		t.Errorf("NewGame was called %d times, want 1", n)
	}
}

// 受け取った ctx が go infinite のものかを知らせるエンジン
type infiniteEngine struct {
	noMoveEngine
	got chan bool
}

func (e *infiniteEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	e.got <- shogi.Infinite(ctx)
	return shogi.NewAction("7g7f"), nil
}

func (e *infiniteEngine) GetMate(ctx context.Context, b *shogi.Board) ([]*shogi.Action, error) {
	e.got <- shogi.Infinite(ctx)
	return nil, nil
}

func TestInfinite(t *testing.T) {
	if shogi.Infinite(context.Background()) {
		t.Error("Infinite(Background) = true")
	}

	en := &infiniteEngine{got: make(chan bool, 1)}
	h := startHarness(t, en)
	h.send(t, "position startpos")
	for _, tc := range []struct {
		cmd  string
		want bool
	}{
		{"go", false},
		{"go infinite", true},
		{"go btime 0 wtime 0", false},
		{"go movetime 1000", false},
		{"go byoyomi 1000 infinite", true},
		{"go mate infinite", false},
	} {
		h.send(t, tc.cmd)
		if got := <-en.got; got != tc.want {
			t.Errorf("%s: Infinite = %v, want %v", tc.cmd, got, tc.want)
		}
		h.send(t, "stop")
		if tc.cmd == "go mate infinite" {
			h.expect(t, "checkmate nomate")
		} else {
			h.expect(t, "bestmove 7g7f")
		}
	}
}

// 持ち時間の付いた go だけを対局とみなすこと。
func TestInGame(t *testing.T) {
	if shogi.InGame(context.Background()) {
		t.Error("InGame(Background) = true")
	}

	en := &gameEngine{got: make(chan bool, 1)}
	h := startHarness(t, en)
	h.send(t, "position startpos")
	for _, tc := range []struct {
		cmd  string
		want bool
	}{
		{"go", false},
		{"go infinite", false},
		{"go movetime 1000", false},
		{"go btime 1000 wtime 1000 movetime 1000", false},
		{"go btime 1000 wtime 1000 infinite", false},
		{"go btime 0 wtime 0", true},
		{"go byoyomi 1000", true},
	} {
		h.send(t, tc.cmd)
		if got := <-en.got; got != tc.want {
			t.Errorf("%s: InGame = %v, want %v", tc.cmd, got, tc.want)
		}
		h.send(t, "stop")
		h.expect(t, "bestmove 7g7f")
	}
}

type gameEngine struct {
	noMoveEngine
	got chan bool
}

func (e *gameEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	e.got <- shogi.InGame(ctx)
	return shogi.NewAction("7g7f"), nil
}

func TestParseGoLimits(t *testing.T) {
	for _, tc := range []struct {
		args string
		want shogi.Limits
	}{
		{"", shogi.Limits{}},
		{"depth 5", shogi.Limits{Depth: 5}},
		{"nodes 20000", shogi.Limits{Nodes: 20000}},
		{"btime 1000 wtime 1000 nodes 30 depth 4", shogi.Limits{Depth: 4, Nodes: 30}},
		{"infinite depth 3", shogi.Limits{Depth: 3}},
		{"nodes 9000000000", shogi.Limits{Nodes: 9000000000}},
		{"depth 0 nodes -1", shogi.Limits{}},
		{"depth x nodes", shogi.Limits{}},
		{"nodes 99999999999999999999999", shogi.Limits{}},
	} {
		if got := shogi.ExportParseGoLimits(strings.Fields(tc.args)); got != tc.want {
			t.Errorf("%q: %+v, want %+v", tc.args, got, tc.want)
		}
	}
}

// go depth / go nodes の上限がエンジンに届き、次の go に残らないこと。対局とはみなさないこと。
func TestGoLimits(t *testing.T) {
	if got := shogi.GoLimits(context.Background()); got != (shogi.Limits{}) {
		t.Errorf("GoLimits(Background) = %+v", got)
	}

	en := &limitsEngine{got: make(chan limitsSeen, 1)}
	h := startHarness(t, en)
	h.send(t, "position startpos")
	for _, tc := range []struct {
		cmd  string
		want limitsSeen
	}{
		{"go depth 5", limitsSeen{limits: shogi.Limits{Depth: 5}}},
		{"go nodes 100", limitsSeen{limits: shogi.Limits{Nodes: 100}}},
		{"go", limitsSeen{}},
		{"go byoyomi 1000 nodes 100", limitsSeen{limits: shogi.Limits{Nodes: 100}, game: true, deadline: true}},
		{"go movetime 1000 depth 2", limitsSeen{limits: shogi.Limits{Depth: 2}, deadline: true}},
	} {
		h.send(t, tc.cmd)
		if got := <-en.got; got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.cmd, got, tc.want)
		}
		h.expect(t, "bestmove 7g7f")
	}

	//infinite と一緒なら、上限は届くが、stop までは答えない
	h.send(t, "go infinite depth 1")
	if got, want := <-en.got, (limitsSeen{limits: shogi.Limits{Depth: 1}, infinite: true}); got != want {
		t.Errorf("infinite: %+v, want %+v", got, want)
	}
	h.expectQuiet(t)
	h.send(t, "stop")
	h.expect(t, "bestmove 7g7f")
}

type limitsSeen struct {
	limits                   shogi.Limits
	game, infinite, deadline bool
}

type limitsEngine struct {
	noMoveEngine
	got chan limitsSeen
}

func (e *limitsEngine) GetBestContext(ctx context.Context, b *shogi.Board, info func(shogi.Info)) (*shogi.Action, error) {
	_, deadline := ctx.Deadline()
	e.got <- limitsSeen{shogi.GoLimits(ctx), shogi.InGame(ctx), shogi.Infinite(ctx), deadline}
	return shogi.NewAction("7g7f"), nil
}
