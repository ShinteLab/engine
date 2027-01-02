package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// エンジンが動かなくなったときの記録。
//
// まれに go へ答えなくなることがあり、原因が分かっていない(TODO.md の 5)。起きた組の一時フォルダは
// 消さずに残す。中には、エンジンのログ、エンジンが書き出した状態(shinte-engine だけ)、
// 標準エラー、このツールの状態が入る。エンジンの側とこのツールの側の、どちらで止まったのかを見分けるため。

// stallEnv は、答えの無い go をエンジンに書き出させるまでの時間を渡す環境変数。
// shinte-engine だけが見る(cmd/shinte-engine/watch.go)。ほかのエンジンには影響しない。
const stallEnv = "SHINTE_ENGINE_STALL"

// stallAfter は、エンジンに書き出させるまでの時間。こちらが待つのをやめる前に書き出させる。
func stallAfter(moveTimeout time.Duration) time.Duration {
	return max(moveTimeout/2, time.Second)
}

// stderrName は、エンジンの標準エラーを書くファイルの名前。
func stderrName(label string) string { return "stderr_" + label + ".txt" }

// saveState は、動かなくなった対局の様子と、このツールの全 goroutine の状態を dir に書く。
func saveState(dir string, cfg config, engines [2]*process, o outcome) error {

	var b strings.Builder
	fmt.Fprintf(&b, "%s(%d 手目)。A: %s、B: %s\n", o.reason, len(o.moves)+1, cfg.a.path, cfg.b.path)
	for i, p := range engines {
		if p != nil {
			fmt.Fprintf(&b, "%c: pid %d、最後に送った行 %q、最後に受けた行 %q\n", 'A'+i, p.cmd.Process.Pid, p.lastSent, p.lastRead)
		}
	}
	fmt.Fprintf(&b, "position %s\n\n", positionArgs(o.moves))

	stacks := make([]byte, 1<<20)
	b.Write(stacks[:runtime.Stack(stacks, true)])
	return os.WriteFile(filepath.Join(dir, "usi-match.txt"), []byte(b.String()), 0o644)
}
