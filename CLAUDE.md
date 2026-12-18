# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

`sec` is a terminal CLI for querying Chinese (A-share, HK) and US stock/financial market data, rendering results as tables and in-terminal candlestick (K-line) charts. Data is scraped from Chinese financial websites (Sina, East Money, CNINFO). Go module: `github.com/alwqx/sec`.

All user-facing output (table headers, error messages, dividend descriptions) is in **Chinese by design**. Code comments and docs are Chinese.

## Common Commands

```bash
# Build (produces `main` binary in repo root)
go build

# Run directly
go run .

# Run all tests
go test -v ./...

# Run tests for a single package
go test -v ./provider/sina/...

# Run a single test
go test -v -run TestName ./render/

# Format / vet
gofmt -w .
go vet ./...
staticcheck ./...   # optional, not in CI

# Smoke-test a command (network required)
go run . bond
go run . ipo list

# Live smoke test of every command against real upstreams (network required, run by hand, not in CI)
go build -o sec . && scripts/live-smoke.sh ./sec

# Run the CI checks locally before pushing (on macOS also builds the cgo Desktop binary; --vuln adds govulncheck)
scripts/ci-local.sh
```

CI runs `gofmt`, `go vet`, `go test -v ./...` and `govulncheck` on Linux on every push, which includes `./desktop`: only its webview entry point `desktop/main.go` is limited to Windows, macOS and Linux with the `webkitgtk` build tag (`desktop/main_other.go` stands in elsewhere, including Linux CI), and the `desktop/platform_<os>.go` runtime checks use file-name suffixes, so keep new Desktop code free of build tags. Build the Linux window with `bash desktop/build-linux.sh <out>` (needs GTK3 and WebKitGTK dev packages); the `Desktop Linux` workflow builds it on Ubuntu 24.04 when the entry point, `desktop/platform_linux.go`, `desktop/build-linux.sh`, `go.mod` or `go.sum` change. A Linux job builds and tests the Desktop frontend. The `Desktop macOS` workflow vets, tests and builds `./desktop` with cgo on macOS only when `desktop/main.go`, `desktop/platform_darwin.go`, `go.mod` or `go.sum` change. The `Desktop Windows` workflow does the same on Windows whenever any Go file under `desktop/` (tests included), `config/`, `release/`, the Windows resources, `desktop/build-windows.sh`, `go.mod` or `go.sum` change, because Windows differs from Linux in home directories (`USERPROFILE`) and file identity. Both also run weekly and on manual dispatch. Tests that redirect the home directory must set `USERPROFILE` as well as `HOME` (Desktop tests use `isolateHome`). Release builds (linux/windows/darwin × amd64/arm64) trigger on GitHub Release creation via ldflags-injected version.

## Architecture

Layered design, one package per concern:

- **`cmd/`** — Cobra command handlers. Each feature exposes a `NewXxxCLI()` constructor; all are registered in `cmd/cmd.go` `NewCLI()`. New commands are added here.
- **`provider/`** — Data fetching & parsing, one subpackage per upstream API:
  - `sina/` — search, quote, profile, dividends, corporate info. Handles GBK/GB18030 decoding. Quote parsing differs for A-share / HK / US (fixed-width comma-delimited formats).
  - `eastmoney/` — OHLCV kline history, IPO calendar, financial reports (balancesheet). Wraps East Money push2/push2his JSON APIs.
  - `cninfo/` — CNINFO disclosure platform (巨潮资讯网): announcements, IPO prospectus PDF. Caches JSON + stock-list under `~/.sec/cache/`.
  - `bond/`, `metal/` — US Treasury yields, precious metals.
- **`render/`** — Pure terminal candlestick chart (`candlestick.go`): ANSI-colored OHLCV with volume subgraph, half-block resolution, optional overlay lines.
- **`types/`** — Shared domain types: `SecurityType`, exchange constants (sse/szse/bse/hk/ny/nasdaq), `InfoOptions`.
- **`utils/`** — Shared: `MakeRequest` (HTTP + User-Agent + timeout), `ParseBeginEnd` (--begin/--end flags), `SecDir` (~/.sec/...), `HumanByte`/`HumanNum`, time layouts, `WriteJson`.
- **`desktop/`** — Desktop entry (`desktop/main.go`, system WebView). The workbench backend (HTTP JSON API, auth, SPA) lives in `desktop/app` and the embedded React build in `desktop/ui`; both are shared with `sec web` (`cmd/web`), so Desktop and the browser workbench stay identical.
- **`version/`** — Build-time linker-injected `Version`, `BuildTime`, `GitCommit`. `Version` also feeds the HTTP User-Agent via `utils.UserAgent()`.

## Key Conventions

- **Context propagation**: provider funcs take `context.Context` and use `slog.DebugContext`/`slog.ErrorContext` for structured logging.
- **Output**: commands write to `cmd.OutOrStdout()` / `io.Writer`, not direct `fmt.Print`.
- **Testing**: `testify/require` for assertions; `gock` for HTTP mocking. Live/integration tests are guarded with `t.Skip("仅用于开发调试")`.
- **No Makefile / linter config committed** — formatting is standard `gofmt`; `staticcheck` is recommended but not enforced in CI.
- **Data bugs** most often live in per-market string parsing (A vs HK vs US formats differ in `provider/sina/quote.go`).

## Git Workflow

提交代码到远端仓库时，必须通过「创建分支 → commit → 创建 PR」的流程，**禁止直接 push 到 main**。流程：

1. 从 `main` 创建功能分支（如 `feat/xxx`、`fix/xxx`）
2. 在分支上 commit 代码
3. Push 分支到远端，通过 `gh pr create` 创建 PR
4. 等待 review 后合入 main

### 一个功能一个 PR

开发功能时一次尽可能只实现一个功能，commit 和 PR 保持事务性、功能性，控制每次的代码量，方便 review：

- 一个 PR 只包含一个功能，以及它需要的测试、文档和 CHANGELOG 条目；开发中发现的无关问题记下来另提 PR，不混入当前 PR。
- 功能太复杂或涉及的点比较多时，先拆分成多个小功能，列出拆分方案和顺序，再逐个实现、逐个提 PR。
- 一次请求包含多项功能时，也按项分别实现、分别提 PR。

## CHANGELOG

每次创建 PR 时，必须将本次改动汇总到 `CHANGELOG.md` 中。格式遵循现有约定：以 `### vX.Y.Z` 版本标题开头，下接编号列表，用英文逐条描述变更（新功能、修复、重构等），与现有英文条目风格保持一致；早期中文条目保留原样，不要求回译。

## Adding a New Command

1. Create a package under `cmd/` exporting `NewXxxCLI() *cobra.Command`.
2. Implement data fetching in `provider/<source>/` if it needs a new upstream API.
3. Register the command in `cmd/cmd.go` `NewCLI()`.
4. Add a design doc under `docs/` if behavior is non-trivial.
