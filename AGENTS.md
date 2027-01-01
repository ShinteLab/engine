# AGENTS.md

This file provides guidance to coding agents working with code in this repository.

## Overview

A Go shogi engine library: bitboard-based board representation, fully legal move generation (perft-verified), the USI protocol loop, and a `search` subpackage (alpha-beta + quiescence + transposition table + Lazy SMP). An engine author implements the `Engine` interface (engine.go) and calls `shogi.Start(engine)`; optional interfaces `ContextEngine` (info output / stop), `MateEngine` (`go mate`), `OptionEngine` (`setoption`), `OptionDeclarer` (`option` lines in the `usi` reply) and `NewGameEngine` (`usinewgame`) unlock USI extensions. `cmd/shinte-engine` is the engine executable we ship. Comments and docs are in Japanese.

This directory is `package shogi` and its own Go module, `github.com/ShinteLab/engine`. Import paths are `github.com/ShinteLab/engine` and `github.com/ShinteLab/engine/search`. `core` is pulled in by tag (`github.com/ShinteLab/core v0.2.0`, through the module proxy — no `replace`). Edits to the local `../core` do not reach engine until `core` is tagged and this `require` is bumped (`go get github.com/ShinteLab/core@vX.Y.Z`). See the parent directory's `AGENTS.md` for cross-project rules. Outstanding work (ponder, distribution, etc.) is tracked in `TODO.md`.

### Dependency on `core`

SFEN/USI notation is **not implemented here** — it lives in `github.com/ShinteLab/core/sfen` and `github.com/ShinteLab/core/usi`. `core/sfen` is shared with suteme and ikkyoku, `core/usi` with ikkyoku; the frontends use the JS counterpart, `core/web`. Used from board.go, piece.go (`sfen`), action.go, pos.go, search/tt.go (`usi`).

- `core/sfen`'s piece codes are numerically identical to this package's `PieceType` base values, so engine passes its own piece types through **without conversion**. Do not renumber `PieceType` without changing `core/sfen` in the same edit.
- Keep conversions at the I/O boundary (`position` parsing, `bestmove` output). Never add SFEN/USI string work inside move generation or search.
- If you need a new notation helper, add it to `core`, not here.

## Commands

```powershell
go build ./...              # library + search + cmd/shinte-engine (underscore dirs are excluded by the go tool)
go test ./...               # all tests (same packages)
go build -o _dist/shinte-engine.exe ./cmd/shinte-engine   # the shipped engine
go build -o _dist/usi-match.exe ./cmd/usi-match           # engine-vs-engine matches (development)
go test . -run TestPerftDepth3      # single test
go test . -bench "Candidate|Perft" -benchmem -run XXX   # benchmarks (root)
go test ./search -bench Depth4 -benchmem -run XXX       # search benchmarks
```

Sample engines live in `_samples` (`package samples`: `ThinkEngine`, `MoveEngine`, `CheckmateEngine`, `GiveupEngine`); `_cmd` holds one `main` per file that wraps one of them (they conflict; build one file at a time):

```powershell
go build -o _dist/think.exe _cmd/think.go
```

E2E smoke test (PowerShell 5.1 pipes inject a UTF-8 BOM that corrupts the first USI command — use cmd.exe piping, with `ping` for pacing so the search finishes before `quit`):

```powershell
cmd /c "(echo usi& echo isready& echo position startpos& echo go byoyomi 1000& ping -n 4 127.0.0.1 >nul& echo quit) | .\_dist\think.exe"
```

**Measuring strength (`cmd/usi-match`).** Any change meant to make the engine stronger must be checked by playing the old build against the new one. Build the old version into its own folder and keep both single-threaded:

```powershell
$env:GOBIN = "D:\tmp\old"; go install github.com/ShinteLab/engine/cmd/shinte-engine@vX.Y.Z   # a tag or a pushed commit
.\_dist\usi-match.exe -a _dist\shinte-engine.exe -b D:\tmp\old\shinte-engine.exe -a-opt Threads=1 -b-opt Threads=1 -games 200 -o games.txt
```

- The default limit is `go nodes 20000`: with `Threads=1` the games are fully reproducible (same `-seed` → same games, whatever `-c` or the machine load). It ignores speed, so a change that makes each node slower or faster needs `-tc` as well. ⚠️ Versions up to v0.5.0 ignore `go nodes` and think for 10 s per move — compare those with `-tc 1000+50`.
- Every opening (random legal moves, rejected when lopsided) is played twice with colors swapped. The two games are not independent, so the 95% interval comes from the spread of the pair scores; two identical engines always split each pair and give no interval. If the interval contains 0, the result says nothing yet: play more games.
- The tool is the referee (legality, mate, repetition, 27-point declaration, clocks). An engine that hangs or dies loses that game and ends its pair; three such pairs in a row stop the match. Engine logs go to temporary folders that are deleted afterwards.
- It has its own small USI client because `core/usi/client` only ever sends `go infinite` and stops it.

Known environment limitation: `go test -race` fails to load on this machine (`0xc0000139`, mingw-w64/race-runtime mismatch) — it is not a code problem. Run it from WSL instead (`GOWORK=off go test -race ./...` inside the Linux distro). Concurrency safety is covered instead by the TT xor-verify stress test (`TestTransTableConcurrentStoreProbeConsistency` in search/tt_test.go).

Engines log to `shinte-engine/shogi_<pid>.log` under `os.UserCacheDir()` (`%LOCALAPPDATA%` on Windows) — not the working directory, which is the GUI's folder when a GUI launches the engine. `StartWithLevel` changes the level, `StartWithLogFile` the file. One file per run; only the newest 10 in that folder are kept (`pruneLogs`, which touches nothing but `shogi_<digits>.log`; `StartWithLogFile` never prunes); `*.log` and `_dist` are gitignored. `cmd/shinte-engine` does not use `Start*`: it logs to `shinte-engine_<date>.log` in the same folder (see below).

**Shipped engine (`cmd/shinte-engine`).** `engine.go` is the engine, `internal/log` its logging. Options are `Threads`, `USI_Hash` (MB), `DepthLimit` (0 = none) and `MultiPV`; out-of-range values are clamped, non-numbers ignored. `setoption` / `usinewgame` arrive on the command-reader goroutine, possibly during a search, so `begin()` copies the settings under the mutex at the start of each search and is the only place that replaces or clears the table — never touch `table` elsewhere. The table is kept between moves and cleared before the first search after `usinewgame`. A `go` with no deadline that is neither `infinite` nor bounded by `DepthLimit` / `go depth` / `go nodes` is cut off after 10 s. It also answers before the time is up when a mate (won or lost) is proven (`search.Options.StopAtMate`: mate length ≤ completed depth — a longer one may still have a shorter mate) and, only if `InGame(ctx)`, when there is a single legal move. In analysis with `MultiPV` ≥ 2 a proven mate does not stop it: the other lines are still worth reading. The version is not written anywhere: it comes from the git tag through `debug.ReadBuildInfo`.

**Logging (logger.go).** The library holds no log settings: it logs through `logger()`, which is whatever `*slog.Logger` the caller passed to `SetLogger` (nil → `slog.Default()`, looked up on every call). Do **not** call `slog.SetDefault` or `slog.Info` etc. directly from library code, and do not add a package-specific level type or option — callers control level and output only with standard slog types. ⚠️ **Only `cmd/shinte-engine/internal/log` may import `wenteasy/log`**; the library packages (`shogi`, `search`) must not depend on it (check with `go list -deps . ./search`). That package writes one file per day shared by every running process (append-only, each line in a single write, tagged with `pid`), keeps 14 days, and falls back to stderr at `Info` if the file cannot be opened. The one exception is `Start*`: it is the entry point an engine executable's `main` hands the whole process to, so it points the default logger at the log file (and restores it on return); embedders (e.g. `ikkyoku/usi/local.go`) use `NewUSI` + `SetLogger` instead. ⚠️ **Never log to stdout** — `Start` speaks USI over stdin/stdout, and anything else on stdout is read by the GUI as an engine reply. **Levels:** the USI traffic (`USER>` / `USER<` / `Ans:`) is `Debug` — embedders run at Info and must not be flooded; `Info` is only lifecycle (`usi start`), an ignored unknown command is `Warn`, failures are `Error`. `Start` therefore defaults to `Debug` so an engine executable's log file still records the traffic.

## Architecture

`engine/` itself is one package, `shogi`; `search/` is the only library subpackage, and `cmd/shinte-engine` (the shipped engine) and `cmd/usi-match` (development tool) the executables built by `go build ./...`.

**Board model**: `Board` (board.go) holds `turn`, move number, `camps [2]*CampBoard` (index 0 = black `b` via `TurnType.Index()`), the Zobrist `hash`, and position `history` plus parallel `checkHistory` (whether each move gave check) for repetition / perpetual-check detection. `CampBoard` (board_camp.go) holds one side's 14 per-piece-type `BitBoard`s plus an aggregate `board`, the hand (`has Pieces`), and a mutual `enemy` pointer. `BitBoard` (board_bit.go) packs 81 squares into `[2]uint64`, linear `sq = (y-1)*9 + (x-1)`; iterate with `forEach` (TrailingZeros64).

**Move generation** (attack.go, legal.go, board_camp.go): precomputed attack tables built in `init()` — `attackTable` masks for non-sliders, `rayTable` nearest-first ray lists for sliders — with single entry point `attacks(turn, t, sq, occ)`. `Board.Candidate()` returns fully legal moves: pseudo-legal generation, then pin-based legality (`legalInfo` in legal.go computes the enemy danger map with the king removed from occupancy, checkers via reverse lookup, pin lines, and block squares once per position — no per-move board copy). Uchifuzume (pawn-drop mate) is the one case still verified by applying the move. The old copy-based filter survives as `legalCandidateSlow`, used as the reference in the random-playout differential test.

**Applying moves**: two tiers. `Action()`/`Copy()` are the USI/game path; `DoMove`/`UndoMove` (make/unmake) are the search/perft path. Both update hash (incremental Zobrist XOR) and history the same way: `Action()` is a `DoMove` that is never undone. Every `DoMove` in search must be paired with an `UndoMove` on all return paths. `Move(a)` is the validated API for untrusted input (checks membership in `Candidate()`).

**Rules**: `IsCheck`, repetition (`Repetition()` — draw on 4-fold, perpetual-check loss, in repetition.go), 入玉宣言 27-point rule (`CanDeclareWin()`, declare.go), nifu / forced promotion / uchifuzume inside generation. Zobrist tables in zobrist.go (fixed seed); `computeHash()` full recompute must stay consistent with the incremental XOR in `DoMove` (which `Action()` uses too) — the random-playout tests in zobrist_test.go enforce this.

**Search** (`search/`): `Best`/`BestContext` — iterative-deepening negamax with alpha-beta, quiescence at depth 0 (captures only, full 1-ply extension when in check, 8-ply cap; quiesce.go), move ordering ttBest > captures (value desc) > killers > history (search.go), material + PST evaluation (eval.go, black-oriented tables mirrored via `80-sq`), mate scores as `MateScore-ply`. Transposition table (tt.go) is lock-free xor-verify (`data`/`check=key^data` via atomics, moves packed into 20 bits and rebuilt through `NewAction`). `Options.TT` allocates a 16 MB table per search; pass `Options.Table` (`NewTable(mb)`, `Clear`) to keep one across searches. Nothing is stored once ctx is canceled, so a cut-off search leaves no partial values behind. `Options.Nodes` cancels the ctx synchronously when the limit is reached (`nodeLimit`), so everything after that is the ordinary cancel path; a sequential search never visits more than the limit and is fully deterministic (`TestNodesIsDeterministic`), a parallel one checks the sum of all workers now and then and may overrun slightly. `Options.Parallel` runs Lazy SMP: workers share the TT, each with own board copy and killer/history; worker 0 is authoritative and staggered depths diversify the rest. Each `searcher` counts its own nodes; `Info.Nodes` is the sum over all workers (`totalNodes`), `SelDepth` is worker 0's. `Info.PV` is rebuilt from the TT each time the root finds a new best move, not at the end of the depth — the rest of the root moves overwrite the entries (`principalVariation`): only `ttExact` entries, every move checked against `Candidate()`, so it may be shorter than the depth; without a TT it is the best move only. `Options.MultiPV` ≥ 2 makes `searchDepth` (the one place that searches a depth, used by the sequential loop and every SMP worker) repeat the root search with the moves already picked excluded, **each with a full window** — alpha-beta gives only bounds for non-best moves, so never harvest the top N from a single root search (`TestMultiPVMatchesIndependentSearch` guards this). `Info` is then called once per line per depth with `MultiPV` = rank (0 when a single line is asked for). In a cut-off depth only finished lines count from the 2nd on, and the gaps are filled from the previous depth (`fillLines`), so lines may differ in `Depth`. With 0 or 1 the result must stay identical to a plain search (`TestSingleLineIsUnchanged`). `Mate()` (mate.go) is AND-OR mate search used by `go mate`: `found=false` with a nil error means proven no mate; hitting `maxDepth` with checks left unexplored is `ErrMateDepth` (answered as `checkmate timeout`).

**USI layer** (usi.go, shogi.go, engine.go): scanner goroutine + sender-channel select loop. `go` runs asynchronously so `stop` can cancel via context; `go infinite` has no limit and wins over everything else, then `go movetime` is used as is and wins over the clocks, otherwise time budgeting from `btime/wtime/byoyomi/binc/winc` (own/40 + (byoyomi + inc)×0.8, at least 1 ms because 0 means no limit); `info depth/seldepth/multipv/score cp|mate/nodes/time/nps/hashfull/pv` lines flow through the sender channel. `score mate` is sent when `Info.Mate` is non-zero (positive = side to move wins); an engine that copies `search.Info` into `shogi.Info` must copy `Mate`, `SelDepth`, `MultiPV` and `HashFull` too (zero `seldepth`/`multipv`/`hashfull` are omitted). `time`/`nps` are measured in the USI layer from the start of the search (not counting the wait for the previous one), so `Info.Nodes` must be the running total, not per depth. A new `go` / `go mate` cancels the previous search and waits for its reply **in the search goroutine, never in the command reader** (`startSearch`), so searches never overlap, replies come one per `go` in order, and `stop` / `quit` keep working. `go` always answers: an error or nil action from the engine becomes `bestmove resign`. `go infinite` holds the answer (resign included) until its ctx is canceled — `stop`, the next `go` or `quit` — even if the engine finished earlier; `info` is not held. The engine can tell it from a `go` without any limit by `Infinite(ctx)`, and a game (`isGameGo`) from analysis by `InGame(ctx)`. `go depth` / `go nodes` reach it through `GoLimits(ctx)`; the USI layer cannot enforce them, the engine must. They combine with time limits and `stop` (whichever comes first) and do not make the `go` a game. A `go` with clocks (`isGameGo`: no `infinite`/`movetime`/`ponder`) in a position where `CanDeclareWin()` holds answers `bestmove win` without calling the engine; any other `go` is analysis and never declares (so `ikkyoku`, which always sends `go infinite`, never gets `win`). Every search ctx is a child of `usi.ctx`, which `Start` cancels on return; send replies only through `usi.send`, never directly to the channel (nobody receives after `Start` returns — embedders like `ikkyoku` would leak goroutines). A blank line is skipped, and so is an unknown command (`ponderhit` included; logged as `Warn`) — it must not end the engine, but a bad `go` / `position` still does; end of input returns `io.EOF`. Command lines are tokenized with `strings.Fields` — do not revert to `strings.Split` (trailing-whitespace input used to panic the engine).

**Coordinates**: `x, y` are 1–9; USI strings are file `10-x`, rank `'a'+y-1`. Black moves in the −y direction. Uppercase SFEN letters = black.

## Tests

Test conventions worth preserving:
- **perft** (perft_test.go): depths 1–4 must stay 30 / 900 / 25470 / 719731. This is the primary correctness gate for anything touching move generation or make/unmake; never adjust the expected values.
- **Golden tests** (can_golden_test.go + golden_values_test.go): pseudo-legal candidate sets for 5 fixed positions, asserted against `ExportBoardPseudoCandidate`.
- **Differential tests**: random playouts with fixed seeds comparing fast vs. reference implementations (legal_diff_test.go: fast vs. `legalCandidateSlow`; zobrist_test.go: incremental vs. `computeHash`). Extend this pattern when adding an optimized path beside a simple one.
- Private functions are exposed to `shogi_test` via export_test.go — add exports there rather than widening visibility.
- Benchmark functions keep a comment trail of historical numbers; append new results rather than replacing old ones.

## Status (2026-07 rebuild)

Implemented: bitboard move generation with precomputed attacks; fully legal `Candidate()` (check evasion, pins, uchifuzume); repetition + perpetual check; 27-point declaration; make/unmake with incremental Zobrist; alpha-beta + quiescence + killers/history + PST; lock-free shared TT + Lazy SMP; USI info/stop/time management/setoption/`go mate`; validated `Move()` for untrusted input.

Known gaps / future work: 無駄合い (useless interposition) not pruned in mate search; PST values are hand-rolled and untuned; no ponder support; no SFEN serialization of `Board`; `setMoveInfo` clears the source square before promotion validation (harmless today: `position … moves` goes through `Action()` → `DoMove` unvalidated, but `NewBoard` discards the board on failure — relevant if anything keeps using a `Board` after a failed `Action()` / `DoMove`).
