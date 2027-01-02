//go:build ignore

// build.go は、配布用のエンジン(cmd/shinte-engine)をビルドして、決めた場所に置くか、zip にする。
// ほかの ShinteLab のリポジトリの _cmd/build.go と使い方をそろえてある。
//
//	go run ./_cmd/build.go install                 ビルドして、置き場所の exe を置き換える(-dest で場所を指定)
//	go run ./_cmd/build.go dist                    OS ごとの zip を dist/ に作る(-only windows/amd64 のように絞れる)
//
// 置き場所は人ごとに違うので、Git に入れない _cmd/local.env に書く(worktree では本体のものを読む)。
//
//	DEPLOY_DEST=D:/Program Files/shinte-engine
//
// 版は git のタグから入る(cmd/shinte-engine の buildVersion)ので、版を上げるコマンドは無い。タグを打った
// コミットでビルドすれば「0.9.0」、そうでなければ「0.9.1-0.日時-コミット」、コミットしていない変更が
// あれば最後に「+dirty」が付く。
//
// 標準ライブラリだけを使う(go run で動かすので、go.mod に依存を足さない)。

package main

import (
	"archive/zip"
	"bufio"
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	name = "shinte-engine"
	pkg  = "./cmd/shinte-engine"
)

// targets は dist で作る OS と CPU。
var targets = []string{"windows/amd64", "darwin/arm64", "darwin/amd64", "linux/amd64"}

// docs は zip に一緒に入れるファイル。
var docs = []string{"README.md", "LICENSE"}

const usage = `使い方: go run ./_cmd/build.go <コマンド>

  install [-dest フォルダ]   ビルドして、置き場所の exe を置き換える
  dist [-only OS/CPU]        OS ごとの zip を dist/ に作る
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	err := toRoot()
	if err == nil {
		switch args := os.Args[2:]; os.Args[1] {
		case "install":
			err = install(args)
		case "dist":
			err = dist(args)
		default:
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

// toRoot はリポジトリの一番上に移る。
func toRoot() error {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return fmt.Errorf("リポジトリの場所が分かりません: %w", err)
	}
	return os.Chdir(strings.TrimSpace(string(out)))
}

func install(args []string) error {

	fl := flag.NewFlagSet("install", flag.ExitOnError)
	dest := fl.String("dest", "", "置き場所(local.env の DEPLOY_DEST より優先)")
	fl.Parse(args)
	if *dest == "" {
		*dest = localEnv()["DEPLOY_DEST"]
	}
	if *dest == "" {
		return errors.New("置き場所が決まっていません。_cmd/local.env に DEPLOY_DEST=<フォルダ> と書くか、-dest で指定してください")
	}
	if err := os.MkdirAll(*dest, 0o755); err != nil {
		return err
	}

	//同じフォルダに作ってから名前を変えるので、失敗しても前の exe はそのまま残る
	exe := filepath.Join(*dest, exeName(runtime.GOOS))
	tmp := exe + ".new"
	defer os.Remove(tmp)
	version, err := build(tmp, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		//Windows では、動いている exe は置き換えられない。対局中かもしれないので、こちらからは止めない
		return fmt.Errorf("%s を置き換えられません。将棋ソフトがエンジンを使っていたら、閉じてからやり直してください: %w", exe, err)
	}
	fmt.Printf("install: %s %s → %s\n", name, version, exe)
	return nil
}

func dist(args []string) error {

	fl := flag.NewFlagSet("dist", flag.ExitOnError)
	only := fl.String("only", "", "この OS と CPU だけ作る(例 linux/arm64)")
	fl.Parse(args)
	list := targets
	if *only != "" {
		list = []string{*only}
	}

	if err := os.MkdirAll("dist", 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "shinte-engine-dist-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	for _, t := range list {
		goos, goarch, ok := strings.Cut(t, "/")
		if !ok {
			return fmt.Errorf("%q は windows/amd64 のような形ではありません", t)
		}
		exe := filepath.Join(work, exeName(goos))
		version, err := build(exe, goos, goarch)
		if err != nil {
			return err
		}
		path := filepath.Join("dist", fmt.Sprintf("%s-%s_%s_%s.zip", name, version, goos, goarch))
		if err := writeZip(path, exe); err != nil {
			return err
		}
		if err := os.Remove(exe); err != nil {
			return err
		}
		fmt.Println("dist:", path)
	}
	return nil
}

func exeName(goos string) string {
	if goos == "windows" {
		return name + ".exe"
	}
	return name
}

// build は out にビルドし、埋め込まれた版を返す。
func build(out, goos, goarch string) (version string, err error) {

	cmd := exec.Command("go", "build", "-trimpath", "-o", out, pkg)
	//go.work があっても、go.mod に書いた版の core を使う
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOWORK=off")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s/%s のビルド: %w", goos, goarch, err)
	}
	info, err := buildinfo.ReadFile(out)
	if err != nil {
		return "", err
	}
	version = strings.TrimPrefix(info.Main.Version, "v")
	if version == "" || version == "(devel)" {
		return "", errors.New("版が分かりません。git のリポジトリの中で、タグを取得してから実行してください")
	}
	return version, nil
}

// writeZip は exe と docs を 1 つのフォルダに入れた zip を作る。
func writeZip(path, exe string) (err error) {

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			os.Remove(path)
		}
	}()
	w := zip.NewWriter(f)
	//Windows で作っても、macOS と Linux で実行できる印を付ける
	if err := addFile(w, exe, 0o755); err != nil {
		return err
	}
	for _, d := range docs {
		if err := addFile(w, d, 0o644); err != nil {
			return err
		}
	}
	return w.Close()
}

func addFile(w *zip.Writer, path string, mode os.FileMode) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	h := &zip.FileHeader{Name: name + "/" + filepath.Base(path), Method: zip.Deflate, Modified: st.ModTime()}
	h.SetMode(mode)
	out, err := w.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return err
}

// localEnv は _cmd/local.env を読む。無ければ、worktree の元のフォルダのものを読む。
func localEnv() map[string]string {

	paths := []string{filepath.Join("_cmd", "local.env")}
	if out, err := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir").Output(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(strings.TrimSpace(string(out))), "_cmd", "local.env"))
	}
	env := map[string]string{}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		defer f.Close()
		for sc := bufio.NewScanner(f); sc.Scan(); {
			line := strings.TrimSpace(sc.Text())
			if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
				env[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
		return env
	}
	return env
}
