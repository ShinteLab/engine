// Command shinte-engine は配布用の USI エンジン。将棋ソフトに登録して使う。
//
// 標準入出力で USI を話す。標準出力には USI の応答以外を出さないこと(ログは internal/log)。
package main

import (
	"errors"
	"io"
	"os"
	"time"

	"github.com/ShinteLab/engine"
	"github.com/ShinteLab/engine/cmd/shinte-engine/internal/log"
)

func main() {
	os.Exit(run())
}

func run() int {

	version := buildVersion()

	closer, err := log.Init()
	defer closer.Close()
	if err != nil {
		log.Warn("ログファイルを作れません", "err", err)
	}
	log.Info("shinte-engine を起動します", "version", version)

	//ログの出口は log.Init で決めてあるので、shogi.Start は使わない
	e := newEngine(version)
	e.watch = newWatch(dumpStall)
	go e.watch.run(time.Tick(watchTick))
	err = shogi.NewUSI(watchedWriter{os.Stdout, e.watch}, watchedReader{os.Stdin, e.watch}, e).Start()
	//quit を送らずに入力を閉じる GUI もある。普通の終わり方とみなす
	if err != nil && !errors.Is(err, io.EOF) {
		log.Error("エンジンが止まりました", "err", err)
		return 1
	}
	return 0
}
