package shogi_test

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShinteLab/engine"
)

// Start 系が作るログファイルのテスト。利用者の本物のフォルダには書かない。

// 利用者のキャッシュ用フォルダを dir の下に向け、os.UserCacheDir の値を返す。
func setCacheDir(t *testing.T, dir string) string {
	t.Helper()
	t.Setenv("LocalAppData", dir)   //Windows
	t.Setenv("XDG_CACHE_HOME", dir) //Linux など
	t.Setenv("HOME", dir)           //macOS
	got, err := os.UserCacheDir()
	if err != nil {
		t.Fatalf("UserCacheDir() error: %v", err)
	}
	if !strings.HasPrefix(got, dir) {
		t.Skipf("cannot redirect the cache directory: %s", got)
	}
	return got
}

// 標準入出力を差し替えて start を動かし、標準出力と、slog の既定の Logger に出たログを返す。
func runStart(t *testing.T, start func() error) (stdout, fallback string) {
	t.Helper()
	dir := t.TempDir()

	in := filepath.Join(dir, "in")
	if err := os.WriteFile(in, []byte("usi\nquit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdin, err := os.Open(in)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()

	prevIn, prevOut, prevLog := os.Stdin, os.Stdout, slog.Default()
	//TestMain が渡した Logger を外し、slog の既定に出るようにする
	prevEngineLog := shogi.ExportSwapLogger(nil)
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	os.Stdin, os.Stdout = stdin, out
	defer func() {
		os.Stdin, os.Stdout = prevIn, prevOut
		slog.SetDefault(prevLog)
		shogi.ExportSwapLogger(prevEngineLog)
	}()

	if err := start(); err != nil {
		t.Errorf("start error: %v", err)
	}

	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), buf.String()
}

func expectUSIOK(t *testing.T, stdout string) {
	t.Helper()
	if !strings.HasSuffix(strings.TrimSpace(stdout), "usiok") {
		t.Errorf("the engine did not answer: %q", stdout)
	}
}

// Start と StartWithLevel は、作業ディレクトリではなくキャッシュ用フォルダにログを作ること。
func TestStartLogsToCacheDir(t *testing.T) {
	cases := []struct {
		name    string
		start   func() error
		traffic bool //USI のやり取り(Debug)が残るか
	}{
		{"Start", func() error { return shogi.Start(&engine{}) }, true},
		{"StartWithLevel", func() error { return shogi.StartWithLevel(&engine{}, slog.LevelInfo) }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			//フォルダ名の % を書式として読まないことも見る
			cache := setCacheDir(t, filepath.Join(t.TempDir(), "100%d"))
			work := t.TempDir()
			t.Chdir(work)

			stdout, fallback := runStart(t, tc.start)
			expectUSIOK(t, stdout)
			if fallback != "" {
				t.Errorf("unexpected log outside the file: %s", fallback)
			}

			path := filepath.Join(cache, "shinte-engine", fmt.Sprintf("shogi_%d.log", os.Getpid()))
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("the log file is not created: %v", err)
			}
			if !strings.Contains(string(b), "usi start") {
				t.Errorf("no log in the file: %s", b)
			}
			if got := strings.Contains(string(b), "USER>"); got != tc.traffic {
				t.Errorf("traffic logged = %v, want %v", got, tc.traffic)
			}
			if files, _ := os.ReadDir(work); len(files) != 0 {
				t.Errorf("files are left in the working directory: %v", files)
			}
		})
	}
}

// ログの置き場所を作れなくても、エンジンは動くこと。
func TestStartWithoutLogFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	setCacheDir(t, file) //フォルダではないので、下に何も作れない

	stdout, fallback := runStart(t, func() error { return shogi.Start(&engine{}) })
	expectUSIOK(t, stdout)
	if !strings.Contains(fallback, "level=ERROR") {
		t.Errorf("the failure is not logged: %q", fallback)
	}
}

// StartWithLogFile に渡した名前はそのまま使い、キャッシュ用フォルダには作らないこと。
func TestStartWithLogFileKeepsName(t *testing.T) {
	cache := setCacheDir(t, filepath.Join(t.TempDir(), "cache"))
	work := t.TempDir()
	t.Chdir(work)

	stdout, _ := runStart(t, func() error {
		return shogi.StartWithLogFile(&engine{}, "my_%d.log", slog.LevelDebug)
	})
	expectUSIOK(t, stdout)

	if _, err := os.Stat(filepath.Join(work, fmt.Sprintf("my_%d.log", os.Getpid()))); err != nil {
		t.Errorf("the log file is not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cache, "shinte-engine")); !os.IsNotExist(err) {
		t.Errorf("the cache directory is used: %v", err)
	}
}
