package shogi

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync/atomic"
)

// ログ。engine はライブラリなので、ログの設定（レベル・出力先）は持たない。
// 使う側が *slog.Logger を SetLogger で渡す。渡さなければ slog.Default() に出す。
//
// ⚠️ 標準出力へ書く Logger を渡さないこと。Start は USI のやり取りに標準入出力を使うので、
// ログが混ざると GUI が USI の応答として読んでしまう（slog.Default() の既定の出口は標準エラー）。

var pkgLogger atomic.Pointer[slog.Logger]

// SetLogger は engine が使う Logger を差し替える。nil を渡すと slog.Default() に戻る。
// レベルを変えたいときは、絞ったハンドラで作った Logger を渡す。
func SetLogger(l *slog.Logger) {
	pkgLogger.Store(l)
}

// logger は今の Logger を返す。slog.Default() は呼ぶたびに引く（使う側があとから
// slog.SetDefault したときに追従するため）。
func logger() *slog.Logger {
	if l := pkgLogger.Load(); l != nil {
		return l
	}
	return slog.Default()
}

// defaultLogPath は Start の既定のログファイルのパスを返す。置くフォルダが無ければ作る。
//
// 作業ディレクトリには置かない。GUI から起動されると GUI のフォルダに散らかるため。
// 目につきにくい場所で溜まり続けないよう、古いログはここで消す。
func defaultLogPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "shinte-engine")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("shogi_%d.log", os.Getpid())
	pruneLogs(dir, name)
	return filepath.Join(dir, name), nil
}

// maxLogFiles は既定のフォルダに残すログの数（これから作る 1 つを含む）。
const maxLogFiles = 10

// defaultLogName は既定のログの名前。これに合うものだけを消す。
var defaultLogName = regexp.MustCompile(`^shogi_[0-9]+\.log$`)

// pruneLogs は、これから current を作る dir から、古いログを消す。
//
// 消せなくてもエンジンの動きには関わらないので、エラーは無視する。
// 動いている別のエンジンのログは、Windows では開いている間は消せず、そのまま残る。
func pruneLogs(dir, current string) {

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	var logs []os.FileInfo
	for _, e := range entries {
		if !e.Type().IsRegular() || e.Name() == current || !defaultLogName.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			logs = append(logs, info)
		}
	}

	//新しい順
	slices.SortFunc(logs, func(a, b os.FileInfo) int {
		return b.ModTime().Compare(a.ModTime())
	})
	for _, l := range logs[min(len(logs), maxLogFiles-1):] {
		os.Remove(filepath.Join(dir, l.Name()))
	}
}

// openLogFile は Start が使うログファイルを path に作る。
func openLogFile(path string, lv slog.Level) (*slog.Logger, io.Closer, error) {
	fp, err := os.Create(path)
	if err != nil {
		return nil, nil, err
	}
	h := slog.NewTextHandler(fp, &slog.HandlerOptions{Level: lv})
	return slog.New(h), fp, nil
}
