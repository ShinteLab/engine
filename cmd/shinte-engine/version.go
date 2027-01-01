package main

import (
	"runtime/debug"
	"strings"
)

// buildVersion はビルドに入った版を返す。版はどこにも書かず、git のタグから
// Go が入れるものを使う(go install …@v0.4.0 でも、手元の go build でも入る)。
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return formatVersion("")
	}
	return formatVersion(info.Main.Version)
}

// formatVersion はモジュールの版("v0.4.0")を表示用("0.4.0")にする。分からなければ "devel"。
func formatVersion(v string) string {
	if v == "" || v == "(devel)" {
		return "devel"
	}
	return strings.TrimPrefix(v, "v")
}
