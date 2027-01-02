package shogi

import (
	"math/rand"
	"reflect"
	"sort"
	"testing"
)

// Stage H: ピン検出方式の新 legalCandidate と、従来の copyLite ベースの
// legalCandidateSlow の結果集合が完全一致することを、ランダムプレイアウトで
// 検証する。王手局面・ピン局面は指し手を進めるうちに自然に多数出現する。
func TestLegalCandidateMatchesSlow(t *testing.T) {

	r := rand.New(rand.NewSource(20240719))

	const numGames = 15
	const minPlies = 20
	const maxPlies = 80

	total := 0
	mismatches := 0

	for g := 0; g < numGames; g++ {

		b, err := NewBoard(StartPos)
		if err != nil {
			t.Fatalf("NewBoard() error: %v", err)
		}

		plies := minPlies + r.Intn(maxPlies-minPlies+1)

		for p := 0; p < plies; p++ {

			fast := b.legalCandidate(true)
			slow := b.legalCandidateSlow(true)
			total++

			fastStrs := sortedActionStrings(fast)
			slowStrs := sortedActionStrings(slow)

			if !equalStrings(fastStrs, slowStrs) {
				mismatches++
				t.Errorf("game %d ply %d: mismatch\nfast(%d)=%v\nslow(%d)=%v",
					g, p, len(fastStrs), fastStrs, len(slowStrs), slowStrs)
				if mismatches > 5 {
					t.Fatalf("too many mismatches (%d), stopping early", mismatches)
				}
			}

			if len(fast) == 0 {
				//詰み/ステイルメイト相当。この対局はここで終了。
				break
			}

			a := fast[r.Intn(len(fast))]
			if !b.Action(a) {
				t.Fatalf("game %d ply %d: failed to apply chosen move %s", g, p, a.String())
			}
		}
	}

	t.Logf("checked %d positions across %d games, %d mismatches", total, numGames, mismatches)
}

func sortedActionStrings(actions []*Action) []string {
	s := make([]string, 0, len(actions))
	for _, a := range actions {
		s = append(s, a.String())
	}
	sort.Strings(s)
	return s
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Captures が、Candidate から駒を取る手を抜き出したものと、並びも中身も同じこと。
// 打つ手が、文字列から作ったものと同じこと。玉の無い局面でも見る。
func TestCapturesMatchCandidate(t *testing.T) {

	r := rand.New(rand.NewSource(20270105))
	captures, drops, checks := 0, 0, 0
	for g := 0; g < 12; g++ {
		start := StartPos
		if g%4 == 3 {
			start = "sfen 4k4/1r5b1/ppppppppp/9/9/9/PPPPPPPPP/1B5R1/LNSG1GSNL b 2P2p 1" //先手の玉が無い
		}
		b, err := NewBoard(start)
		if err != nil {
			t.Fatal(err)
		}
		for p := 0; p < 150; p++ {
			all := b.Candidate()
			if len(all) == 0 {
				break
			}
			if b.InCheck() {
				checks++
			}
			var want []*Action
			for _, a := range all {
				if a.Enemy() != nil {
					want = append(want, a)
				}
				if a.Hit() {
					drops++
					if parsed := NewAction(a.String()); !reflect.DeepEqual(a, parsed) {
						t.Fatalf("game %d ply %d: drop %s = %#v, want %#v", g, p, a, *a, *parsed)
					}
				}
			}
			got := b.Captures()
			if len(got) != len(want) {
				t.Fatalf("game %d ply %d: got %v, want %v", g, p, got, want)
			}
			for i := range got {
				if !reflect.DeepEqual(got[i], want[i]) {
					t.Fatalf("game %d ply %d: got %v, want %v", g, p, got, want)
				}
			}
			captures += len(got)

			//取る手があれば選びやすくして、持ち駒の多い局面まで進める
			a := all[r.Intn(len(all))]
			if len(got) > 0 && r.Intn(2) == 0 {
				a = got[r.Intn(len(got))]
			}
			if a.Enemy() != nil && a.Enemy().Type() == King {
				break //玉の無い側の相手の玉は取らない
			}
			b.Action(a)
		}
	}
	if captures < 100 || drops < 1000 || checks == 0 {
		t.Errorf("not covered: captures=%d drops=%d checks=%d", captures, drops, checks)
	}
}
