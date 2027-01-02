package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShinteLab/core/usi"
)

// 小さな USI クライアント。
//
// core/usi/client は検討用で、go infinite を送って stop で止めることしかできない。
// 対局では go nodes や btime を送り、エンジンが自分で答えるのを待つ必要があるので使えない。
// 行の読み方(option・bestmove)は core/usi に任せる。

var (
	errNoResponse = errors.New("応答がありません")
	errExited     = errors.New("プロセスが終わりました")
)

// 待つ時間。変数なのはテストで縮めるため。
var (
	//quit を送ってから、落とすまでの時間
	quitWait = 2 * time.Second
	//プロセスが突然終わったとき、Ctrl+C のせいかを見極める時間。コンソールの Ctrl+C は
	//エンジンにも届くので、先にエンジンが落ちることがある
	interruptGrace = 300 * time.Millisecond
)

// reply はエンジンからの 1 行と、届いた時刻。
type reply struct {
	text string
	at   time.Time
}

// process は動いているエンジン。
type process struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	lines   chan reply    //読み終わったら閉じる
	closing chan struct{} //片付けを始めたら閉じる。誰も lines を受けなくなる
	exited  chan struct{} //プロセスが終わったら閉じる

	name    string //id name
	options []usi.Option

	//動かなくなったときの記録用。対局を進める goroutine だけが触る
	lastSent, lastRead string
	stderr             *os.File
}

// startProcess は pl を起動する。cacheDir はエンジンがログなどを書く場所。標準エラーもそこに書く。
func startProcess(pl *player, cacheDir string, moveTimeout time.Duration) (*process, error) {

	abs, err := filepath.Abs(pl.path)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(abs)
	//評価関数などを自分の隣から読むエンジンがある
	cmd.Dir = filepath.Dir(abs)
	//何百回も起動するので、利用者のフォルダにログを溜めさせない
	cmd.Env = append(os.Environ(), "LOCALAPPDATA="+cacheDir, "XDG_CACHE_HOME="+cacheDir,
		stallEnv+"="+stallAfter(moveTimeout).String())

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := os.Create(filepath.Join(cacheDir, stderrName(pl.label)))
	if err != nil {
		return nil, err
	}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		stderr.Close()
		return nil, err
	}

	p := &process{
		cmd: cmd, stdin: stdin, stderr: stderr,
		lines: make(chan reply, 64), closing: make(chan struct{}), exited: make(chan struct{}),
	}
	go func() {
		r := bufio.NewReader(stdout)
		for {
			l, err := r.ReadString('\n')
			if l = strings.TrimSpace(l); l != "" {
				select {
				case p.lines <- reply{l, time.Now()}:
				case <-p.closing:
				}
			}
			if err != nil {
				break
			}
		}
		close(p.lines)
		//Wait は出力を読み終えてから呼ぶ決まり
		cmd.Wait()
		stderr.Close()
		close(p.exited)
	}()
	return p, nil
}

func (p *process) send(format string, args ...any) error {
	p.lastSent = fmt.Sprintf(format, args...)
	if _, err := io.WriteString(p.stdin, p.lastSent+"\n"); err != nil {
		return errExited
	}
	return nil
}

// await は done が true を返す行まで読み、その行を返す。途中の行も done に渡す。
func (p *process) await(ctx context.Context, timeout time.Duration, done func(line string) bool) (reply, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case l, ok := <-p.lines:
			if !ok {
				select {
				case <-ctx.Done():
					return reply{}, ctx.Err()
				case <-time.After(interruptGrace):
					return reply{}, errExited
				}
			}
			p.lastRead = l.text
			if done(l.text) {
				return l, nil
			}
		case <-timer.C:
			return reply{}, errNoResponse
		case <-ctx.Done():
			return reply{}, ctx.Err()
		}
	}
}

// handshake は usi から readyok までを済ませる。宣言の無い option があればエラーにする。
func (p *process) handshake(ctx context.Context, options []option, timeout time.Duration) error {

	if err := p.send("usi"); err != nil {
		return err
	}
	_, err := p.await(ctx, timeout, func(l string) bool {
		if name, ok := strings.CutPrefix(l, "id name "); ok {
			p.name = strings.TrimSpace(name)
		} else if o, ok := usi.ParseOption(l); ok {
			p.options = append(p.options, o)
		}
		return l == "usiok"
	})
	if err != nil {
		return err
	}

	for _, o := range options {
		if !p.declares(o.name) {
			return fmt.Errorf("option %q は宣言されていません(宣言されているのは: %s)", o.name, p.optionNames())
		}
		if err := p.send("setoption name %s value %s", o.name, o.value); err != nil {
			return err
		}
	}
	if err := p.send("isready"); err != nil {
		return err
	}
	_, err = p.await(ctx, timeout, func(l string) bool { return l == "readyok" })
	return err
}

func (p *process) declares(name string) bool {
	for _, o := range p.options {
		if o.Name == name {
			return true
		}
	}
	return false
}

func (p *process) optionNames() string {
	names := make([]string, len(p.options))
	for i, o := range p.options {
		names[i] = o.Name
	}
	return strings.Join(names, ", ")
}

// bestmove は局面と go を送り、指し手と、答えるまでの時間を返す。
func (p *process) bestmove(ctx context.Context, position, goArgs string, timeout time.Duration) (string, time.Duration, error) {

	if err := p.send("position %s", position); err != nil {
		return "", 0, p.exitError(ctx)
	}
	begin := time.Now()
	if err := p.send("go %s", goArgs); err != nil {
		return "", 0, p.exitError(ctx)
	}
	move := ""
	r, err := p.await(ctx, timeout, func(l string) bool {
		m, _, ok := usi.ParseBestmove(l)
		move = m
		return ok
	})
	if err != nil {
		return "", 0, err
	}
	return move, r.at.Sub(begin), nil
}

// exitError は書き込みに失敗したときのエラーを返す。中断のせいなら ctx のエラーにする。
func (p *process) exitError(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(interruptGrace):
		return errExited
	}
}

// close はエンジンを終わらせ、プロセスが無くなるまで待つ。
func (p *process) close() {
	close(p.closing)
	go func() {
		//固まったエンジンでは書き込みも止まりうるので、待たない
		io.WriteString(p.stdin, "quit\n")
		p.stdin.Close()
	}()
	select {
	case <-p.exited:
		return
	case <-time.After(quitWait):
	}
	p.cmd.Process.Kill()
	<-p.exited
}

// player は対局者 1 人の設定。
type player struct {
	label   string //"A" か "B"
	path    string
	options []option
	name    string //名乗った名前(check で入る)
}

// open はエンジンを起動し、指せる状態にする。
func (pl *player) open(ctx context.Context, cacheDir string, timeout time.Duration) (*process, error) {
	p, err := startProcess(pl, cacheDir, timeout)
	if err != nil {
		return nil, err
	}
	if err := p.handshake(ctx, pl.options, timeout); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

// check は 1 度だけ起動して、設定に誤りが無いかを確かめる。
func (pl *player) check(ctx context.Context, timeout time.Duration) error {
	dir, remove, err := tempDir()
	if err != nil {
		return err
	}
	defer remove()
	p, err := pl.open(ctx, dir, timeout)
	if err != nil {
		return err
	}
	pl.name = p.name
	p.close()
	return nil
}

// tempDir は 1 組ぶんの一時フォルダを作る。消すのは、ここで作ったものだけ。
// エンジンがログを開いたままだと Windows では消せないので、終わらせてから remove を呼ぶこと。
func tempDir() (dir string, remove func(), err error) {
	dir, err = os.MkdirTemp("", "usi-match-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() {
		//終わった直後は、ファイルがまだ開いている扱いのことがある
		for range 20 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		fmt.Fprintln(os.Stderr, "usi-match: 一時フォルダを消せませんでした:", dir)
	}, nil
}
