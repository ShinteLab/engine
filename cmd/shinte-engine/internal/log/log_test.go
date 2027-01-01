package log

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// writerEnv が立っていれば、テストの代わりにログを書くだけのプロセスになる。
const (
	writerEnv   = "SHINTE_ENGINE_TEST_LOG_WRITER"
	writerLines = 500
)

func TestMain(m *testing.M) {
	if name := os.Getenv(writerEnv); name != "" {
		c, err := Init()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for i := range writerLines {
			Info("line "+strings.Repeat(name, 100), "n", i)
		}
		c.Close()
		return
	}
	os.Exit(m.Run())
}

// 利用者のキャッシュ用フォルダを一時フォルダに向け、ログのフォルダを返す。
func setLogDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cache")
	t.Setenv("LocalAppData", dir)   //Windows
	t.Setenv("XDG_CACHE_HOME", dir) //Linux など
	t.Setenv("HOME", dir)           //macOS
	got, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, dir) {
		t.Skipf("cannot redirect the cache directory: %s", got)
	}
	return filepath.Join(got, dirName)
}

func readLog(t *testing.T, dir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, filePrefix+"_*.log"))
	if len(files) == 0 {
		t.Fatal("no log file")
	}
	var all strings.Builder
	for _, f := range files { //日付をまたぐと 2 つになる
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	return all.String()
}

func TestInit(t *testing.T) {
	dir := setLogDir(t)
	prev := slog.Default()
	defer slog.SetDefault(prev)

	c, err := Init()
	if err != nil {
		t.Fatal(err)
	}
	Info("info message", "key", "value")
	Warn("warn message")
	Error("error message")
	slog.Debug("library message") //engine のライブラリが出すログ
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(readLog(t, dir)), "\n")
	want := []string{"[INFO  ] info message", "[WARN  ] warn message", "[ERROR ] error message", "[DEBUG ] library message"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(want), strings.Join(lines, "\n"))
	}
	pid := fmt.Sprintf("pid=%d", os.Getpid())
	for i, w := range want {
		if !strings.Contains(lines[i], w) || !strings.Contains(lines[i], pid) {
			t.Errorf("line %d: %q, want %q with %s", i, lines[i], w, pid)
		}
	}
	if !strings.Contains(lines[0], "key=value") {
		t.Errorf("no attribute: %q", lines[0])
	}
}

// 別々のプロセスが同じファイルに同時に書いても、行が混ざったり消えたりしないこと。
func TestProcessesShareFile(t *testing.T) {
	dir := setLogDir(t)

	names := []string{"a", "b", "c"}
	var cmds []*exec.Cmd
	for _, name := range names {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), writerEnv+"="+name)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	for _, cmd := range cmds {
		timer := time.AfterFunc(30*time.Second, func() { cmd.Process.Kill() })
		if err := cmd.Wait(); err != nil {
			t.Errorf("writer: %v", err)
		}
		timer.Stop()
	}

	line := regexp.MustCompile(`^\S+ \[INFO  \] line (a{100}|b{100}|c{100}) pid=(\d+) n=(\d+)$`)
	seen := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(readLog(t, dir)), "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			t.Fatalf("broken line: %q", l)
		}
		seen[m[1][:1]+" "+m[2]+" "+m[3]] = true
	}
	if want := len(names) * writerLines; len(seen) != want {
		t.Errorf("got %d distinct lines, want %d", len(seen), want)
	}
}

// 古いログは消し、新しいログとほかのファイルには触らないこと。
func TestOldLogsAreRemoved(t *testing.T) {
	dir := setLogDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	day := func(ago int) string {
		return filePrefix + "_" + time.Now().AddDate(0, 0, -ago).Format("20060102") + ".log"
	}
	keep := []string{day(5), "shogi_1234.log", "memo.txt"}
	old := []string{day(20), day(400)}
	for _, name := range append(append([]string{}, keep...), old...) {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	prev := slog.Default()
	defer slog.SetDefault(prev)
	c, err := Init()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	//片付けは別の goroutine で動く
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if !exists(old[0]) && !exists(old[1]) {
			break
		}
	}
	for _, name := range old {
		if exists(name) {
			t.Errorf("%s remains", name)
		}
	}
	for _, name := range keep {
		if !exists(name) {
			t.Errorf("%s was removed", name)
		}
	}
}
