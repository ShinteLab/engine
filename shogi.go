package shogi

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// Start / StartWithLevel / StartWithLogFile は、エンジンの**実行ファイルの main から呼ぶ入口**。
// プロセスを USI エンジンにする（標準入力で USI のコマンドを受け、標準出力へ応答する）。
//
// プロセスをまるごと預かる入口なので、ログもここで決める: ファイルを作り、
// slog の既定の Logger をそこへ向ける（engine 自身のログも、Engine の実装が slog に
// 直接出すログも、同じファイルに入る）。終わったら元に戻す。
//
// ⚠️ ライブラリとして組み込むとき（同じプロセスの中で USI を繋ぐなど）はこれを使わず、
// NewUSI と SetLogger を使うこと。既定の Logger を書き換えてしまう。

// Start は Debug まで残す。エンジンの実行ファイルのログは、USI のやり取り
// （USER> / USER<。Debug で出している）を後から読むためのものなので。
func Start(engine Engine) error {
	return StartWithLevel(engine, slog.LevelDebug)
}

// StartWithLevel は lv 以上のログを、利用者のキャッシュ用フォルダ（os.UserCacheDir）の
// shinte-engine/shogi_<プロセス ID>.log へ書く。そのフォルダのログは新しい 10 個だけ残す。
func StartWithLevel(engine Engine, lv slog.Level) error {
	path, err := defaultLogPath()
	if err != nil {
		logger().Error("ログファイルの場所を決められません", "err", err)
		return startStdio(engine)
	}
	return startWithLog(engine, path, lv)
}

// StartWithLogFile は name のファイルへ lv 以上のログを書く（"%d" はプロセス ID）。
// ファイルを作れなくてもエンジンは動かす（ログは標準エラーへ出る）。
func StartWithLogFile(engine Engine, name string, lv slog.Level) error {
	if strings.Contains(name, "%d") {
		name = fmt.Sprintf(name, os.Getpid())
	}
	return startWithLog(engine, name, lv)
}

// startWithLog は動いている間だけ slog の既定の Logger を path のファイルへ向ける。
func startWithLog(engine Engine, path string, lv slog.Level) error {
	if l, c, err := openLogFile(path, lv); err != nil {
		logger().Error("ログファイルを作れません", "name", path, "err", err)
	} else {
		prev := slog.Default()
		slog.SetDefault(l)
		defer func() {
			slog.SetDefault(prev)
			c.Close()
		}()
	}
	return startStdio(engine)
}

func startStdio(engine Engine) error {
	return NewUSI(os.Stdout, os.Stdin, engine).Start()
}
