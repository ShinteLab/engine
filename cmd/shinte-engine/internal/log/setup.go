package log

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	wlog "github.com/wenteasy/log"
)

const (
	// dirName は利用者のキャッシュ用フォルダ(os.UserCacheDir)の下に作るフォルダ。
	dirName = "shinte-engine"
	// filePrefix はログファイルの名前の頭。日ごとに分かれる(shinte-engine_20270102.log)。
	filePrefix = "shinte-engine"
	// keepDays 日分を残し、それより古いログは消す。
	keepDays = 14
)

// Init はログの出口を組み、slog の既定の Logger を向ける。main が最初に 1 回だけ呼ぶ。
// engine のライブラリが出すログ(USI のやり取り。Debug)も同じ所に入る。
//
// エンジンは同時にいくつも起動されるので、同じ日のファイルに全部のプロセスが書く。
// 見分けられるように、どの行にも pid を付ける。
//
// ファイルに書けなければ標準エラーに出すようにして、理由を返す(エンジンは動かすこと)。
// 返す io.Closer は nil にならない。
func Init() (io.Closer, error) {

	w, err := openFile()
	if err != nil {
		//標準エラーを読まない GUI もある。USI のやり取りまで流すとパイプが詰まって
		//エンジンが止まりうるので、ここでは Info までにする
		setDefault(os.Stderr, wlog.LevelInfo)
		return io.NopCloser(nil), err
	}
	setDefault(w, wlog.LevelDebug)
	return w, nil
}

// dir はログを書くフォルダ。
func dir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("os.UserCacheDir() error: %w", err)
	}
	return filepath.Join(base, dirName), nil
}

// WriteFile はログと同じフォルダに、1 回限りのファイルを作ってパスを返す
// (shinte-engine_<kind>_<日時>_<pid>.txt)。ログの片付けでは消えない。
func WriteFile(kind string, b []byte) (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(d, fmt.Sprintf("%s_%s_%s_%d.txt", filePrefix, kind, time.Now().Format("20060102-150405"), os.Getpid()))
	return path, os.WriteFile(path, b, 0o644)
}

func openFile() (*wlog.RollingFileWriter, error) {

	d, err := dir()
	if err != nil {
		return nil, err
	}
	w, err := wlog.NewRollingFileWriter(d, wlog.Day)
	if err != nil {
		return nil, fmt.Errorf("NewRollingFileWriter() error: %w", err)
	}
	w.SetPrefix(filePrefix)
	w.SetKeep(keepDays)
	//ほかのプロセスの行の間に区切りが入ると紛らわしいので書かない
	w.DisableMarkers()

	//ファイルは最初に書くときに開くので、空で書いて、開けることをここで確かめる
	if _, err := w.Write(nil); err != nil {
		return nil, err
	}
	return w, nil
}

func setDefault(w io.Writer, level slog.Level) {
	h := wlog.NewSimpleHandler(w, level)
	slog.SetDefault(slog.New(h.WithAttrs([]slog.Attr{slog.Int("pid", os.Getpid())})))
}
