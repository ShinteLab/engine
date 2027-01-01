package shogi

import (
	"fmt"
	"strings"
)

// OptionType は option の種類(USI の type)。
type OptionType string

const (
	OptionCheck    OptionType = "check"    //true / false
	OptionSpin     OptionType = "spin"     //整数(Min 〜 Max)
	OptionCombo    OptionType = "combo"    //Vars から 1 つ
	OptionButton   OptionType = "button"   //押すだけ。値は無い
	OptionString   OptionType = "string"   //文字列
	OptionFilename OptionType = "filename" //ファイル名
)

// Option はエンジンが受け付ける設定 1 つの宣言(USI の option 行)。
type Option struct {
	Name    string
	Type    OptionType
	Default string //既定値。button では使わない

	Min, Max int      //spin の範囲。ほかの種類では使わない
	Vars     []string //combo の選択肢。ほかの種類では使わない
}

// String は USI の option 行を返す。
func (o Option) String() string {

	var b strings.Builder
	fmt.Fprintf(&b, "option name %s type %s", o.Name, o.Type)

	if o.Type != OptionButton {
		def := o.Default
		if def == "" {
			//空文字の書き方(USI / UCI の慣習)
			def = "<empty>"
		}
		b.WriteString(" default " + def)
	}

	switch o.Type {
	case OptionSpin:
		fmt.Fprintf(&b, " min %d max %d", o.Min, o.Max)
	case OptionCombo:
		for _, v := range o.Vars {
			b.WriteString(" var " + v)
		}
	}
	return b.String()
}
