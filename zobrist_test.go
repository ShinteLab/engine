package shogi_test

import (
	"fmt"
	"math/rand"
	"github.com/ShinteLab/engine"
	"testing"
)

// 同一 SFEN から作った2つの Board の Hash が一致することを確認する。
func TestHashSameSFENMatches(t *testing.T) {
	b1, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}
	b2, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}

	if b1.Hash() != b2.Hash() {
		t.Errorf("hash mismatch for identical SFEN: %d != %d", b1.Hash(), b2.Hash())
	}
}

// 手順違いで同一局面に合流したとき Hash が一致することを確認する
// (7g7f 3c3d 2g2f と 2g2f 3c3d 7g7f)。
func TestHashTranspositionMatches(t *testing.T) {
	b1, err := shogi.NewBoard("startpos moves 7g7f 3c3d 2g2f")
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}
	b2, err := shogi.NewBoard("startpos moves 2g2f 3c3d 7g7f")
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}

	if b1.Hash() != b2.Hash() {
		t.Errorf("hash mismatch for transposed move order: %d != %d", b1.Hash(), b2.Hash())
	}
}

// 異なる局面で Hash が不一致になることを確認する。
func TestHashDifferentPositionsMismatch(t *testing.T) {
	b1, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}
	b2, err := shogi.NewBoard("startpos moves 7g7f")
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}

	if b1.Hash() == b2.Hash() {
		t.Errorf("expected different hashes for different positions, both were %d", b1.Hash())
	}
}

// ランダムに合法手を進めながら、Copy() したハッシュと元の Board を
// 同じ手順で進めたハッシュが一致し続けることを確認する。
// (Copy が hash を引き継ぎ、Action の差分更新がどちらの Board でも
// 同じ結果になることのテスト)
func TestHashCopyMatchesReplay(t *testing.T) {
	b, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}

	for i := 0; i < 20; i++ {
		actions := b.Candidate()
		if len(actions) == 0 {
			break
		}
		a := actions[i%len(actions)]

		copied := b.Copy()
		if copied.Hash() != b.Hash() {
			t.Fatalf("step %d: copy hash %d != original hash %d", i, copied.Hash(), b.Hash())
		}

		if !copied.Action(a) {
			t.Fatalf("step %d: action %s failed to apply on copy", i, a.String())
		}
		if !b.Action(a) {
			t.Fatalf("step %d: action %s failed to apply on original", i, a.String())
		}

		if copied.Hash() != b.Hash() {
			t.Fatalf("step %d: after applying %s, copy hash %d != original hash %d", i, a.String(), copied.Hash(), b.Hash())
		}
	}
}

// Stage I: DoMove の Zobrist 差分更新が computeHash() の全再計算と
// 常に一致することを、ランダムプレイアウト(固定シード、50手×10ゲーム)で
// 検証する。さらに UndoMove 後に盤面文字列・hash・turn・num が
// DoMove 前と完全一致することも確認する。
func TestDoMoveUndoMoveHashMatchesRecompute(t *testing.T) {

	r := rand.New(rand.NewSource(20240719))

	const numGames = 10
	const maxPlies = 50

	for g := 0; g < numGames; g++ {

		b, err := shogi.NewBoard(shogi.StartPos)
		if err != nil {
			t.Fatalf("NewBoard() error: %v", err)
		}

		for p := 0; p < maxPlies; p++ {

			actions := b.Candidate()
			if len(actions) == 0 {
				break
			}
			a := actions[r.Intn(len(actions))]

			//DoMove前のスナップショット
			prevBoardStr := fmt.Sprintf("%#v", b)
			prevHash := b.Hash()
			prevTurn := b.Turn()

			u, ok := b.DoMove(a)
			if !ok {
				t.Fatalf("game %d ply %d: DoMove(%s) failed", g, p, a.String())
			}

			//差分更新されたHashが全再計算と一致するか
			want := shogi.ExportBoardComputeHash(b)
			if b.Hash() != want {
				t.Fatalf("game %d ply %d: after DoMove(%s) hash=%d, want %d (recomputed)",
					g, p, a.String(), b.Hash(), want)
			}

			//UndoMoveで完全に元へ戻るか
			b.UndoMove(u)

			if fmt.Sprintf("%#v", b) != prevBoardStr {
				t.Fatalf("game %d ply %d: UndoMove(%s) did not restore board state\nbefore:\n%s\nafter:\n%s",
					g, p, a.String(), prevBoardStr, fmt.Sprintf("%#v", b))
			}
			if b.Hash() != prevHash {
				t.Fatalf("game %d ply %d: UndoMove(%s) hash=%d, want %d", g, p, a.String(), b.Hash(), prevHash)
			}
			if b.Turn() != prevTurn {
				t.Fatalf("game %d ply %d: UndoMove(%s) turn=%v, want %v", g, p, a.String(), b.Turn(), prevTurn)
			}

			//実際に手を進めて次のplyへ(DoMove/UndoMoveの繰り返しによる
			//スライス容量の使い回しが壊れないことも合わせて確認する)
			u2, ok := b.DoMove(a)
			if !ok {
				t.Fatalf("game %d ply %d: re-DoMove(%s) failed", g, p, a.String())
			}
			_ = u2
		}
	}
}

// Action は DoMove と同じ差分更新で hash を進める。ランダムプレイアウトで、
// 毎手 computeHash() の全再計算と一致し、DoMove した Board とも
// 盤面・hash・手番・千日手の判定が揃うことを検証する。
func TestActionHashMatchesRecompute(t *testing.T) {

	r := rand.New(rand.NewSource(20270102))

	const numGames = 10
	const maxPlies = 200

	captures, drops, promotes := 0, 0, 0
	for g := 0; g < numGames; g++ {

		b, err := shogi.NewBoard(shogi.StartPos)
		if err != nil {
			t.Fatalf("NewBoard() error: %v", err)
		}

		for p := 0; p < maxPlies; p++ {

			actions := b.Candidate()
			if len(actions) == 0 {
				break
			}
			a := actions[r.Intn(len(actions))]
			if a.Enemy() != nil {
				captures++
			}
			if a.Hit() {
				drops++
			}
			if a.Promotes() {
				promotes++
			}

			done := b.Copy()
			if _, ok := done.DoMove(a); !ok {
				t.Fatalf("game %d ply %d: DoMove(%s) failed", g, p, a.String())
			}
			if !b.Action(a) {
				t.Fatalf("game %d ply %d: Action(%s) failed", g, p, a.String())
			}

			if want := shogi.ExportBoardComputeHash(b); b.Hash() != want {
				t.Fatalf("game %d ply %d: after Action(%s) hash=%d, want %d (recomputed)",
					g, p, a.String(), b.Hash(), want)
			}
			if fmt.Sprintf("%#v", b) != fmt.Sprintf("%#v", done) || b.Hash() != done.Hash() ||
				b.Turn() != done.Turn() || b.Repetition() != done.Repetition() {
				t.Fatalf("game %d ply %d: Action(%s) and DoMove differ", g, p, a.String())
			}
		}
	}

	if captures == 0 || drops == 0 || promotes == 0 {
		t.Errorf("playouts do not cover every kind of move: captures=%d drops=%d promotes=%d",
			captures, drops, promotes)
	}
}

// Action が失敗したときは false を返し、hash・手番を進めないこと。
func TestActionFailureKeepsHash(t *testing.T) {
	b, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		t.Fatalf("NewBoard() error: %v", err)
	}
	hash, turn := b.Hash(), b.Turn()

	//駒の無いマスからの移動
	if b.Action(shogi.NewAction("5e5d")) {
		t.Fatal("expected Action() to fail")
	}
	if b.Hash() != hash || b.Turn() != turn {
		t.Errorf("hash or turn changed by a failed Action()")
	}
}

// null move の hash が全再計算と一致し、戻せば盤・hash・手番・千日手の判定まで元どおりになること。
func TestNullMoveRestores(t *testing.T) {
	r := rand.New(rand.NewSource(20270103))
	b, err := shogi.NewBoard(shogi.StartPos)
	if err != nil {
		t.Fatal(err)
	}
	tried := 0
	for p := 0; p < 200; p++ {
		if !b.InCheck() {
			tried++
			before, hash, turn := b.Copy(), b.Hash(), b.Turn()
			b.DoNullMove()
			if b.Turn() == turn || b.Hash() == hash {
				t.Fatalf("ply %d: the turn did not change", p)
			}
			if want := shogi.ExportBoardComputeHash(b); b.Hash() != want {
				t.Fatalf("ply %d: hash=%d, want %d (recomputed)", p, b.Hash(), want)
			}
			b.UndoNullMove()
			if fmt.Sprintf("%#v", b) != fmt.Sprintf("%#v", before) || b.Hash() != hash || b.Turn() != turn || b.Repetition() != before.Repetition() {
				t.Fatalf("ply %d: the board is not restored", p)
			}
		}
		actions := b.Candidate()
		if len(actions) == 0 {
			break
		}
		if !b.Action(actions[r.Intn(len(actions))]) {
			t.Fatal("Action() failed")
		}
	}
	if tried < 50 {
		t.Errorf("only %d positions were tried", tried)
	}
}
