# engine

自分の将棋エンジンを Go で作れます。ルールどおりの手を出すところと、将棋ソフトとのやり取り（USI）は済んでいるので、「どの手を選ぶか」だけを書けば、いつもの将棋ソフトで対局できます。

## こんなことができます

- **エンジンを作る** — 局面を受け取って 1 手を返すだけで、USI エンジンになります
- **合法手を調べる** — 王手放置・二歩・打ち歩詰めなどを除いた、指せる手だけを取り出せます
- **読ませる** — 付属の探索（αβ・置換表・並列）を呼んで、最善手と評価値を得られます
- **終局を判定する** — 千日手、連続王手の千日手、入玉宣言を見分けられます

今は、強さよりも作りやすさを目指した段階です。

<!-- 画像がほしい: 将棋ソフトに登録したサンプルのエンジンと対局しているところ -->

## 使いはじめる

付属のエンジン `shinte-engine` をビルドして、将棋ソフトにエンジンとして登録します。

```bash
go build -o _dist/shinte-engine.exe ./cmd/shinte-engine
```

ソースを取得せずに入れることもできます（v0.4.0 から）。

```bash
go install github.com/ShinteLab/engine/cmd/shinte-engine@latest
```

将棋ソフトには「shinte-engine 0.4.0」のように、バージョン付きの名前で出ます。次の設定を変えられます。

| 設定 | 内容 | 既定 |
|---|---|---|
| Threads | 並列に読む数 | CPU の数（最大 8） |
| USI_Hash | 読んだ結果を覚えておくメモリの大きさ（MB） | 16 |
| DepthLimit | 読む深さの上限。弱くしたいときは 3 などにします | 0（上限なし） |

### エンジンのサンプル

自分のエンジンを作るときの見本です。

```bash
go build -o _dist/think.exe _cmd/think.go
```

- _samples/giveup.go すぐ投了するエンジン
- _samples/move.go 可能な手をランダムで動作するエンジン
- _samples/checkmate.go 王手を回避するエンジン
- _samples/thinking.go 4階層の予測を行うエンジン

自分のプログラムから使うときは、次で取得します。

```bash
go get github.com/ShinteLab/engine
```

## くわしい説明

- [TODO](TODO.md) — 今できていないことと、進める順番
- [作り始めたころの計画](_docs/plan.md)

## ライセンス

[MIT License](LICENSE)
