# engine の TODO

`engine` を**単体で使えるエンジンとして仕上げる**ための積み残し。
実装状況そのものは `AGENTS.md` の「Status」節にあり、ここはその先の話。

## 前提が変わった（2026-08-08）

**`ikkyoku` は `engine` の探索を Go の関数として直接呼ばず、USI を話す相手として
繋ぐことにした**（`ikkyoku/_docs/design-engine.md` の案 B）。

```
ikkyoku(USIクライアント) ──stdin/stdout(USI)──> エンジンのプロセス
```

繋ぎ先は「USI を話すプロセス」なら何でもよく、やねうら王・水匠も `prokishi.exe` も
同じ口に入る。**`engine` はその選択肢の 1 つ**という位置づけになった。

今の ikkyoku は外部エンジンの exe を繋げる。`engine` は**同梱エンジン**として、
エンジンのパスが空のときに同じプロセスの中から USI で使われている（`ikkyoku/usi/local.go`）。
`engine` の exe を配れることが、この同梱エンジンを消す条件の 1 つ（下記 4）。
消したあと Go の依存として残るのは、合法手の判定（`ikkyoku/legal`）だけ。

これが意味すること:

- **`engine` の外向きの顔は Go の API ではなく USI になる。** 使いにくさが出るのは
  `usi.go` の側で、`search` の API ではない
- **最終的には `engine` が「エンジンの exe」を配る。** 今の `_cmd/think.go` +
  `_samples.ThinkEngine` はサンプルであって製品ではない
- **棋力と USI の作りが、そのまま検討ツールとしての使い勝手になる。**
  ikkyoku の構想（「次善手を選んだらどう転ぶかを辿る」）は候補手が複数並ぶことが前提

## 進める順番（2027-01-02 に見直し）

1 の MultiPV は「無いと ikkyoku の中核が作れない」として最優先にしていたが、今は外部エンジンに
MultiPV を頼めるので、**ikkyoku の中核はここで止まらない。** 最優先からは外した。

次に何から進めるかは決めていない。案は **4（exe として配る）**を先にすること
（検討に使うのに要る `score mate`・`pv`・`movetime` は済み）。

---

## 1. MultiPV が無い

**`engine` だけで検討するには要る。** 「最善手ではない手を選んだらどうなるか」を辿るのが
ikkyoku の構想の中心で、`bestmove` 1 個では足りない。今は外部エンジンなら候補手が
複数並ぶが、同梱エンジンでは 1 手しか出ない。

- [ ] `search.Options` に `MultiPV` を足す
      `search.Options` に `MultiPV int` を足す（`Result` は単一手・除外手リストも無い）
- [ ] ルートで上位 N 手を保持する
      ルートで上位 N 手を保持する（今は `searchRoot` が最善 1 手だけを返す）
- [ ] `info multipv` を出す
      `info multipv <n>` を出す（下記 2 と一緒）
- [ ] `MultiPV` を option として宣言する
      `usi` 応答で `option name MultiPV type spin default 1 min 1 max 128` を宣言する

⚠️ **αβ は「上位 N 手を正しく順位付けする」ようにはできていない。** 2 番手以降は
枝刈りで正確な値が付かないので、MultiPV では**ルートの各手を独立した窓で探索する**
必要がある（一般的な実装では aspiration + 除外リスト）。単に上位 N 個を拾うだけでは
順位も評価値も嘘になる。

## 2. `info` 行（`usi.go` の `formatInfo`）

今出しているのは
`info depth <d> [seldepth <n>] score <cp <v>|mate <n>> nodes <n> time <ms> [nps <n>] [hashfull <n>] [pv <手>…]`。

⚠️ `search.Info` を `shogi.Info` に詰め替えるエンジンは、`Mate`・`SelDepth`・`HashFull` も写すこと
（写さなければ 0 のままで、その項目は出ない）。

- [x] 詰みを `score mate` で出す
      `search` が `Info.Mate` に詰みまでの手数（勝ちは正、負けは負）を入れ、0 でなければ
      `score mate <n>` で出す。`ScoreCP` には今までどおり `MateScore - ply` の生値が入る
- [x] `info` に経過時間（`time`）を出す
      探索を始めてからの時間を USI 層で測る（前の探索の終わりを待った分は含めない）
- [x] `info` に `nps` を出す
      `nodes` と `time` から計算する。1ms に満たない間は省く。このために `Info.Nodes` を
      深さごとの数から、深さ 1 からの合計に変えた
- [x] 並列探索の `nodes`・`nps` に全 worker の分を入れる
      worker ごとに数え、worker0 が `info` を出すときに探索中の分も含めて合計する
- [x] `info` に `seldepth`・`hashfull` を出す
      `seldepth` はその深さで到達した最大の手数（静止探索を含む。並列時は worker0 の分）。
      `hashfull` は置換表の先頭 1000 エントリを見た使用率
- [x] 読み筋（`pv`）を 2 手目以降も出す
      最善手から置換表をたどって復元する。値の確定したエントリだけを使い、合法手と照合する。
      上書きされたエントリに当たるとそこで切れるので、深さより短いことがある。静止探索の手は入らない
- [ ] `info string` を出せるようにする
      `info string`（エンジン側の任意メッセージ。デバッグに効く）。今は使う場面が無いので、
      必要になったときに形を決める

## 3. `go` のパラメータが足りない（`usi.go` の `parseGoTime`）

読んでいるのは `infinite` / `movetime` / `btime` / `wtime` / `byoyomi` / `binc` / `winc`。

- [x] `go movetime` に対応する
      **`go movetime <ms>`。** 対局用の時間配分ではなく「この局面をこれだけ考えて」
      という指定。指定の時間をそのまま使い、`btime` などが一緒にあっても優先する
- [x] `go infinite` を意図して扱う
      エンジンが先に読み終えても、`stop`（または次の `go`・`quit`）まで `bestmove` を返さない。
      `info` は待たずに流す。USI 層で待つので、`GetBest` だけのエンジンでも同じ。
      ikkyoku は解析を常に `go infinite` で投げるので、早く読み切る局面（詰みなど）でも
      同梱エンジンは指定の秒数いっぱいかかる
- [ ] `go depth`・`go nodes` に対応する
      `go depth <n>` / `go nodes <n>`
- [ ] `go ponder`・`ponderhit` に対応する
      `go ponder` / `ponderhit`（`AGENTS.md` の Known gaps にもある）

## 4. exe として配る

- [ ] 製品として配るエンジン本体を決める
      **製品としてのエンジン本体を決める。** `_samples.ThinkEngine` は
      `thinkDepth = 4` 固定のサンプルで、時間制御もオプションも持たない
- [ ] 配る exe を通常のディレクトリに置く
      `_samples` / `_cmd` は `_` 始まりなので `go build ./...` の対象外。
      **配る exe は通常のディレクトリに置く**（他プロジェクトから import される
      可能性のある `_samples` を実体にしない）
- [ ] `setoption` で深さなどを変えられるようにし、`usi` の応答で宣言する
      `setoption` で深さ・スレッド数・置換表サイズを変えられるようにし、
      `usi` 応答で `option` として宣言する。今は `setOption` が受け取るだけで、`usi` 応答は
      `id name` / `id author` / `usiok` だけ（`option` の宣言が 1 つも無い）
- [x] ログの出力先を決める
      利用者のキャッシュ用フォルダ（`os.UserCacheDir()`。Windows は `%LOCALAPPDATA%`）の
      `shinte-engine/shogi_<pid>.log`。場所を変えるときは `StartWithLogFile`。
      起動のたびに 1 つ増えるので、新しい 10 個だけ残して古いものは消す
- [ ] 名前・バージョン・作者を埋める
      名前・バージョン・作者を埋める（`_samples` は "thinking Engine" / "0.0.0"）

## 5. USI の細かい穴

- [x] 入玉宣言（`bestmove win`）を送れるようにする
      持ち時間（`btime` など）の付いた対局用の `go` で `CanDeclareWin()`（27 点法）なら、探索せずに
      `bestmove win` を返す。`go infinite`・`go movetime`・時間指定の無い `go` は検討とみなし、
      宣言できても読み筋と評価値を出す。
      ⚠️ ikkyoku は対局でも `go infinite` で呼ぶので、同梱エンジンは宣言しない
- [x] `gameover`・`usinewgame` で後始末をする
      どちらも受け取って何もしない。`search` は置換表を探索ごとに作るので、今は片付ける
      ものが無い。探索をまたいで置換表を使い回すようにしたら、破棄する入口はここ
- [x] 何も探索していないときの `stop` を確かめる
      何も返さず、後のコマンドにも影響しない。`go` 直後の `stop` には `bestmove` を返す
- [x] 知らないコマンドでエンジンを終わらせない
      `ponderhit` や知らない語を受け取ると `Start` がエラーで抜け、エンジンが落ちていた。
      ログに残して読み飛ばす

## 6. 棋力

**ikkyoku から見ると、ここが「使えるかどうか」を決める。**

- [ ] 評価関数（PST）の素性を決める
      PST が手作り・未調整（`AGENTS.md` の Known gaps）。まず評価関数の素性を決める
- [x] `Action()` の hash を差分更新にする
      `DoMove` を通すようにした
- [ ] 無駄合いを詰み探索で枝刈りしていない
- [ ] 定跡が無い

## 文書

- [x] README の冒頭を「何ができるか」の文章にする
      今は「基盤部分です」と開発途中の話で始まり、題も `shogi` のまま。最初の段落を、使う人に向けて「こういうことができます」と伝える文章にする。作成目標の話はその後に回す。長くなる話は別の文書に移してリンクする(見本は mockrock の README)。

## 参考

- 検討の経緯: `ikkyoku/_docs/design-engine.md`
- 全体の構想: ワークスペース（`ShinteLab/shinte`）の `TODO.md`
