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

## 進める順番（2026-12-26 に見直し）

1 の MultiPV は「無いと ikkyoku の中核が作れない」として最優先にしていたが、今は外部エンジンに
MultiPV を頼めるので、**ikkyoku の中核はここで止まらない。** 最優先からは外した。

次に何から進めるかは決めていない。案は **4（exe として配る）**を先にし、検討に使うのに要る
2 の `score mate`・`pv` と 3 の `movetime` を合わせて入れること。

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

## 2. `info` 行が痩せている（`usi.go` の `formatInfo`）

今出しているのは `info depth <d> score cp <v> nodes <n> [pv <手>]` だけ。

- [ ] 詰みを `score mate` で出す
      **`score mate <n>`。** `Info.Mate` はフィールドがあるだけで `search` が埋めていない。
      詰みも `score cp 1048571`（`MateScore - ply` の生値）として出るので、
      GUI 側は自前で「MateScore に近ければ詰み」と判定するしかない
- [ ] `info` に経過時間（`time`）を出す
      **`time <ms>`。** 経過時間が出せないと GUI 側で NPS も進捗も出せない
- [ ] `info` に `nps`・`seldepth`・`hashfull` を出す
      `nps` / `seldepth` / `hashfull`
- [ ] 読み筋（`pv`）を 2 手目以降も出す
      **`pv` が 1 手しかない。** `iterativeDeepen` が `PV: []*Action{res.Action}` を
      渡しているだけで、置換表から読み筋を復元していない。**読み筋は検討 UI の本体**
- [ ] `info string` を出せるようにする
      `info string`（エンジン側の任意メッセージ。デバッグに効く）

## 3. `go` のパラメータが足りない（`usi.go` の `parseGoTime`）

読んでいるのは `btime` / `wtime` / `byoyomi` / `binc` / `winc` だけ。

- [ ] `go movetime` に対応する
      **`go movetime <ms>`。** 対局用の時間配分ではなく「この局面をこれだけ考えて」
      という指定で、**検討ツールが一番使うのはこれ**。今は解釈されず 0（無制限）に落ちる
- [ ] `go infinite` を意図して扱う
      **`go infinite`。** 結果的に無制限にはなるが、意図して扱っているわけではない
      （`stop` が来るまで返さない、という契約を明示したい）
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
- [ ] `setoption` で深さなどを変えられるようにする
      `setoption` で深さ・スレッド数・置換表サイズを変えられるようにし、
      `usi` 応答で `option` として宣言する（今は `setOption` が受け取るだけで宣言が無い）
- [ ] ログの出力先を決める
      ログの出力先。今は**カレントディレクトリに `shogi_<pid>.log`** を作る。
      GUI から起動されると GUI 側の作業ディレクトリに散らかる
- [ ] 名前・バージョン・作者を埋める
      名前・バージョン・作者を埋める（`_samples` は "thinking Engine" / "0.0.0"）

## 5. USI の細かい穴

- [ ] 入玉宣言（`bestmove win`）を送れるようにする
      **入玉宣言の出口が無い。** `CanDeclareWin()`（27 点法）は実装されているのに、
      USI 側に `bestmove win` を送る経路が無い
- [ ] `gameover`・`usinewgame` で後始末をする
      `gameover` を無視している（`usinewgame` も何もしない）。
      置換表の破棄など、局面が変わったときの後始末が要るなら入口はここ
- [ ] `usi` の応答で option を宣言する
      `usi` 応答が `id name` / `id author` / `usiok` だけ。`option` の宣言が 1 つも無い
- [ ] 何も探索していないときの `stop` を確かめる
      `stop` に対する `bestmove` は返るが、**`stop` 前に何も探索していない場合**の
      挙動が未確認（`go` 直後の `stop`）

## 6. 棋力

**ikkyoku から見ると、ここが「使えるかどうか」を決める。**

- [ ] 評価関数（PST）の素性を決める
      PST が手作り・未調整（`AGENTS.md` の Known gaps）。まず評価関数の素性を決める
- [ ] `Action()` の hash を差分更新にする
      `Action()` が hash を毎回再計算している（`DoMove` だけが差分更新）
- [ ] 無駄合いを詰み探索で枝刈りしていない
- [ ] 定跡が無い

## 文書

- [x] README の冒頭を「何ができるか」の文章にする
      今は「基盤部分です」と開発途中の話で始まり、題も `shogi` のまま。最初の段落を、使う人に向けて「こういうことができます」と伝える文章にする。作成目標の話はその後に回す。長くなる話は別の文書に移してリンクする(見本は mockrock の README)。

## 参考

- 検討の経緯: `ikkyoku/_docs/design-engine.md`
- 全体の構想: ワークスペース（`ShinteLab/shinte`）の `TODO.md`
