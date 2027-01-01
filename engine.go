package shogi

import "context"

// USI のエンジン。
// GetBest がエラーや (nil, nil) を返すと、USI では bestmove resign になる。
type Engine interface {
	GetName() string
	GetVersion() string
	GetAuthor() string
	GetBest(*Board) (*Action, error)
}

// 探索の途中経過情報(USI の info 行に対応する)
type Info struct {
	Depth    int
	SelDepth int // 到達した最大の手数。0 なら info に出さない
	MultiPV  int // 候補の順位(1 が最善)。0 なら info に出さない。候補が 1 つだけなら 0 でよい
	ScoreCP  int
	Nodes    int64 // 探索を始めてからの合計(USI 層が nps の計算に使う)
	PV       []*Action
	Mate     int // 詰みまでの手数。正=手番側の勝ち、負=負け、0=詰みではない(ScoreCP を使う)
	HashFull int // 置換表の使用率(千分率)。0 なら info に出さない
}

// ctx によるキャンセル・info 通知に対応した拡張エンジンインターフェース。
// 実装していれば usi.go の go ハンドラがこちらを優先して使う。
// ctx がキャンセルされた(stop など)場合も、その時点の手を返すこと。
// エラーや (nil, nil) を返すと、USI では bestmove resign になる。
type ContextEngine interface {
	Engine
	GetBestContext(ctx context.Context, b *Board, info func(Info)) (*Action, error)
}

// setoption を受け取れる拡張インターフェース。
// 探索中にも呼ばれうるので、探索と共有する値は排他すること。
type OptionEngine interface {
	SetOption(name, value string)
}

// 受け付ける option を宣言する拡張インターフェース。usi の応答で並び順に出す。
// 値は OptionEngine の SetOption に届く。
type OptionDeclarer interface {
	Options() []Option
}

// usinewgame(新しい対局の始まり)を受け取れる拡張インターフェース。
// 探索中にも呼ばれうるので、探索中の置換表などをここで直接消さないこと。
type NewGameEngine interface {
	NewGame()
}

// 詰将棋探索(go mate)に対応する拡張インターフェース。
// 詰みが無い場合は (nil, nil) を返す。分からなかっただけならエラーを返す
// (USI では checkmate timeout になる)。
type MateEngine interface {
	GetMate(ctx context.Context, b *Board) ([]*Action, error)
}
