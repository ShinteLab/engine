// Package log は shinte-engine のログ。
// このコマンドのコードはここの関数でログを出す(標準の log・slog・wenteasy/log を直接使わない)。
//
// ⚠️ 標準出力へは何も出さないこと。USI のやり取りに使っているので、GUI が応答として読んでしまう。
package log

import (
	"context"
	"log/slog"
	"runtime"
	"time"

	wlog "github.com/wenteasy/log"
)

func Info(msg string, args ...any)  { output(wlog.LevelInfo, msg, args) }
func Warn(msg string, args ...any)  { output(wlog.LevelWarn, msg, args) }
func Error(msg string, args ...any) { output(wlog.LevelError, msg, args) }

// runtime.Callers → output → 公開関数 → 呼び出し元。output は公開関数から直接呼ぶ(間に関数を挟まない)。
const callerSkip = 3

func output(level slog.Level, msg string, attrs []any) {
	l := slog.Default()
	ctx := context.Background()
	if !l.Enabled(ctx, level) {
		return
	}
	var pcs [1]uintptr
	runtime.Callers(callerSkip, pcs[:])
	r := slog.NewRecord(time.Now(), level, msg, pcs[0])
	r.Add(attrs...)
	_ = l.Handler().Handle(ctx, r)
}
