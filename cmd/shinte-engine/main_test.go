package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runMainEnv が立っていれば、テストの代わりに本物の main を動かす。
const runMainEnv = "SHINTE_ENGINE_TEST_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestFormatVersion(t *testing.T) {
	for in, want := range map[string]string{
		"v0.4.0":        "0.4.0",
		"v1.2.3-rc.1":   "1.2.3-rc.1",
		"v0.4.0+dirty":  "0.4.0+dirty",
		"v0.3.1-0.2027": "0.3.1-0.2027",
		"(devel)":       "devel",
		"":              "devel",
	} {
		if got := formatVersion(in); got != want {
			t.Errorf("formatVersion(%q) = %q, want %q", in, got, want)
		}
	}
	if v := buildVersion(); v == "" || strings.ContainsAny(v, " \n") {
		t.Errorf("buildVersion() = %q", v)
	}
}

// 利用者のキャッシュ用フォルダを dir に向け、os.UserCacheDir の値を返す。
func setCacheDir(t *testing.T, dir string) string {
	t.Helper()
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
	return got
}

// 本物の main を別プロセスで動かし、標準出力と標準エラーを返す。
func runMain(t *testing.T, work, input string) (stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	cmd.Dir = work
	cmd.Stdin = strings.NewReader(input)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(waitLimit, func() { cmd.Process.Kill() })
	defer timer.Stop()
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit: %v\nstderr: %s", err, errOut.String())
	}
	return out.String(), errOut.String()
}

func expectOnlyUSI(t *testing.T, stdout string) {
	t.Helper()
	for l := range strings.Lines(stdout) {
		if f := strings.Fields(l); len(f) == 0 || (f[0] != "id" && f[0] != "option" && f[0] != "usiok") {
			t.Errorf("unexpected line on stdout: %q", l)
		}
	}
	if !strings.HasSuffix(stdout, "usiok\n") {
		t.Errorf("stdout does not end with usiok: %q", stdout)
	}
}

// 標準出力には USI の応答だけが出て、ログはキャッシュ用フォルダに残ること。
// quit でも、quit を送らずに入力を閉じても、普通に終わること。
func TestMainProcess(t *testing.T) {
	for _, input := range []string{"usi\nquit\n", "usi\n"} {
		t.Run(fmt.Sprintf("%q", input), func(t *testing.T) {
			cache := setCacheDir(t, filepath.Join(t.TempDir(), "cache"))
			work := t.TempDir()

			stdout, stderr := runMain(t, work, input)
			if strings.HasSuffix(input, "quit\n") {
				expectOnlyUSI(t, stdout)
			}
			if stderr != "" {
				t.Errorf("stderr: %s", stderr)
			}
			files, err := filepath.Glob(filepath.Join(cache, "shinte-engine", "shinte-engine_*.log"))
			if err != nil || len(files) != 1 {
				t.Fatalf("log files: %v %v", files, err)
			}
			b, err := os.ReadFile(files[0])
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"version=" + buildVersion(), "USER> [usi]", "pid="} {
				if !strings.Contains(string(b), want) {
					t.Errorf("the log has no %q:\n%s", want, b)
				}
			}
			if left, _ := os.ReadDir(work); len(left) != 0 {
				t.Errorf("files are left in the working directory: %v", left)
			}
		})
	}
}

// ログを作れなくてもエンジンは動き、理由が標準エラーに出ること。
func TestMainWithoutLogFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	setCacheDir(t, file) //フォルダではないので、下に何も作れない

	stdout, stderr := runMain(t, t.TempDir(), "usi\nquit\n")
	expectOnlyUSI(t, stdout)
	if !strings.Contains(stderr, "ログファイルを作れません") {
		t.Errorf("stderr: %q", stderr)
	}
	if strings.Contains(stderr, "USER>") {
		t.Errorf("the USI traffic is written to stderr: %q", stderr)
	}
}
