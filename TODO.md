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
`engine` の exe（`cmd/shinte-engine`。下記 4）を配れることが、この同梱エンジンを消す条件の 1 つ。
消したあと Go の依存として残るのは、合法手の判定（`ikkyoku/legal`）だけ。

これが意味すること:

- **`engine` の外向きの顔は Go の API ではなく USI になる。** 使いにくさが出るのは
  `usi.go` の側で、`search` の API ではない
- **`engine` が「エンジンの exe」を配る。** それが `cmd/shinte-engine`。
  `_cmd/think.go` + `_samples.ThinkEngine` はサンプルであって製品ではない
- **棋力と USI の作りが、そのまま検討ツールとしての使い勝手になる。**
  ikkyoku の構想（「次善手を選んだらどう転ぶかを辿る」）は候補手が複数並ぶことが前提

## 進める順番（2027-01-02 に見直し）

1 の MultiPV と、4（exe として配る）のエンジン本体はできた。4 の残りは配る手順。
その次に何から進めるかは決めていない。

---

## 1. MultiPV

「最善手ではない手を選んだらどうなるか」を辿るのが ikkyoku の構想の中心で、`bestmove` 1 個では
足りない。`search` と `cmd/shinte-engine` は候補の手を複数出せるようになった。

- [x] `search.Options` に `MultiPV` を足す
      0 と 1 は最善手だけ（前と同じ結果）。合法手より多ければ合法手の数になる
- [x] ルートで上位 N 手を保持する
      `searchDepth` が、選んだ手を除いて全幅の窓で読み直すのを N 回繰り返す。N を増やした分だけ
      同じ時間で読める深さは浅くなる。時間切れの深さでは、読み終えた候補だけを使い、足りない分を
      前の深さの候補で埋める（なので候補ごとに `depth` が 1 つ違うことがある）
- [x] `info multipv` を出す
      深さごとに、順位の順に N 行。N が 1 のときは `multipv` を付けない
- [x] `MultiPV` を option として宣言する
      `cmd/shinte-engine` の `MultiPV`（1〜128、既定 1）
- [x] ikkyoku の同梱エンジンでも候補を複数出す
      `ikkyoku/usi/local.go` が `SetOption`（`OptionEngine`）で `MultiPV` を受け取り、
      `search.Options` に渡して、`Info` の `MultiPV` を写す

⚠️ **αβ は「上位 N 手を正しく順位付けする」ようにはできていない。** 2 番手以降は
枝刈りで正確な値が付かない。1 回の探索から上位 N 個を拾う形に「高速化」しないこと
（順位も評価値も嘘になる。`TestMultiPVMatchesIndependentSearch` が見張っている）。

## 2. `info` 行（`usi.go` の `formatInfo`）

今出しているのは
`info depth <d> [seldepth <n>] [multipv <k>] score <cp <v>|mate <n>> nodes <n> time <ms> [nps <n>] [hashfull <n>] [pv <手>…]`。

⚠️ `search.Info` を `shogi.Info` に詰め替えるエンジンは、`Mate`・`SelDepth`・`MultiPV`・`HashFull` も写すこと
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
      最善手が決まるたびに、置換表をたどって復元しておく（探索を終えてからたどると、残りの手を読む
      間に上書きされて短くなる）。値の確定したエントリだけを使い、合法手と照合する。
      それでも上書きされたエントリに当たるとそこで切れるので、深さより短いことがある。静止探索の手は入らない
- [ ] `info string` を出せるようにする
      `info string`（エンジン側の任意メッセージ。デバッグに効く）。今は使う場面が無いので、
      必要になったときに形を決める

## 3. `go` のパラメータが足りない（`usi.go` の `parseGoTime`）

読んでいるのは `infinite` / `depth` / `nodes` / `movetime` / `btime` / `wtime` / `byoyomi` / `binc` / `winc`。

- [x] `go movetime` に対応する
      **`go movetime <ms>`。** 対局用の時間配分ではなく「この局面をこれだけ考えて」
      という指定。指定の時間をそのまま使い、`btime` などが一緒にあっても優先する
- [x] `go infinite` を意図して扱う
      エンジンが先に読み終えても、`stop`（または次の `go`・`quit`）まで `bestmove` を返さない。
      `info` は待たずに流す。USI 層で待つので、`GetBest` だけのエンジンでも同じ。
      ikkyoku は解析を常に `go infinite` で投げるので、早く読み切る局面（詰みなど）でも
      同梱エンジンは指定の秒数いっぱいかかる
- [x] `go depth`・`go nodes` に対応する
      上限は `GoLimits(ctx)` でエンジンに渡る（時間と違って USI 層では止められないので、守るのは
      エンジン）。`cmd/shinte-engine` は `search.Options` の `Depth`・`Nodes` に渡す。時間や `stop` とも
      一緒に使え、早いほうで止まる。1 スレッドなら `go nodes` は何度でも同じ読みになる
- [ ] `go ponder`・`ponderhit` に対応する
      `go ponder` / `ponderhit`（`AGENTS.md` の Known gaps にもある）

## 4. exe として配る

- [x] 製品として配るエンジン本体を決める
      `cmd/shinte-engine`。持ち時間の期限（または `stop`）まで深く読む。止まるきっかけが何も無い
      `go` は 10 秒で指す
- [x] 考えるまでもない局面では早く指す
      詰み（負けも）を証明したら、時間が余っていても指す。証明とみなすのは、詰みの手数が読んだ
      深さ以内のとき。合法手が 1 つなら、持ち時間のある対局の `go` でだけ、1 手読んですぐ指す
      （`go movetime`・`go infinite` は検討なので読み続ける）。検討で `MultiPV` が 2 以上のときは、
      1 番手が詰みでも残りの候補を読み続ける
- [x] 配る exe を通常のディレクトリに置く
      `cmd/shinte-engine` は `go build ./...` と `go test ./...` の対象
- [x] `setoption` で深さなどを変えられるようにし、`usi` の応答で宣言する
      `Threads`・`USI_Hash`（MB）・`DepthLimit`（0 は上限なし）・`MultiPV`。次の探索から効く。
      宣言は `OptionDeclarer` を実装したエンジンなら出る（サンプルは実装していない）
- [x] ログの出力先を決める
      どれも利用者のキャッシュ用フォルダ（`os.UserCacheDir()`。Windows は `%LOCALAPPDATA%`）の
      `shinte-engine` に作る。
      `cmd/shinte-engine` は `shinte-engine_<日付>.log`。同時に起動した分も同じファイルに書くので、
      行ごとに pid を付ける。14 日分を残す。
      `shogi.Start` を使うサンプルや自作エンジンは `shogi_<pid>.log`。場所を変えるときは
      `StartWithLogFile`。起動のたびに 1 つ増えるので、新しい 10 個だけ残す
- [x] 名前・バージョン・作者を埋める
      「shinte-engine <版>」・ShinteLab。版は書かずに git のタグから入る
- [ ] 配る手順を決める
      今は自分で `go build` / `go install` するだけ。zip とリリースの作り方は決めていない

## 5. USI の細かい穴

- [x] 入玉宣言（`bestmove win`）を送れるようにする
      持ち時間（`btime` など）の付いた対局用の `go` で `CanDeclareWin()`（27 点法）なら、探索せずに
      `bestmove win` を返す。`go infinite`・`go movetime`・時間指定の無い `go` は検討とみなし、
      宣言できても読み筋と評価値を出す。
      ⚠️ ikkyoku は対局でも `go infinite` で呼ぶので、同梱エンジンは宣言しない
- [x] `gameover`・`usinewgame` で後始末をする
      `usinewgame` は `NewGameEngine` を実装したエンジンに届く。`cmd/shinte-engine` は置換表を
      手をまたいで使い回すので、ここで頼まれて次の探索の前に消す。`gameover` は片付けるものが
      無いので、受け取って何もしない
- [x] 何も探索していないときの `stop` を確かめる
      何も返さず、後のコマンドにも影響しない。`go` 直後の `stop` には `bestmove` を返す
- [x] 知らないコマンドでエンジンを終わらせない
      `ponderhit` や知らない語を受け取ると `Start` がエラーで抜け、エンジンが落ちていた。
      ログに残して読み飛ばす

## 6. 棋力

**ikkyoku から見ると、ここが「使えるかどうか」を決める。**

- [x] 変更の前後で強さを比べられるようにする
      `cmd/usi-match`。2 つの exe を、同じ序盤から先後を入れ替えて対局させ、勝率とレーティング差を出す
      （使い方は `AGENTS.md`）。**強くするための変更は、これで確かめてから入れること**
- [ ] 探索を深くする
      null move・LMR など、一般的な枝刈りが入っていない（今は 2 秒で深さ 6 前後）。
      評価関数より先に効きそう。1 つずつ入れて `usi-match` で確かめる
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
