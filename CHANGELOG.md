## sec change log

### v0.4.18

1. Add the pure-local telemetry foundation (`telemetry/`, zero network requests): store opt-in consent and a random UUID v4 `install_id` independently in `~/.sec/telemetry/state.json` (never touching `~/.sec/config.json`, protected by `watchlist.FileLock` and `watchlist.AtomicWrite`) with strict Fail-Closed semantics on missing, corrupted, duplicate/case-variant, invalid, or lock-timed-out state; enforce environment variable disable precedence (`DO_NOT_TRACK` > `SEC_TELEMETRY` > `CI` > state file); validate all events against strict explicit allowlists synced with registered CLI commands, MCP tools, and Desktop/Web `/api/v1/*` routes (7 allowed events, 64-byte string cap, package-owned `app_version`/`os`/`arch`, and `ClassifyError` mapping errors to 9 fixed enums without leaking raw error text); and buffer events in a file-locked bounded local queue (`~/.sec/telemetry/queue.jsonl`, short record lock timeout, post-lock enabled re-check, strict read/write re-validation, FIFO pruning to 500 events / 1 MiB, and 7-day TTL filtering). Add `sec config telemetry status|on|off` (surfacing `queue_error` when queue inspection fails and adding a summary line in `sec config` without changing `sec config --json`), `sec telemetry inspect|reset-id|clear`, privacy documentation in `docs/telemetry.md`, and unit/concurrency/whitelist-sync tests.
2. Enhance local `scripts/live-smoke.sh` (backward-compatible with manual `scripts/live-smoke.sh ./sec`, without adding scheduled GitHub CI runs): organize all 104 commands into 5 groups (`equity-cn-hk`, `equity-us`, `rates-commodity-fx`, `macro-us`, `macro-cn`), add optional `SMOKE_GROUPS` filtering, `SMOKE_ADVISORY_GROUPS`, `SMOKE_CMD_TIMEOUT`, `SMOKE_RETRY_DELAY`, `SMOKE_TOTAL_TIMEOUT` (tracking blocking vs. advisory timeouts/skips separately), and `SEC_EDGAR_EMAIL` configuration inside the isolated temporary `HOME/.sec`; detect `timeout`/`gtimeout` (for macOS Homebrew coreutils) and fall back from `jq` to `python3` for `--json` validation; extract and truncate stderr safely by Unicode characters in Python (`errors="replace"`, wrapping errors in Markdown code spans) while generating `results.tsv`, grouped `summary.md`, structured `summary.json`, and clean per-run `failed-logs/`; and add offline mock-binary end-to-end tests in `scripts/live_smoke_test.go`.
3. Connect the local telemetry queue to `https://telemetry.alwq.xyz/v1/events` with a zero-blocking background uploader: add the link-time `telemetry.Endpoint` (empty by default) and hard-skip uploads when it is empty, when `version.Version` is empty or `dev`, or when telemetry is disabled; add `Flush` with a non-blocking `TryLock` send lock, batches of at most 50 events / 60 KB, a 3s request timeout without retries, atomic removal of sent events by `event_id` on `2xx`, queue retention on network errors, timeouts, and `5xx`, dropping of permanently rejected (`400`/`413`/`422`) batches, no redirect following (3xx keeps the queue), and removal of `app_version=dev` events before sending, all silent except `slog.Debug`; trigger uploads from the CLI by spawning the hidden `sec telemetry flush` in a detached process group (Unix `Setsid`, Windows `CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS`) when 10+ events are queued or 10+ minutes have passed since the last attempt (`~/.sec/telemetry/flush.meta`), with at least 1 minute between attempts and no spawn after `sec upgrade`; make `sec telemetry reset-id` clear the pending queue under the queue lock before writing the new `install_id` so old events never go out under it. Record `cli_command` events in `main.go` via `ExecuteContextC` (command path only, duration, `ok`, classified `error_kind`, `is_tty`, `has_json`/`has_explain`/`has_backtest`; excluding `web`, `mcp`, and `telemetry`) and `mcp_tool` events in `sec mcp` (with in-process background flushing and no stdout output). Inject the endpoint into the CLI, macOS Desktop, and Windows Desktop release builds from the `SEC_TELEMETRY_ENDPOINT` repository variable (defaulting to the confirmed endpoint), verify the Desktop binaries with `go version -m`, and guard all three build definitions with a CI test; document the upload flow and protocol in `docs/telemetry.md`.
4. Complete Desktop and `sec web` telemetry (opt-in, default off): add authenticated `GET/PUT /api/v1/telemetry/settings` (sharing `~/.sec/telemetry/state.json` with the CLI, with env-override reasons and no local paths) and `POST /api/v1/telemetry/reset-id`; add `POST /api/v1/telemetry` for frontend events with same-origin checks, a 4 KiB body limit, and a strict whitelist (`page_view`, `ui_action`, `ui_error` boundary names only, rejecting `message`/`stack` and unknown fields with `400` before queuing) while Go fills `surface` (`desktop` or `web`), version, OS, and arch; record `/api/v1/*` latency and status class through middleware that reads only `r.Pattern` (never `r.URL.Path` or query parameters) and skips `quotes`, `version`, and telemetry endpoints; write events through a bounded in-memory queue and background goroutine with in-process threshold/10-minute flushing; record `app_launch` on startup and flush for up to 1.5s after the Desktop window closes, before `secRestartForUpdate` relaunches, and on `sec web` shutdown. In `desktop/ui`, add a "使用统计与性能改进" Settings panel (toggle greyed out under env overrides, install ID reset with confirmation, collected / never-collected lists) and a dependency-free `telemetry.ts` sending page views for 10 pages and 8 research tabs, first-interactive `render_ms`, and `ErrorBoundary` names only when enabled, failing silently. Add the `company` research tab and the four telemetry routes to the telemetry whitelists, with Go and frontend unit tests and updates to `docs/telemetry.md`, `docs/desktop.md`, and `docs/web.md`.
5. Switch telemetry collection to enabled by default (opt-out) while keeping every privacy guard: when `~/.sec/telemetry/state.json` does not exist and no disabling environment variable is set, `Enabled`/`Status` report telemetry as on (dropping the `state_missing` disable reason and adding `state_exists` to the status JSON and Desktop/Web settings API) without touching the disk; the first `Record` or `Flush` re-checks under the state file lock and atomically creates `{enabled: true, install_id, updated_at}`, never overwriting a concurrently written `enabled: false`. An existing but corrupted, invalid, or lock-timed-out state file still fails closed and is never repaired by recording; `DO_NOT_TRACK`, `SEC_TELEMETRY=0|false|off|no`, and `CI=1|true` still force it off; development builds still never upload; `sec telemetry reset-id` on a missing state keeps the default-on setting. On interactive terminals the CLI prints a one-time notice to stderr (never stdout, so `--json` and pipes stay clean; silent for scripts and `sec mcp`) the first time it initializes the state file; `sec config telemetry` and its subcommands, as well as any `--help` invocation, are never recorded, so checking the status or how to opt out never initializes the state file or queues an event. Update `sec config telemetry` help and status text (distinguishing default-on, enabled, manually disabled, env-disabled, and Fail-Closed states), the Desktop/`sec web` Settings panel copy, `scripts/live-smoke.sh` (now also exporting `SEC_TELEMETRY=0`), `docs/telemetry.md`, `docs/desktop.md`, `docs/web.md`, and `README.md`, isolate `HOME` for the whole `desktop/app` test package, and add tests for default-on, first-record initialization, concurrent opt-out, Fail-Closed, env overrides, and the stderr-only notice.

### v0.4.17

1. Add in-app auto-update to SEC Desktop: when "Check for updates" finds a newer release with a matching installer on macOS or Windows, the Settings "About" panel offers "自动更新到 vX", which calls the new `POST /api/v1/updates/install` endpoint to re-fetch the latest release (upgrade-only, refusing dev builds), download the official installer via the new `release.DownloadAsset` (official `releases/download/` URLs only, size and GitHub sha256 digest verified), and replace the running app in place — on macOS by mounting the DMG, copying `sec.app` next to the current bundle with `ditto`, verifying it with `codesign`, and swapping bundles by rename; on Windows by extracting `sec-desktop.exe` from the ZIP and swapping it with the running exe by rename — with rollback on failure; a "立即重启" button then relaunches the new version through the new `secRestartForUpdate` WebView binding (Windows passes `-wait-pid` so the new process waits for the old one to exit) and leftovers are cleaned up on next launch (in-progress staging files only after an update restart). The install directory is checked for writability before downloading, so read-only DMG runs are reported while writable `/Volumes/` locations still update; relaunch helpers run detached (`Setsid` on macOS, `CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS` on Windows); and the source-authenticity limits of digest-only verification with ad-hoc/unsigned builds are documented. `GET /api/v1/updates` now reports `auto_update` and `pending_restart`, `sec web` keeps directing users to `sec upgrade`, and `cmd/upgrade` reuses the shared `release.VerifyDigest`.

### v0.4.16

1. Add `DisableDiskCache` and `AppName` options to `edgar.Client` for stateless server reuse of `provider/edgar`: `DisableDiskCache` skips all `~/.sec` and local disk cache reads/writes across `loadTickers`, `CoverShares`, and `ClassEarnings` while preserving in-memory caching (with isolated memory vs. disk `tickerCache` slots), rate limiting, and context cancellation; `AppName` sets a custom `User-Agent` application prefix (falling back to `alwqx-sec/<version>` when blank and rejecting header-unsafe control characters or newlines).
2. Add gold commodities to `provider/sina` (`au` SHFE gold continuous `AU0`, `gc` COMEX gold continuous `GC`, and `xau` LBMA London spot gold `XAU`, bringing `sina.Commodities` from 8 to 11 items and exposing them in `sec commodity` and the Desktop Commodities page), add `sina.NewCommodity` for constructing custom commodities with uppercase `[A-Z0-9]+` symbol validation while keeping `Commodity.symbol` unexported and JSON output unchanged, guard `QueryCommodities` and `QueryCommodityHistoryAll` against zero-value or empty-symbol commodities, and update tests and documentation (`docs/commands.md`, `docs/desktop.md`).
3. Add `fred.Client.FedTargetRate` (`provider/fred`) to fetch, validate, and extract rate-change events from FRED's historical single federal funds target rate series `DFEDTAR` (1982-09-27 through 2008-12-15), tagged with `regime: "single_target"` to keep a strict boundary from `provider/federalreserve` target ranges (`>= 2008-12-16`), with zero-value `Client` URL fallback, `csvSnapshot` caching (`CacheDir == ""` disables disk writes), `gock` offline unit tests, and documentation in `docs/fred.md` (without changing `sec macro us target-rate`).

### v0.4.15

1. Move the Desktop/Web sidebar collapse toggle button from the page header to the right side of the `SEC` brand header inside the left sidebar, and change the collapsed state from hiding the entire sidebar to a `60px` icon rail (and a compact icon strip on `≤680px` narrow viewports) that keeps all navigation icons accessible with custom hover/focus tooltips (including the watchlist count badge) while preserving `sidebar_hidden` workspace persistence.

### v0.4.14

1. Document the v1.0 Quiet Terminal Web/Desktop design system in `docs/design-system.md` (fixed Obsidian dark and Alabaster light CSS tokens, colorblind-safe 5-series chart palette, typography and tabular-numeral scale, 4px spacing grid, grouped navigation shell, 4-tier button hierarchy, and 8-item new-page checklist) and link it from `README.md` and `docs/desktop.md`.
2. Replace the raster app icon with the pure-vector Prism Dual-Beam S logo (`desktop/assets/sec-logo.svg`), regenerate the 1024×1024 RGBA `desktop/assets/sec-logo.png` (for Windows `go-winres`) and multi-resolution macOS `desktop/assets/sec.icns`, update `desktop/assets/sec-logo.md`, switch the Desktop/Web sidebar mark in `desktop/ui/src/App.tsx` to the SVG source, and add `/favicon.svg` (`desktop/ui/public/favicon.svg` linked from `desktop/ui/index.html`).
3. Refactor the Web/Desktop global CSS design tokens (`desktop/ui/src/index.css`) and application shell (`desktop/ui/src/App.tsx`, `desktop/ui/src/navigation.ts`) to implement the v1.0 Quiet Terminal Obsidian/Alabaster theme pair: migrate all styles to semantic surface/border/text/accent/chart tokens with isolated `--warning`, `--danger`, and `--star` semantics (no longer reusing market-up red for errors or stale notices), add monospace/tabular-numeral utilities, styled scrollbars, focus rings, and reduced-motion support, upgrade the 4-tier button hierarchy and base controls (segmented controls, underline tabs, inputs, pills, sticky tables, 12px cards / 8px controls), group the 208px sidebar into 3 business sections plus a bottom-pinned Settings item with a watchlist count badge, streamline the header to 56px with a research-page security breadcrumb, verify responsive layouts across `>1100px` / `≤1000px` / `≤680px`, and add unit tests for navigation grouping and CSS token parity (`navigation.test.ts`, `designTokens.test.ts`).
4. Complete the v1.0 Quiet Terminal core page UI refinements across Watchlist, Research, AI Chat, and secondary views: upgrade the Watchlist look-through earnings card into compact per-currency summary buckets with a 5-column core KPI grid, Cobalt-highlighted portfolio PE/earnings yield, and segmented Annual/TTM toggle; refine the Watchlist toolbar (live status dot, capability-circle chips, header actions) and table (strict left/right `tabular-nums` column alignment, compact market badges, soft delta pills, checklist progress dots, and aligned logic/checklist panels); flatten the Research workbench into a seamless 256px sidebar-to-canvas split with an enhanced stock header (monospace code badge, market tag, one-click "Ask AI about this security", and gold-star Watch toggle), horizontal Hero Quote Band + 5-tile `CompanyMetrics` strip, segmented K-line toolbar with indicator legend toggles, soft OHLC readout bar, dashed gridlines, and latest-price axis badge; add KPI cards and industry percentile progress bars to `Quality` and `Valuation` peer tables; polish `AIChat` with context-tagged question cards, deterministic tool-call blocks, green numeric-verification bars, and sticky composer; align numeric columns and warning/error notices across `Macro`, `Fx`, `Metal`, `Commodity`, `IPO`, `Announcements`, `Financials`, `Strategy`, and `Settings`, with new unit tests for market/currency labels and checklist status helpers.

### v0.4.13

1. Refactor the terminal candlestick renderer (`render/`) and `sec kline` output: detect live TTY width via `golang.org/x/term` (with a new `-W`/`--width` flag), snap the right Y-axis snugly to the plotted candles instead of leaving empty gaps across wide terminals, add nice round Y-axis price ticks with subtle dotted horizontal gridlines and a bold latest-close highlight, and size Y-axis labels across both minimum and maximum prices so negative forward-adjusted prices are not truncated.
2. Render 2x vertical sub-row box-drawing candlesticks (`┃`/`│`/`╿`/`╽`/`╹`/`╻`/`╵`/`╷` and wick-aware doji `┼`/`┴`/`┬`/`─`) by default in Chinese red-up/green-down colors consistent with the rest of `sec`, fix `--half-block` (`█`/`▀`/`▄`) body/wick transitions, upgrade the volume subgraph to color-coded 8x-resolution eighth-blocks (`▁`–`█`) with an aligned volume scale (using per-bar average volume `均量` when downsampled so incomplete trailing groups stay proportional), add a summary header (wrapping cleanly on 80-column terminals), fix left-edge X-axis date clipping with `┬` ticks and multi-year `YYYY/MM` formatting, and keep `--ma`/`--boll` overlays scaled, interpolated, and aligned across downsampling and `--paging` (showing the latest candles).
3. Add `sec macro cn rail-freight` (铁路货运量) and `sec macro cn power-generation` (发电量, above-designated-size industry), two Keqiang Index inputs from the NBS release database: monthly value, YoY, year-to-date value and YTD growth with `--json` and `--standard-json` (`cn.rail-freight.*`, `cn.power-generation.*`, units `tonnes_10000` and `kWh_100_million`, NBS attribution). Catalogs and series are found by name; months NBS publishes as a combined January–February release stay empty with a note and are never interpolated or split from cumulative values. Both appear in the macro catalog (growth, `EarliestBegin` 200501 and 199702), Desktop and the AI/MCP macro tools, with staleness and publication policies and recorded fixtures.
4. Add `provider/nea` and `sec macro cn electricity-consumption` (全社会用电量, the original electricity input of the Keqiang Index) from National Energy Administration (NEA) monthly press releases: discovers release articles via NEA's official channel list pages and strictly parses monthly total/YoY, year-to-date total/YoY, and optional primary/secondary/tertiary industry and residential breakdowns (`--sectors`), failing loudly on unexpected sentence patterns, missing fields, or sector sum mismatches. Supports `--json`, `--standard-json` (`cn.electricity-consumption.*`, unit `kWh_100_million`, NEA attribution, staleness and publication policies), 6-hour validated disk caching (`~/.sec/cache/nea/`), macro catalog registration (growth, `EarliestBegin` 201111, documenting archive limits and known list-page gaps), Desktop and AI/MCP macro tools, recorded HTML fixtures, and `docs/nea.md`.
5. Add `sec macro cn keqiang`, a composite Keqiang Index view: medium- and long-term loan balance YoY (household + enterprise medium/long-term loans read directly from PBC yearly RMB credit balance tables via `pbc.RMBLoanBalances` without fetching monthly financial reports, computed against the same month a year earlier rather than the PBC-reported YoY, and skipping an unpublished current-year balance table in early year when the prior year's directory link is present), electricity YoY (all-society consumption from NEA by default, `--power-proxy generation` for NBS power generation) and rail freight YoY, combined with the common market weights 40% / 25% / 35%, which are labeled as a market convention rather than an official definition in the table, `--json` and `--standard-json` (`cn.keqiang.*`, with formula, methodology, `series_id`-tagged inputs and baseline). Each component YoY is shown next to the composite; months with any missing component (January, combined January–February releases, December annual-only electricity releases) return an empty composite with a note and are never interpolated. Deterministic calculation lives in the new `keqiang` package with tests; the indicator is registered in the macro catalog (growth, `EarliestBegin` 202101, since loan balances start at `pbc.LoansEarliestMonth` 202001), Desktop and the AI/MCP macro tools, with proxy-aware staleness and publication policies.

### v0.4.12

1. Add an optional `shares` field to `~/.sec/watchlist.json` items (fractional shares allowed, backward-compatible with existing files; indexes cannot hold shares), with `watchlist.Patch.Shares` / `ClearShares` applied under the existing file lock. Items without shares stay watch-only.
2. Add `sec watch position` to list, set (`sec watch position <code> <shares>`) or clear (`--clear`) the current number of shares held, with `--json`. Shares are a user-maintained snapshot: there is no trade ledger, cost basis, automatic split adjustment or tax estimate.
3. Add `sec watch earnings` (`--tag`, `--period annual|ttm`, `--currency CNY|USD|HKD`, `--json`) for look-through earnings (Buffett's 1990 and 1991 letters): ownership = shares held ÷ current total shares, times company-level net profit attributable to shareholders (latest annual report or TTM) and owner earnings (latest fiscal year and 3-year average), split into pre-tax cash dividends and retained earnings for the same fiscal year in annual mode. Losses and negative retained earnings are kept as negatives. Each row lists its fiscal year and report end; subtotals are per currency with total, net-profit-covered and owner-earnings-covered market value and coverage, and portfolio PE and yields use only the covered market value. Funds, foreign US issuers/ADS, Shanghai and Shenzhen B shares, Hong Kong RMB counters and Hong Kong owner earnings are null with the reason, and their market value goes to their actual quote currency. Rejected or terminated A-share dividend plans are ignored, and a Hong Kong fiscal year with a declared dividend whose HKD amount is not yet set leaves dividends and retained earnings null. Holdings with financials but no price are excluded from the subtotals and flagged (`no_price`). `--currency` converts the subtotals with FRED H.10 USD/CNY and USD/HKD noon buying rates from one observation date and reports the rates, formulas, source and date; when every holding is already in the target currency no rates are read and `total.fx` is null.
4. Add the `lookthrough` package (aggregation, currency conversion and loading with at most 4 holdings fetched at a time) and `valuation.AnalyzeBasics` / `AnalyzeBasicsUS` / `AnalyzeBasicsHK`. A shares use a light path that reads only the latest few trading days of valuation (new `eastmoney.GetLatestValuation`), performance reports, dividend plans and 3 annual cash flow statements, skipping peer valuations and the 10-year valuation history; US and Hong Kong stocks reuse their valuation analyzers, which make no peer requests.
5. Add `end` (report period end, the actual SEC fiscal year end for US stocks) to `sec valuation --json` `annuals` and `profit_ttm_end` (the latest report period behind `profit_ttm`).
6. Document holdings and look-through earnings in `docs/watch.md` and update the README, command and JSON docs.
7. Add a 持仓股数 (shares held) column to the Desktop and `sec web` watchlist: edit inline or leave empty to clear (indexes excluded). `POST /api/v1/watchlist` `update` accepts `shares` and `clear_shares`, sharing the same validation and file lock as `sec watch position`, so changes made in either place show up in the other.
8. Add `GET /api/v1/watchlist/lookthrough` (`period`, `currency`, `tag`), returning the same report as `sec watch earnings --json`; it returns an empty report without upstream requests when no holding has shares, and US holdings reuse the Desktop SEC XBRL cache. Each holding's fetch is capped at 45 seconds within the 60-second request, so one slow holding is reported in its row instead of failing the whole summary with 504.
9. Show a portfolio look-through earnings summary at the top of the Desktop watchlist when at least one holding has shares: per-currency market value, attributable net profit, owner earnings, dividends and retained earnings, coverage, portfolio PE, earnings and owner yields and payout ratio, with an annual/TTM switch, uncovered holdings and the notes. While it recalculates after a change, the previous figures are dimmed and labelled as stale. All figures come from the Go backend; watch-only users see no change.
10. Add the read-only `get_portfolio_lookthrough` tool to `sec ask`, `sec mcp` and Desktop AI chat (`period`, `currency`, `tag`), with compact output (amounts rounded to 2 decimals, at most 30 rows) checked by the existing answer number verification. Each holding's fetch is capped at 25 seconds and leaves 4 seconds of the tool call, so a slow holding only gets a reason in its row. The docs note that this tool sends personal holdings (shares, market value, attributable earnings) to the configured model provider or MCP client.
11. Add `lookthrough.NewFetcher` (reuses a caller's SEC XBRL cache), `lookthrough.BoundedFetch` (per-holding time limit) and `lookthrough.HasUS`, and document the Desktop, AI and MCP access in `docs/watch.md`, `docs/desktop.md`, `docs/ai.md`, `docs/mcp.md` and `skills/sec`.

### v0.4.11

1. Add `sec quality <code>` (with `--json`) for A shares and US domestic stocks: 10-year ROE with ROA, equity multiplier and debt ratio to show leverage, gross and net margin stability (cost-to-income ratio for financial companies), cumulative operating cash flow to net profit, deducted to parent net profit (A shares), capex to net profit and interest-bearing debt to net profit, each with yearly values, summary statistics and factual rule text such as "9 of 10 years ROE > 15%".
2. Add the retained-earnings test to `sec quality`: market value added per unit of retained earnings (net profit minus cash dividends) and incremental ROE, stating the years, base year and price dates; missing or inapplicable values are null with a reason, and Hong Kong stocks and foreign US issuers are reported as unsupported.
3. Count A-share cash dividends by fiscal year from East Money plans and add ex-dates only Sina has (special dividends East Money misses), and compute A-share market caps from unadjusted month-end closes and share capital checked against the par value.
4. Leave the latest fiscal year's dividends and retained earnings null, and end the retained-earnings test at the year before, when its A-share dividend plan is still only a proposal or has not been disclosed before the April 30 annual-report deadline.
5. Treat US banks, credit companies, brokers and insurers (SIC 6000–6499) as financial companies in `sec quality`, and explain that US years without a dividend tag are counted as zero and may hide an unmapped tag.
6. Add the `quality` package shared by the CLI, Desktop and AI tools, reusing `financials` ratios and `valuation.Candidates`, and export `valuation.ForeignReason` for the foreign-issuer check.
7. Add a 质量 tab to the Desktop and `sec web` research page backed by `GET /api/v1/quality`.
8. Add the read-only `get_quality` tool to `sec mcp` and AI chat.
9. Document the quality panel in `docs/quality.md` and add it to the README, command, JSON, Desktop, MCP and AI docs and the live smoke test.
10. Change the default DCF cash base of `sec valuation` from TTM net profit × 70% to owner earnings (net profit attributable to shareholders + D&A − maintenance capex, with maintenance capex approximated by D&A and capped at actual capex), averaged over the last 3 annual reports. This changes existing DCF output; `--dcf-base profit` keeps the old base and `--dcf-base fcf` uses operating cash flow − all capex. The yearly net profit, D&A, capex, operating cash flow, owner earnings and FCF are listed for checking against the cash flow statement; DCF is marked not applicable with the reason when the base is negative or an item is missing.
11. Add `--wacc treasury` to discount at the current 10-year government bond yield (ChinaBond for A shares, US Treasury for US stocks), showing the rate and its date; it falls back to the fixed 8% when the yield is unavailable, automatically lowers an unspecified default terminal growth rate to stay at least 1 point below the yield (rounded down to 0.1%, recorded in `terminal_growth_source`) when the yield is between 1% and 4%, and marks DCF not applicable when the yield is below 1% or an explicit terminal growth rate is within 1 point of the yield.
12. Add a reverse DCF that solves the 5-year growth rate implied by the current price with the same base, terminal growth and discount rate, and explains when there is no solution between −50% and 100%.
13. Show the cash base, its period, the discount rate source and the implied growth in the Desktop and `sec web` valuation DCF section, with selectors for the cash base and the discount rate source.
14. Add `dcf_base` and `wacc_source` to the `get_valuation` AI/MCP tool and pass them from `sec valuation --explain` and Desktop; the tool result now includes the cash base, its period, the rate source and the implied growth, and the valuation explanation cache version is bumped to `valuation-explain-v2`.
15. Read D&A for US stocks from the SEC XBRL cash flow statement (new `depreciation` line, also shown in US financial statements).
16. Hong Kong stocks keep only the `profit` cash base and the fixed discount rate for now: unspecified cash base automatically falls back to `profit` with a note in `base_period` and `note`, while explicit `owner` or `fcf` marks DCF not applicable and explains why.
17. Add share count changes and buybacks to `sec quality` (`shares` in `--json`): yearly share counts adjusted for later splits (US, detected from unadjusted prices and checked against 10-K cover shares) and bonus/capitalization shares (A shares, from implemented East Money plans), year-over-year change with dilution and shrink years, and the 10-year compound change.
18. Show yearly buyback amounts and average buyback prices next to that year's year-end PE and PB percentile within the panel: US amounts come from the cash flow statement and repurchased shares from the first-filed 10-K value (new `edgar.Facts.AnnualRepurchasedShares`); A-share buyback programs come from the East Money buyback report (new `eastmoney.GetBuybacks`), list all progress states with amount, shares, average price and purpose, and attribute completed, in-progress and partially executed stopped programs to their fiscal year.
19. Add the share change and buyback section to the Desktop and `sec web` 质量 tab, and document it in `docs/quality.md` and `docs/data-sources.md`.
20. Add a yield comparison to `sec valuation` (`yields` in `--json`, overview line, new `-m yield` view): earnings yield (100 ÷ PE TTM), owner earnings yield and FCF yield (latest fiscal year ÷ market cap) side by side with the latest 10-year government bond yield (ChinaBond for A shares, US Treasury for US stocks) and its date, plus the spreads in percentage points; values that cannot be computed (losses, missing yield, missing cash flow items) are null with a reason, and Hong Kong stocks are reported as unsupported. A-share valuation now always reads the annual cash flow statement and the treasury yield, whatever the DCF options.
21. Add the earnings-yield-minus-treasury spread history to `sec valuation -m yield`, aligning each trading day's PE with the same or most recent earlier bond yield (up to 10 days back) and reporting min, median, max and the current percentile; ChinaBond history is read per calendar year to reuse the long-lived cache.
22. Show the yield comparison in the Desktop and `sec web` valuation page.
23. Add `sec macro cn market-cap-gdp`: monthly total market value of SSE and SZSE stocks at the last trading day of each month divided by the sum of the latest four published quarters of nominal GDP, from 2008-01. A quarter's GDP is treated as published on the 25th of the month after the quarter ends, so each month only uses GDP that was already public at its close; BSE is not included because its website requires a JavaScript cookie check, and 2021-12 is missing because neither SSE endpoint has it. Exchange data is fetched up to four months at a time; confirmed-missing months are cached for 24 hours. The standard export notes that CN windows and publication dates follow a convention and are not point-in-time.
24. Add `sec macro us market-cap-gdp`: quarterly Z.1 market value of nonfinancial corporate equities (FRED `NCBEILQ027S`) divided by the average of the last four quarters of seasonally adjusted annualized nominal GDP, from 1947Q4. Publication dates are unknown because FRED CSVs carry none.
25. Both commands support `--json` (numerator and denominator periods and publication dates kept separately), `--standard-json` with three series (market cap, trailing four-quarter GDP, ratio) and `--summary`, `--refresh` and `--no-cache`; missing inputs leave the ratio null with the reason instead of using one exchange or a partial GDP window. They appear under a new 股票市场 category in the Desktop and `sec web` macro page, the macro overview and `get_macro_series`.
26. Add the `cnexchange` provider for SSE and SZSE month-end stock market value (with retries for empty SSE responses and long-lived per-month cache), `nbs.Client.NominalGDP` for quarterly nominal GDP, `fred.Client.EquityGDP`, the `marketcapgdp` calculation package, and an `as_of_date` publication rule in `macrodata`.
27. Document the indicator in `docs/market-cap-gdp.md` with manual checks against the exchanges, NBS and FRED, and record the source and terms review in `docs/data-sources.md`.
28. Add industry peer quality percentile comparison to `sec quality` (`peers` and `peers_note` in `--json`, `--peers` enabled by default and `--date` for historical membership): compare ROE, gross margin, net margin and operating cash flow to net profit within Shenwan 2021 level-2 industries for A shares (excluding delisted stocks today and respecting point-in-time membership and annual-report disclosure dates on historical `--date`) and SIC-mapped GICS level-1 sectors for US domestic stocks (deduplicated by CIK and excluding foreign issuers). Report the industry scheme, data year (falling back to the prior fiscal year when fewer than 5 or less than half of peers have disclosed the latest year), sample and excluded counts, median, rank and mid-rank percentile; inapplicable or missing metrics stay null with a reason and metrics with fewer than 5 valid peers are flagged as insufficient samples. Peer cache keys are validated against path injection, the US comparison window is fixed before excluding foreign issuers so cold and warm caches compare the same companies, loss-making peers never get a cash-to-profit ratio, and a timeout while loading peers drops the comparison instead of reporting percentiles from a partial sample.
29. Add `eastmoney.GetMainFinance` (`RPT_F10_FINANCE_MAINFINADATA` annual metrics matching `sec quality` ratios), `edgar.Client.Companies` preserving SEC ticker list order deduplicated by CIK, and `quality.ComputePeers` / `quality.LoadPeers` with bounded concurrency and a 24-hour per-security disk cache under `~/.sec/cache/quality/`.
30. Add the industry peer quality percentile section to the Desktop and `sec web` 质量 tab (`GET /api/v1/quality` now loads peers by default and accepts `peers=false` and `date`), and update `docs/quality.md` and `docs/data-sources.md`.
31. Upgrade `golang.org/x/net` to v0.64.0 and require Go 1.26.12 for development and release builds to fix vulnerabilities GO-2026-7049, GO-2026-7051 and GO-2026-7052 reported by `govulncheck` in CI.
32. Extend `~/.sec/watchlist.json` with optional `note`, `thesis`, `tags`, `checklist` and `updated_at` fields (backward-compatible with legacy array and existing v1 watchlist files), with atomic per-field partial updates under the existing `gofrs/flock` file lock so concurrent CLI and Desktop edits do not overwrite each other.
33. Add a built-in 12-item business checklist template grouped into Business, Management, Financial and Market categories (`企业 / 管理 / 财务 / 市场`, referencing Warren Buffett's shareholder letters, *Owner's Manual* and *The Warren Buffett Way*) for manual user checking without auto-scoring or investment advice, and attach deterministic `sec quality` reference metrics (leaving inapplicable or missing values `null` with reasons, flagging `< 10` report years as insufficient sample size, and reporting Hong Kong stocks and foreign US issuers as unsupported).
34. Add `sec watch note`, `sec watch tag` and `sec watch check` (plus `--tag` filtering on `sec watch` and `--json` across all `sec watch` subcommands), and add tag filtering plus an interactive investment thesis, circle-of-competence tags and checklist editor (`POST /api/v1/watchlist` `action=update` and `GET /api/v1/watchlist/checklist`) to the Desktop and `sec web` watchlist page.
35. Extract the MD&A ("管理层讨论与分析 / 经营情况讨论与分析") and future outlook / operating plan subsections from CNINFO A-share annual report PDFs (`annualreport`, `sec annual-report --mda` with `--json`, cached in `~/.sec/cache/cninfo-annual/`), covering SSE/STAR, SZSE/ChiNext, BSE, bank (`第X章` with repeated running headers and decimal numbering) and pre-2021 layouts; `cninfo.ReadAnnualReport` raises the annual-report limits to 60 MiB / 1000 pages / 1.5M runes with per-page error isolation, and explains when a PDF is an annual-report summary, a scan or custom font without Unicode mappings, or lacks the section.
36. Add `sec annual-report --summary` (with `--ai` and `--json`) and `llm.AnnualReportSummarizer` to summarize only the extracted A-share annual-report MD&A section with physical PDF page citations, table-unit hints for `llm.Verify`, and shared caching in `~/.sec/cache/ai/annual-reports/`.
37. Add `sec annual-report --plan` (with `--years` and `--json`) to deterministically extract quantitative next-year operating plan targets (single values, bounds and ranges, filtering retrospective sentences, non-currency quantifiers and quoted multi-year slogans) from prior annual reports and compare them against actual annual income-statement figures from East Money; uncomputable metrics are null with a reason, short histories set `short: true` with `requested_years` and `currency`, and Hong Kong, US, index, fund, bond and B-share securities are reported as unsupported.
38. Add "管理层讨论摘要" (`POST /api/v1/ai/annual-reports/summary`) and "经营计划对照" (`GET /api/v1/annual-reports/plan`) actions to A-share annual report rows in the Desktop and `sec web` announcements panel, and document the feature in `docs/annual-report.md`.
39. Add the read-only `get_owner_earnings` AI/MCP tool for A shares and US domestic stocks: owner earnings and free cash flow for the last 3 annual reports with the underlying net profit, D&A, capex, maintenance capex and operating cash flow, their 3-year averages, earnings / owner earnings / FCF yields against the 10-year government bond yield with spreads, and the reverse DCF growth rate implied by the current price with its cash base, discount rate and terminal growth; accepts `dcf_base` (owner, fcf), `wacc_source`, `wacc` and `terminal_growth`. Hong Kong stocks return a parameter error explaining they are not supported yet.
40. Add the yield comparison (`yields`) to the `get_valuation` tool result; it is null with the reason in `notes` for Hong Kong stocks.
41. Shrink the `get_quality` tool result for AI chat and `sec mcp` (about half the size on real companies): ratios rounded to 2 decimals and multiples to 3, amounts in 100 million (亿) and share counts in 100 million shares, and raw balance-sheet items, share-count dates and factors, buyback program details and per-company peer rows dropped; share and peer notes are merged into `notes`, and a short history is stated in `notes`.
42. Add an optional `peers` parameter to `get_quality` that returns the industry quality percentile summary (ROE, gross margin, net margin and cash-to-profit median, rank and percentile) limited to 20 seconds and to the time left in the tool call minus a 2-second reserve, returning the company panel with a `peers_note` when peers are skipped or do not finish in time. The `wacc` descriptions now state that the fallback rate is still validated when `wacc_source` is `treasury`.
43. Cover the three example questions (ROE stability, owner earnings, implied growth) with a scripted `sec ask` test that runs the real tools and the number check, add them to the AI evaluation set, and update `docs/ai.md`, `docs/mcp.md`, `docs/quality.md`, `docs/valuation.md` and the `sec` skill.

### v0.4.10

1. Ship Windows amd64 Desktop as `sec-<version>-desktop-windows-amd64.zip` in releases, built on `windows-2025` with an app icon, version info and a per-monitor-v2 DPI manifest, and without a console window.
2. Check for the Microsoft Edge WebView2 runtime before opening the Desktop window on Windows and prompt to install it instead of showing a blank window.
3. Match the Windows Desktop package in the Desktop update check, keeping CLI archives excluded.
4. Add the `Desktop Windows` workflow to vet, test and build the cgo Desktop binary on Windows, triggered by any Desktop Go file, `config`, `release`, Windows resources or module changes.
5. Detect a replaced `secret.key` by comparing its contents instead of `os.SameFile`, so Desktop and `sec config ai set-key` warn about keys that can no longer be decrypted on Windows too.
6. Isolate the home directory with `USERPROFILE` as well as `HOME` in the Desktop US, filings and filing risk tests so they no longer share the real cache on Windows.
7. Refuse to start Desktop on Windows when a `WebView2Loader.dll` sits next to the executable and drop the current directory from the DLL search path.
8. Keep `*.sh` files at LF line endings via `.gitattributes`.
9. Order Desktop AI conversations by a use counter instead of `time.Now` so the least recently used one is evicted on Windows, where coarse clock ticks made timestamps tie.
10. Add `sec web` to serve the Desktop research workbench in the browser on `127.0.0.1` (default port 8686), with the same pages, API, auth and local data as Desktop.
11. Move the Desktop backend into the importable `desktop/app` package and the embedded frontend into `desktop/ui`, shared by Desktop and `sec web`.
12. Name the auth cookie `sec_token_<port>` so several `sec web` instances or other local services on other ports do not overwrite it.
13. Report `mode` (`desktop` or `web`) from `/api/v1/version`; the web workbench points updates to `sec upgrade` instead of a Desktop installer.
14. Build the frontend before the CLI release builds so release binaries embed the web workbench.
15. Hand out the workbench token only through single-use launch links, so other local processes and accounts can no longer get it by opening the page; `sec web` opens the browser through a 0600 redirect file and keeps its token in `~/.sec/web/token` for a 30-day cookie.
16. Save the sidebar state through `PUT /api/v1/workspace/sidebar` so toggling it in one tab no longer overwrites settings saved in another.
17. Run the macOS Desktop workflow's vet, tests and govulncheck on `./desktop/...` now that the backend tests live in `desktop/app`.
18. Mark the workbench token cookie `Secure` when it is served over HTTPS; loopback HTTP keeps it unset because Safari and WKWebView reject `Secure` cookies there.
19. Add the `classify` package for A-share industry classification with several schemes side by side (`classification` and `membership` tables) and as-of-date lookups that avoid look-ahead bias.
20. Download the Shenwan 2021 classification and its full per-stock history from swsresearch.com, keeping pre-2021-07-30 legacy codes apart from 2021 codes.
21. Trust an embedded GeoTrust intermediate for swsresearch.com, which does not send its chain, by adding it to a copy of the system root pool for that client only, keeping standard TLS verification on.
22. Add a minimal read-only Excel 97-2003 (BIFF8) reader in `internal/xls` for the Shenwan files, without new dependencies.
23. Fetch the CSI industry and CSRC classifications from csindex.com.cn and build their history from local snapshots, since the site only publishes current results; a security missing from one snapshot is only ended once the next snapshot confirms it.
24. Keep classification data in `~/.sec/classify/` with a 1-day (Shenwan) and 7-day (CSI) refresh, `--refresh` applied once per scheme per command, stale-data fallback on upstream errors, file locking and fsynced atomic writes.
25. Add `sec industry list`, `sec industry members` and `sec industry show` with `--scheme`, `--date` and `--json`; current Shenwan members leave out stocks missing from the latest CSI snapshot (mostly delisted) unless `--all` is given, keeping stocks that entered Shenwan after that snapshot.
26. Show Shenwan level 1–3 industries in `sec info` for A shares and add `sw_industry` to its JSON output, waiting at most 10 seconds for a data update before using local data.
27. Keep Shenwan records whose code is missing from the code table as 2021 assignments flagged `unknown_code`, instead of dropping them.
28. Document the classification data sources and their redistribution terms in `docs/data-sources.md`, and the design, commands and a valuation peers assessment in `docs/industry.md`.
29. Fetch the convertible and exchangeable bond catalog (active and delisted, public and private, SH/SZ/BJ/NQ) with underlying stocks and listing/delisting dates from East Money Data Center (`RPT_BOND_BS_INFO` and `RPT_BOND_CB_CLAUSE`), cached daily in `~/.sec/classify/cbonds.json` with stale fallback and atomic writes.
30. Map convertible and exchangeable bonds to their underlying A-share stock's industry as of the requested date in `classify`, returning explicit reasons when the underlying stock is missing, non-A-share (e.g., NEEQ `.NQ`), or unassigned on that date.
31. Support convertible and exchangeable bonds in `sec info` (showing bond metadata, underlying/target stock and Shenwan level 1–3 industry, with `--json`) and `sec industry show` (across all schemes with `--date` and `--json`), and add `--include-cb` to `sec industry members` to include active convertible/exchangeable bonds (or all with `--all`).
32. Fetch disclosed ETF stock holdings from East Money (`fundf10.eastmoney.com/FundArchivesDatas.aspx?type=jjcc`), preferring full semi-annual/annual holdings when available and falling back to latest quarterly top-10 holdings for newly listed funds.
33. Classify exchange-traded ETFs in `classify` into seven categories (`broad`, `industry`, `theme`, `cross_border`, `bond`, `commodity`, `money`) via rules plus a small manual override table, compute holdings-weighted Shenwan 2021 level-1 and level-2 exposure vectors (labeling the primary industry when normalized weight exceeds 50%, otherwise multi-industry, with report period and weight coverage), and fall back to tracking-index inference when holdings are unavailable.
34. Show ETF category labels, primary industry, and top Shenwan level-1/level-2 industry exposures in `sec info` for ETFs (with full exposure vectors under `etf` in `--json`), while tagging cross-border ETFs without A-share industry exposure.
35. Add a self-maintained static mapping in `classify` from SEC SIC codes to the 11 GICS sectors (4-digit exceptions over defaults for all 83 SIC major groups, including semiconductor equipment 3559 and laboratory analytical instruments 3826), returning `ErrUnmappedSIC` for public administration, nonclassifiable codes and blank-check companies; no MSCI/S&P constituent data is used.
36. Map Shenwan 2021 level-1 industries (with level-2/3 exceptions such as communication equipment, paper and supermarkets) and CSI level-1 industries to GICS sectors.
37. Map the 31 East Money Hong Kong `BELONG_INDUSTRY` values to GICS sectors, fetching all Hong Kong industries in bulk from `RPT_HKF10_INFO_ORGPROFILE` into `~/.sec/classify/hk.json` with a 7-day refresh.
38. Cache US SIC codes looked up from SEC EDGAR in `~/.sec/classify/us_sic.json` (90-day refresh, merged under a file lock), with ordered lookups that stop at a deadline and fall back to stale entries; tickers EDGAR does not know are cached as not found for 7 days so they no longer eat into the lookup budget.
39. Support US and Hong Kong stocks in `sec industry show` (SIC or Hong Kong industry plus GICS sector), add a GICS row for A shares, and add `-s gics` to `sec industry list` and `sec industry members` to list A shares, Hong Kong stocks and cached US stocks by GICS sector with `--market`, `--a-scheme` and `--us`.
40. Show the GICS sector in `sec info` for A shares, Hong Kong and US stocks and add `gics` to their JSON output.
41. Compute holdings-weighted GICS sector exposure for cross-border ETFs in `sec info`, mapping US, Hong Kong and A-share holdings separately and spending at most 30 seconds on uncached SEC lookups; the note states the net-asset weight of holdings that were skipped or not found.
42. Document the GICS mappings, their limits, the cross-market data sources and an assessment of US valuation peers in `docs/industry.md` and `docs/data-sources.md`.

### v0.4.9

1. Add the `ai` section of `~/.sec/config.json` for model profiles shared by the CLI and Desktop.
2. Save other settings while the `ai` section is invalid, keeping it as is, so Desktop saves no longer fail.
3. Encrypt AI API keys with AES-256-GCM and a separate `~/.sec/secret.key`, and resolve keys from env vars or the stored key.
4. Stop Desktop from writing back a stale SEC email over one changed with `sec config`.
5. Add `sec config ai list/add/edit/use/remove/enable/disable` to manage AI model profiles.
6. Add `sec config ai set-key/unset-key` to store AI API keys encrypted.
7. Add the `llm` package with Anthropic and OpenAI-compatible model clients.
8. Add `sec config ai test` to check a model profile's connection and tool calling.
9. Add a number check that flags AI answer numbers missing from tool results and advice wording.
10. Add the cached valuation explainer in `llm`, shared by the CLI and Desktop.
11. Mark the `llm` abstraction done in TODO.md, with the `--ai` flag tracked under the valuation explanation.
12. Add `sec valuation <code> --explain` with `--ai <profile>` to explain the valuation with an AI model.
13. Show the shared AI model profiles read-only in Desktop settings.
14. Add, edit, delete, set default and enable or disable AI model profiles in Desktop settings.
15. Save and clear encrypted AI API keys in Desktop settings.
16. Share connection and tool-calling probes in `llm` and add connection testing with cancellation and results to Desktop settings.
17. Add cancellable AI valuation explanations to Desktop with a temporary model-profile selector, shared caching, number checks and disclaimers.
18. Stream AI valuation explanations in Desktop and interactive CLI terminals with Anthropic and OpenAI-compatible clients, cancellation, verified final results and shared caching.
19. Require Go 1.26.11 for development and release builds to fix the standard-library vulnerability GO-2026-6859 reported by Desktop CI.
20. Extract the OpenAI streaming chunk schema into a package-level type.
21. Extract the Anthropic streaming event schema into a package-level type.
22. Add CNINFO announcement summaries with PDF page citations to the CLI and Desktop.
23. Keep the Desktop AI valuation cancel test on gock mocks so it no longer reaches the real network.
24. Track two announcement summary bugs found in live testing in TODO.md.
25. Add `scripts/ci-local.sh` to run the CI checks locally before pushing.
26. Test the Desktop package and frontend on Linux CI and run the macOS Desktop build only when its webview entry point or dependencies change.
27. Extract CNINFO PDF text by position so numbers drawn in pieces stay whole.
28. Raise the announcement summary output limit to 16000 tokens and report truncation separately.
29. Add `thinking: off` to AI model profiles to turn off reasoning, starting with the official DeepSeek API.
30. Support `thinking: off` for Qwen and Zhipu, and warn in the connection test when a model ignores it.
31. Add a thinking-off switch to the Desktop AI profile form and show the setting in the profile list.
32. Suggest turning off thinking when reasoning truncates an announcement summary, and mark the output limit TODO done.
33. Show truncation advice, such as turning off thinking, for cut-off valuation explanations.
34. Add `sec filings --summary` to summarize an 8-K by item with an AI model.
35. Show only the provider, HTTP status and error code for AI model errors, including errors in streamed replies, never the error text.
36. Share one summary pipeline between announcement and filing summaries.
37. Add an AI summary button to 8-K rows in the Desktop SEC filings list.
38. Stop flagging "目标价值" and "建仓期" as investment advice in AI summaries when the source uses those terms.
39. Share model config loading across the Desktop AI endpoints.
40. Add a 10-K reader that extracts the risk factors and MD&A sections for upcoming 10-K summaries.
41. Summarize the risk factors and MD&A of a 10-K with `sec filings --summary`.
42. Compare a 10-K's risk factors with the previous year's using `sec filings --risks`, without a model.
43. Explain the risk factor changes with an AI model using `sec filings --risks --explain`.
44. Add 10-K summaries and risk factor changes to the Desktop SEC filings list.
45. Find the MD&A of banks whose 10-K Item 7 only points to the annual report, and summarize the first 100,000 characters of long MD&As.
46. Add `sec ipo ask` to answer questions about an IPO prospectus with PDF page citations.
47. Add a question box to full prospectuses in the Desktop prospectus list.
48. Find risk factors by their heading in 10-Ks without Item numbers, such as Citigroup's, and join risk titles split across two lines.
49. Read the risk factors and MD&A from the Exhibit 13 annual report when a 10-K only refers to it, such as Wells Fargo's.
50. Add `sec ask` to answer a question with an AI model that calls sec's read-only data tools.
51. Add an AI Q&A page to Desktop that answers like `sec ask` and lists each tool call as it finishes; `sec ask` now answers in plain text.
52. Add an offline eval set for `sec ask`, run by hand against a real model with `go run ./scripts/aieval`.
53. Stop the number check from flagging advice terms in refusals that quote the question or list several terms.
54. Let Desktop AI Q&A answer follow-up questions with the last 5 turns of the conversation.
55. Run the tool calls of one AI Q&A round concurrently, up to 4 at a time.
56. Fix US revenue picking a mistagged concept, such as NIO's related-party revenue, by checking it against cost plus gross profit.
57. Put the search result whose code matches a prefixed or numeric keyword first, so `$BLK` resolves to BlackRock instead of a stock whose pinyin initials are BLK.
58. Recover from AI tool panics in the tool registry, so a tool that panics no longer crashes `sec mcp`.
59. Upgrade `github.com/gorilla/websocket` to fix vulnerability GO-2026-6278 reported by CI.
60. Recover from panics inside concurrent goroutines spawned by AI tools (`sina.ResolveAll`, `financials.Analyze`, `valuation.Analyze`, `valuation.AnalyzeUS`, `edgar.CoverShares`/`ClassEarnings`) and convert them into per-task errors so they no longer crash `sec mcp`, `sec ask`, or Desktop.
61. Preserve HTTP status codes on failed Desktop API requests and hide the retry button in `ResourceState` on 404 responses.
62. Return HTTP 504 with a dedicated timeout message instead of 502 with raw `context deadline exceeded` when Desktop US endpoints (`serveUS`) time out.
63. Add `sina.QueryAdjustFactors` to read Sina's adjustment factors for upcoming proportional price adjustment.
64. Compute proportional forward-adjusted K-lines (`eastmoney.QuoteFQTRatio`) in the `history` package from unadjusted daily bars and Sina's adjustment factors.
65. Default `get_kline_summary` to proportional adjustment (`fq=ratio`) and use it for `sec strategy --backtest`, falling back to `qfq` when it is unavailable.
66. Check only the open of the latest bar against East Money in proportional adjustment, so an in-progress trading day no longer reports a factor mismatch.
67. Update the Desktop settings About summary, `TODO.md` completion status and HK tab notes, `AGENTS.md` CI guide, and stale capability/coverage notes in `docs/`.
68. Refresh `README.md` to fix broken links and align the feature overview, CLI command table, Desktop descriptions, and roadmap with current capabilities.
69. Refactor `sina.Info` by splitting HTTP fetching from response parsing (`parseInfo`), hoisting its quote-line regex to package level, and adding offline unit tests.
70. Add the `index` security type (`types.SecurityTypeIndex`), classify A-share/BSE, Hong Kong, and US indexes in `provider/sina` (removing the `aitool` regex workaround), and allow indexes in the shared watchlist and Desktop workspace. **JSON change:** `sec search --json` and `/api/v1/search` now return `security_type: "index"` instead of `"stock"` for indexes.
71. Add `derived_from_preliminary` to `macrodata.Observation` and `preliminary` to `macrodata.Base` for CES derived series (payrolls monthly change, earnings/weekly-hours changes and growth), propagate `derived_from_preliminary` in `aitool/macro` (including when filtering to derived series), and display preliminary badges in the Desktop Macro view.
72. Support Hong Kong index quotes (`HKHSI`, `HKHSI-UTL`, `HKVHSI`, etc.) across `sec quote`, `sec watch`, `get_quote`, and Desktop: normalize HK index `ex_code` to uppercase, resolve `HK`-prefixed index codes in search, fix Sina quote key casing (`hkHSI`), convert thousand-HKD index turnover amounts (`× 1000`) to HKD while tolerating blank numeric columns, return `sina.ErrNotFound` (HTTP 404 in Desktop `/api/v1/quote`) on empty Sina quote lines, and remove the stale `search_security` HK index limitation note. **JSON change:** `sec search --json`, `/api/v1/search`, and `search_security` now normalize HK index `ex_code` to uppercase (e.g. `HKHSI` instead of `HKhsi`).
73. Add `-f ratio` to `sec kline` and `sec quote-history`, reject unknown `-f` values, and show more decimals for prices below 1.
74. Add normalized `publisher`, `distributor`, `source_url`, and `copyright` attribution fields to `macrodata.Series` across all 61 unified macro indicators (`--standard-json`), surface real publishers, distributors, and copyright notices (such as NAR Existing Home Sales, ChinaBond, BLS, and Customs via MOFCOM) in Desktop Macro after `original` is stripped, and prioritize structured attribution in `aitool/macro`.
75. Add the proportional front adjustment `ratio` to Desktop price history and technical analysis (including A-share backtests), return HTTP 404 from `/api/v1/history` and `/api/v1/strategy` when Sina has no adjust factors (e.g. Hong Kong ETFs) or they mismatch East Money so Desktop hides the useless retry button, and explain ratio failures (missing or mismatched factors, unverifiable cash factors, fallback ranges beyond the latest 1023 daily bars) in `sec kline -f ratio`, `sec quote-history -f ratio`, Desktop and `get_kline_summary`; `sec kline` now reports history errors before profile errors.
76. Re-download the CNINFO stock list once when a code is missing from the cache, so newly listed stocks resolve before the 24-hour cache expires; refreshes are rate-limited by a 10-minute cooldown on both the cache file time and an in-process timestamp; a failed refresh keeps returning its upstream error during the cooldown, a cancelled request does not start the cooldown, and a list downloaded in the same call is not downloaded again. Add `cninfo.ErrStockNotFound`, which `list_filings` reports as an input error and Desktop announcement, periodic report and prospectus endpoints return as HTTP 404 (no retry button). Fix the stock list download overwriting a valid cache with HTTP error or WAF pages: the response must be HTTP 200 with a non-empty `stockList` before it is cached.
77. Add the HKMA source to `sec fx history --source hkma` and the Desktop FX history view: daily USD/HKD closing middle rates since 1981 from the HKMA Monthly Statistical Bulletin API, labeled `closing-middle-rate` in `Asia/Hong_Kong`, cross-checked against Federal Reserve H.10; the HKMA `cny` field is not exposed because its onshore/offshore basis is unspecified. Refetch all HKMA pages when cached and fresh pages would be mixed, reject trailing data after the JSON response, clamp a default `fx` begin date to the source's first date, return HTTP 400 from Desktop `/api/v1/fx/data` for dates before a source's first date, and show the timezone in the Desktop FX daily series when there is no fixed observation time.
78. Add `docs/hk-research.md`, the data source research for HK financials, dividends, announcements and valuation.
79. Support HK announcements from CNINFO (`column=hke`) in `sec announcements`, `list_filings` and the Desktop announcements tab, with a separate cached HK stock list for orgId lookup.
80. Refuse CNINFO announcement queries without an orgId, which would otherwise return every announcement in the market.
81. Keep `sec insider` and `sec annual-report` A-share only, with a hint to use `sec announcements` for HK stocks.
82. Add `sec macro us payrolls --releases` with official first, second and third nonfarm payroll change releases from the Philadelphia Fed real-time data set, in JSON and `--standard-json` (SEC-17).
83. Document SEC-17 source checks: BEA does not publish NIPA real goods or services net exports, NAR existing-home sales history is sold only under license, and no public per-CUSIP Treasury settlement data exists; track the Census monthly real goods balance and Treasury OFS-2 privately held debt as follow-ups.
84. Add HK dividends from East Money HK F10 (`RPT_HKF10_MAIN_DIVBASIC`) to `sec info HK00700 -d` and the Desktop dividends tab (`/api/v1/hk/dividends`), parsing the per-share amount, currency and HKD equivalent from the plan text.
85. Fix `sec info -d` for HK stocks, which queried the A-share Sina dividend page and printed a bogus "no data" row.
86. Add HK financial statements from East Money HK F10 (`eastmoney.GetHKFinancials`) to `sec financials HK00700` (text, `--json`, `-o .json`), MCP `get_financials` (annual only, plus `ttm`) and the Desktop financials tab (`/api/v1/hk/financials`): income statement and balance sheet in the reporting currency, the cash flow statement converted back from the CNY-only version with the period-end rate implied by the income statement, fiscal-year labels such as FY2027 中报, and TTM (latest year-to-date + last annual − prior year-to-date, falling back to the latest annual report; the TTM column is hidden when it is just an annual report already shown). Requests are capped at 40 report periods and fail instead of silently dropping rows when a query fills a whole page.
87. Add HK stock valuation (`valuation.AnalyzeHK`) to `sec valuation HK00700` (text and `--json`), MCP `get_valuation`, the Desktop valuation tab and AI valuation explanations (SEC-23): current PE and PB from `eastmoney.GetHKValuation`, 10-year historical PE(TTM), PB and trailing 12-month cash dividend yield percentiles computed on a per-share basis from reporting-currency financials, unadjusted daily bars (with a Tencent HK kline fallback), CNINFO results announcement dates (falling back to report end + 3 months) and public FX rates (HKMA USD/HKD and FRED H.10 cross rates). Requires at least 3 years (720 trading days) for percentiles, limits banks and insurers to PB and dividend yield, and skips DCF for financial institutions, non-HKD/CNY reporters, US GAAP and loss-making companies.
88. Export non-numeric ChinaBond yield markers such as `--` as `source_value_missing` for all 11 tenors in `macro cn treasury --standard-json`, and check yields only in the table and plain `--json` output.
89. Stitch the pre-IFRS US GAAP annual reports in the same reporting currency after the IFRS years in SEC annual statements (Toyota FY2008–FY2019 before its FY2020 switch), keeping IFRS for overlapping years and only the IFRS lines. Periods carry `standard` and reports a `transition` when both standards are shown; `sec financials`, the Desktop statements and the Desktop charts mark US GAAP periods with †, the charts skip the cash bridge for the switch year, and MCP `get_financials` sets YoY to null across the switch with a note.
90. Add half-year SEC statements for IFRS filers that submit interim XBRL in 6-K (HSBC, Unilever, BP, Rio Tinto): `edgar.Facts.BuildHalfYear` builds H1 from the 6-K and H2 from the reported second half or full year minus H1, and lists a half only when the income statement, balance sheet and cash flow key lines are all present. H2 uses the latest full year and H1 when both were later restated (HSBC's IFRS 17 restatement of 2022), otherwise pairs the full year as first reported with the H1 as last reported before it, and skips a line when the annual report restated the prior year but the interim report did not (Unilever's 2025 ice cream demerger). Available as `sec financials --period halfyear`, MCP `get_financials` `period=halfyear` and the Desktop statements 半年度 toggle (`period`/`freq=halfyear`), with explanations for US GAAP companies and IFRS filers without interim XBRL (SAP, Novo Nordisk).
91. Backfill `macro cn rrr` history to announcements published since 2006 (45 more PBC announcements from the 2006–2016 RRR column, 60 more events including the 2006–2011 hikes), parse older wording such as hikes, `暂不上调` exemptions, tranched pay-ins, inverted subject order, `自同日起` dates and the bare `准备金率` term, and move the coverage start to 20060101.
92. Complete macro collection foundations across all 61 CN/US indicators (SEC-12): add best-effort atomic disk caching with 30-day sealed-year / 6-hour active TTL (plus covering-interval cache reuse for ChinaBond), `--refresh` / `--no-cache` flags, real `fetched_at` timestamps, and US Treasury `raw_value` preservation to `chinabond` and `bond`; populate verified `EarliestBegin` bounds (including `pbc.RRRCoverageStart` `20060101`, ChinaBond `max_days=364`, and `LatestEnd` propagation in `aitool`) and clamp Desktop quick ranges and option switches to prevent out-of-bounds HTTP 502 errors; add explicit indicator-level `stale` / `expected_latest_period` policies evaluated against current wall-clock time, structured `base_period_note` / `breaks` / `break_note` metadata, and full basis display in Desktop Macro. **Behavior change:** non-strict `bond.QueryBond` (`sec bond`, `sec bond-history`, Desktop `/api/v1/bond`) now fails if any requested year fails to fetch instead of silently skipping failed years and returns an empty slice instead of an error when the fetched year(s) contain zero records; `sec macro us target-rate` (table and `--json`) now returns an error when statement fetching fails (`release_fetch_failed=true`), matching `--standard-json`.
93. Document that no official source publishes China's services trade by partner country (MOFCOM, SAFE and NBS publish totals and service types only), so `macro cn services-trade` keeps totals and does not substitute goods-trade partners, affiliate sales or outsourcing amounts.
94. Fill the official household RMB deposit YoY (`reported_household_yoy_percent` in `macro cn deposits`, `cn.deposits.households.<version>.reported_yoy_percent` in the standard export) at quarter-end months from the deposit structure table of the PBC quarterly Monetary Policy Report. An embedded snapshot stores 2016Q2–2026Q3 (42 reports); 2021Q1–2026Q3 is queryable because deposit queries still start at 202101. Tests check that every entry matches the offline parse of its official table text. Each value keeps its table row, report title, publication date and PDF link. Other months stay null with no interpolation; the monthly report's total RMB deposit YoY is still never applied to households. The terminal table adds a 季报官方同比 column at the official one-decimal precision. Staleness for this series only expects quarter-end months, 60 days after the quarter, and a balance-revision note also reaches the standard export. `scripts/mpr-deposit-table.sh` and a regeneration test append new quarters to the snapshot.
95. Add deterministic previous-value and recent-change summaries for CN/US macro series (SEC-26): `macrodata.Dataset.Summarize` computes the latest value, the previous period and a frequency-aware recent window (3 months, 1 quarter, 13 weeks, about 3 months of daily data, or the last two same-scope events), reports level changes with percent change and rate/percent series in percentage points and basis points, and returns a reason instead of a number for year-, fiscal-year- and month-to-date bases, event adjustment sizes, non-comparable breaks, missing or uncovered baselines and ambiguous periods; percent change is skipped for change or balance series and sign flips. When a summary is requested without a begin date, daily and weekly indicators widen their default range to 130 days so the recent window is covered. China's combined January–February release counts as one period, and preliminary flags pass through. `--standard-json --summary` adds the optional `summary` block, shared by MCP `get_macro_series` and Desktop Macro, which now shows previous values, changes and the reasons a change is not computed; new `sec macro cn|us overview` lists the summaries by category.
96. Add side-by-side CN/US macro comparisons with methodology guardrails (SEC-27): `macrodata.ComparisonPairs` defines explicit pairs (real GDP headline and YoY, industrial production, CPI YoY/MoM, core CPI, labor, consumption, M2, policy rates, 10-year Treasury yields), each with a required methodology note and a comparable flag, and non-comparable pairs (such as US SAAR vs China YoY GDP, US CES/CPS vs China urban surveyed unemployment, US real PCE vs China nominal retail sales, Fed funds/EFFR vs PBC 7-day reverse repo/LPR) are shown side by side only, never with a CN–US difference or ranking. Comparable pairs get a backend-computed CN minus US spread for the same period, falling back to the latest common period when the latest periods differ. New `sec macro compare`, MCP `compare_cn_us_macro` and a Desktop Macro "中美对照" view reuse the stage-1 summaries.
97. Resolve the publication date of every macro observation (SEC-28), a prerequisite for aligning macro data to trading days without look-ahead: each observation now has `published_date_status` (`reported`, `convention`, `unknown` or `not_applicable`) and an optional `published_date_note`, and each series has `publication_basis`. Source dates from PBC reports, MOF releases, NBS release pages, PBC and Fed announcements are kept, and `published_at`-only observations get a date in the publisher's time zone. Daily yield curves use the valuation date, EFFR and Daily Treasury Statement data use the next business day found in the result, and Treasury auctions use the auction date. FRED, BLS and NBS database values have no per-period date and are marked unknown with a reason instead of estimating from release calendars. All 61 catalog indicators declare an explicit rule in `macrodata.CatalogPublicationPolicy`, enforced by tests.
98. Add cross-asset alignment of macro data with stocks, FX, gold and Treasury yields (SEC-29): macro observations with a known publication date now carry `available_at` and `available_at_basis` (`published_at`, a declared release time such as EFFR 09:00 ET, DTS 16:00 ET and the Treasury curve 18:00 ET, or a conservative end of the publication day). The new `crossasset` package adds trading calendars and daily observation times for A-shares, the Shanghai Gold Exchange, HKEX (2024–2026 holiday tables, weekday fallback flagged outside), NYSE, the Fed's noon FX (H.10) and the Treasury market, and aligns everything on the anchor asset's trading days by absolute instants: other assets as of their own close or fixing (so New York noon FX lands on the next A-share day), macro values only once `available_at` is strictly before the anchor's close, never by reference period. Observations with unknown publication dates are excluded with the reason, and every macro series is labelled `point_in_time: false` because values are the current revision. Available as `sec macro cross-asset`, MCP `align_cross_asset` and a Desktop Macro "跨资产" view.
99. Fill macro publication dates from official release calendars (SEC-30): NBS, BLS, BEA, Census and Fed G.17 release dates are embedded with their sources, so database and FRED values that carry no per-period date now get `published_date_status=reported`, a `published_date_note` naming the release and its source, and `available_at` at the release time (BLS 08:30 ET, BEA/Census as scheduled, G.17 09:15 ET, NBS as scheduled). Series that are never revised (NBS CPI, core CPI, PPI, PMIs and the urban surveyed unemployment rate; BLS CPI and core CPI not seasonally adjusted) get every covered period; revised series (other NBS indicators, seasonally adjusted CPI, payrolls, earnings, hours, unemployment and participation, BEA GDP, profits, PCE and income, trade, housing starts, new home sales, industrial production and capacity utilization) only get the latest period when no later release preceded the fetch, and payroll first, second and third releases get the dates of those releases. China's combined January–February release, holiday and 2025 shutdown reschedules, quarterly estimates and stand-alone revisions (G.17 annual revisions, NBS final GDP verification) follow the actual release dates; NBS dates are used only when the press release date matches the annual schedule or the release page time, and published future schedules only bound the next release. NBS age-group unemployment rates, the NBS constant-price GDP levels (quarterly and year-to-date), building permits (revised in a separate release after NRC) and other FRED series stay unknown. The calendars are static data: after each release its entry must be verified and its `?` removed, otherwise the new latest period (and the previous one of a revised series) stays unknown; the NBS GDP calendar ends on 2026-12-20 because the year-end final GDP verification notice has no scheduled date.
100. Fix code scanning alerts (SEC-31): Desktop download filenames must be a single path component, and the CNINFO PDF requests in Desktop downloads and `cninfo.ReadDocument` join the validated path to a fixed `https://static.cninfo.com.cn/` origin instead of reusing the user-provided URL.
101. Document the external financial data source evaluation (#73, `tickflow.org` and candidate providers) and the legacy issue audit (#22, #23, #99) in `docs/data-sources.md`, replace the stale `_i` placeholder in `docs/sina.md` with the A-share and HK `_i` field mappings and endpoint catalog, and mark the research items done in `TODO.md` (SEC-21).
102. Rewrite `README.md` into a concise overview with a market coverage table, quick start, command index and docs index, and correct stale HK coverage notes in `docs/` (HK valuation in `docs/valuation.md`, `docs/commands.md` and `docs/mcp.md`) and `TODO.md`.

### v0.4.8

1. Add the AI/LLM design in `docs/ai.md` and its roadmap in `TODO.md`.
2. Add an Agent Skill (`skills/sec/SKILL.md`) so AI agents such as Claude Code can query sec, with setup in `docs/agent-skill.md`.
3. Add `sec mcp`, a read-only MCP server over stdio for AI agents, with a `get_quote` tool and `scripts/mcp-smoke.py` to check it by hand; see `docs/mcp.md`.
4. Share security search and quote change code between `sec quote`, `sec watch` and `sec mcp`.
5. Report no trading for fund NAV quotes. **JSON change:** `sec quote --json` `volume` and `amount` are now `null` instead of 0 when `nav` is `true`.
6. Merge `sec quote` keys that find the same security into one row, with a note. **JSON change:** `--json` returns one row for them instead of one each, and adds `notes`.
7. Return null volume and turnover for fund NAV quotes in the Desktop API. **JSON change:** `/api/v1/quote` and `/api/v1/quotes` return `null` instead of 0 when `nav` is `true`.
8. Shorten the v0.4.0–v0.4.6 CHANGELOG entries to one sentence each.
9. Add the `search_security` tool to `sec mcp`.
10. Add a TODO item to mark indexes in search results in the provider.
11. Share the K-line market mapping between `sec kline` and `sec quote-history`.
12. Add the `get_kline_summary` tool to `sec mcp`.
13. Add a TODO item for proportional price adjustment, since East Money's forward adjustment distorts percentages over long ranges.
14. Add the `get_financials` tool to `sec mcp`.
15. Move the 10-minute SEC company facts cache from Desktop to `provider/edgar` and use it in `sec mcp`.
16. Move the valuation candidate selection (`000001` is both an index and a stock) from `sec valuation` to the `valuation` package.
17. Add the `get_valuation` tool to `sec mcp`.
18. Add the `list_filings` tool to `sec mcp`.
19. Add the `get_macro_series` tool to `sec mcp`.

### v0.4.7

1. Fix quotes for US OTC stocks such as `$TCEHY`.
2. Retry a failed upstream request once when the connection drops or times out.
3. Accept full codes such as `SH600519` or `$AAPL` when Sina search is down.
4. Show US quote times in New York time and add `timezone` to quotes. **JSON change:** US `trade_date` and `time` are now New York time.
5. Add `scripts/live-smoke.sh` to check every command against live data by hand.
6. Find HK codes written with a prefix, such as `hk00700`.
7. Split the Desktop 自选与行情 page into 自选, a full-page watchlist quote table that opens by default, and 研究, the security research page.
8. Rename the Desktop 研究 tabs 概览 to 行情 and 公司 to 概览, with 概览 first.
9. Open the Desktop 研究 page on the 概览 tab.
10. Rank US OTC tickers such as `$TCEHY` after HK and A-share results, so `腾讯` picks `HK00700`.
11. Fill HK `info` with company name, industry, listing date, description, PE and PB from East Money. **JSON change:** HK `category` is now an industry name, and `listing_date` is a date or empty instead of `--`.
12. Show HK company info, PE and PB on the Desktop 概览 tab.
13. Fix quotes for funds such as `易方达蓝筹`: listed ETFs and LOFs use exchange quotes, other funds show the latest NAV.
14. Add fund `info` and a fund 概览 tab in Desktop with NAV, returns and the fund profile.

### v0.4.6

1. Add US stock valuation and dividend yield to `sec valuation` and the Desktop valuation tab, built from Sina prices and SEC XBRL filings.
2. Support US valuation for companies that report shares only per share class, such as Berkshire Hathaway and Visa.
3. update todo and readme
4. Add a one-feature-per-PR rule to `CLAUDE.md` and `AGENTS.md`.
5. Show US financial statements in the company's reporting currency. **JSON change:** `sec financials --json` amounts are in the reporting currency; check `currency`.
6. Support annual financial statements for IFRS filers such as TSMC and SAP.
7. Report US valuation as unsupported for foreign companies instead of returning wrong numbers.
8. Derive US parent stockholders' equity when a company tags it only by dimension.
9. Fill per-class EPS and book value per share in the US valuation table for Berkshire Hathaway and Visa.
10. Document the measured error of Visa's class conversion in US valuation.
11. Add US dividends by fiscal year to `sec info -d`.
12. Add the Desktop dividends tab for US stocks.
13. Add chart analysis to the Desktop US financials tab.
14. Share setup across the Desktop US SEC handlers; financials now returns 404 for companies without XBRL data.
15. Move the Desktop US company and filings handlers onto the shared setup, with unified error messages.
16. Add a button to hide or show the Desktop left navigation.

### v0.4.5

1. Add US company filings from SEC EDGAR: `sec filings` and the Desktop announcements tab, with a contact email in the new `~/.sec/config.json`.
2. Add US support to `sec info` and `sec kline`, and US tickers to Desktop price history and technical analysis.
3. update default email for SEC EDGAR API
4. Add US financial statements from SEC XBRL to `sec financials` and the Desktop company and financials tabs.
5. Fall back to EDGAR full-text search when filings for heavy filers run short.
6. Fix edge cases in US financial statements and filings.
7. Detect accounting-standard changes and support quarterly statements before the first annual filing.
8. Fix Sina security search after new trailing fields appeared in its responses.

### v0.4.4

1. Add dividend yield to `sec valuation` and the Desktop valuation tab.
2. Run `govulncheck` in CI and skip the flaky live `TestQuoteWs`.
3. Add a chart view to the Desktop financials tab.
4. Fix `macro cn financing` for 2017–2019.
5. Fix `macro cn fiscal` for 202406 and 202407.
6. Report partial failures in `sec quote` and `sec financials` text mode and exit non-zero.
7. Add strategy backtests to `sec strategy --backtest` and the Desktop technical analysis tab.
8. Pin the macOS CI and release runners to `macos-15`.
9. Add silver to `sec metal` and fold `sec metal-history` into `sec metal -b/-e`.
10. Add commodity futures: `sec commodity` and a Desktop Commodities page.
11. Share terminal table styling and East Money request helpers across commands.

### v0.4.3

1. Report search failures as errors instead of no results.
2. Check HTTP status for K-line, Sina and gold requests, and fix `MultiSearch` hanging with more than 8 keywords.
3. Use the previous close for PE, PB and market cap when there is no current price.
4. Run `gofmt` and `go vet` in CI, and add a macOS Desktop job.
5. Fall back to Sina daily bars when East Money K-line requests fail.
6. Verify `sec upgrade` downloads by sha256 and replace the binary atomically.
7. Add `--json` to read-only data commands.
8. Add weekly and monthly K-lines through `--freq` in the CLI and Desktop.
9. Fix announcement sizes shown 1024 times too small, and show announcement dates in Beijing time.
10. Fix `sec quote` showing the wrong code when an A-share and an H-share share a name.
11. Reject `sec strategy` periods below 1 and check data length against the longest period.
12. Show HK quote dates as `YYYY-MM-DD`, and return `null` for DCF values that do not apply.
13. Add an industry peer comparison to `sec valuation` and the Desktop valuation tab.
14. Harden Desktop with error boundaries and a `Host` check against DNS rebinding.
15. Upgrade `golang.org/x/net` to v0.62.0 and require Go 1.26.10 for vulnerability fixes.

### v0.4.2

1. Upgrade the Desktop UI dev dependencies Vite and esbuild, and use the official npm registry in `package-lock.json`.
2. Replace the CodeQL default setup with a workflow that excludes `testdata`.
3. Build the macOS Desktop frontend on Node 24 and upgrade `actions/setup-node` to v7.
4. Pin the Ubuntu workflow jobs to `ubuntu-24.04`.
5. Keep only open items in `TODO.md` and move the macro overview to `docs/macro-coverage.md`.
6. Add `macro us treasury` with all 11 yield curve tenors.
7. Rename `balance-sheet` to `financials`, `balance-sheet-download` to `annual-report` and `macro us investment` to `macro us housing-starts`, keeping aliases.
8. Add `docs/commands.md` mapping data commands to Desktop features.
9. Add a Desktop macro page covering all 61 `sec macro` indicators.
10. Add a macro indicator catalog shared by Desktop and `sec macro --help`.
11. Add a Desktop FX page covering all six `sec fx` commands.
12. Show latest prices in the Desktop watchlist and add a watchlist quotes tab.
13. Add MA and Bollinger Band overlays to Desktop candlestick charts.
14. Add a shared `indicator` package for moving averages and Bollinger Bands.
15. Skip unparsable securities in Sina batch quotes.
16. Add insider announcements and an IPO announcement date view to Desktop.
17. Make `sec insider` match titles strictly, deduplicate and fetch past the first 30 results.
18. Show CNINFO announcement dates in Beijing time.
19. Add a Desktop technical analysis tab with MA crossover, MACD, RSI and Bollinger Bands.
20. Move strategy indicators and signal rules into the `indicator` package.
21. Fix a spurious first-day sell signal in `sec strategy boll`.
22. Count zero and negative indicator values as real data in `sec strategy`.
23. Seed the MACD signal line from the first valid MACD value.
24. Report RSI as 50 instead of 100 for completely flat prices.
25. Reject `NaN` for Desktop strategy and Bollinger parameters.
26. Add a Desktop valuation tab for A-shares, sharing a new `valuation` package with `sec valuation`.
27. Rework `sec valuation` on East Money daily valuation data; it now covers A-shares only.
28. Guard the DCF against invalid parameters and loss-making companies.
29. Fix the A-share PE (TTM), and show `-` for unreliable HK and B-share metrics.
30. Remove the always empty basic EPS row from financials.

### v0.4.1

1. Share one watchlist between the CLI and Desktop.
2. Add listing-date filters to Desktop New Listings.
3. Add version details and update checks to Desktop.
4. Refresh the Desktop layout and themes.
5. Simplify the Desktop sidebar brand.
6. Update README with the feature matrix and Desktop screenshots.
7. Add NBS monthly CPI, core CPI and PPI collection.
8. Add `macro cn` price queries with caching.
9. Add `macro cn pmi`.
10. Add `macro cn nonmanufacturing-pmi` (`npmi`).
11. Add `macro cn industrial` (`ip`).
12. Add `macro cn retail`.
13. Add `macro cn unemployment`.
14. Add `macro cn financing` (`afre`).
15. Add `macro cn loans`.
16. Add `macro cn money`.
17. Add `macro cn reverse-repo`.
18. Add `macro cn lpr`.
19. Add `macro cn rrr`.
20. Embed RRR history and update it incrementally.
21. Add `macro cn treasury`.
22. Use pointer requests and results for ChinaBond Treasury collection.
23. Restore the ChinaBond historyQuery collector and show three- and six-month yields.
24. Add `macro cn gdp`.
25. Add `macro us cpi` and `macro us core-cpi`.
26. Add `macro us pce` and `macro us core-pce`.
27. Add `macro us payrolls`.
28. Fix payroll change baselines and archive validation.
29. Add `macro us earnings` and `macro us weekly-hours`.
30. Add `macro us unemployment` and `macro us participation`.
31. Add `macro us initial-claims` and `macro us continued-claims`.
32. Add `macro us real-pce`.
33. Add `macro us real-income`.
34. Add `macro us industrial-production` and `macro us capacity-utilization`.
35. Add `macro us effr`.
36. Add `macro us target-rate`.
37. Add `macro us gdp`.
38. Add `macro us money` (`m2`).
39. Add `macro cn investment`.
40. Add `macro cn property`.
41. Add `macro us trade` and `macro us real-trade`.
42. Validate NBS investment and property data before caching.
43. Add Chinese industrial enterprise profits, inventories and receivables.
44. Add US housing starts, building permits and equipment investment.
45. Add US new and existing home sales and the FHFA house price index.
46. Simplify the Chinese industrial enterprise terminal table.
47. Add US corporate profits, business inventories and manufacturing new orders.
48. Add US bank credit, lending standards and household debt service ratios.
49. Add Chinese household per-capita income and consumption.
50. Add Chinese household RMB deposits.
51. Add Chinese government budget and fund receipts and expenditures.
52. Add US monthly federal receipts, outlays and surplus or deficit.
53. Add `macro cn trade` and `macro cn reverse-repo-history`, and extend the RRR archive to 2018.
54. Fix September 2019 RRR cuts and keep trade data when partner data is missing.
55. Add `fx quote`, `fx history`, `fx fixing` and `fx reference`.
56. Map CFETS central parity values by returned currency columns.
57. Add derived FX cross rates and CNY/CNH spreads.
58. Add Chinese services trade and CNY goods-trade partner reports.
59. Add `macro us debt`.
60. Add `macro us auctions`.
61. Add `macro us debt-cash`.
62. Add `--standard-json` for Chinese M1/M2 and US M2.
63. Extend `--standard-json` to Chinese retail sales and property.
64. Extend `--standard-json` to US GDP and EFFR.
65. Extend `--standard-json` to US CPI and jobless claims.
66. Extend `--standard-json` to PCE and real consumption.
67. Extend `--standard-json` to real income, industrial production and capacity utilization.
68. Extend `--standard-json` to US labor market series.
69. Extend `--standard-json` to US fiscal flows, profits, inventories and orders.
70. Extend `--standard-json` to US credit, housing and investment series.
71. Drop per-row diagnostics from `--standard-json` and share one periodic adapter.
72. Extend `--standard-json` to US payrolls, home sales, house prices and trade.
73. Extend `--standard-json` to the US federal funds target range.
74. Extend `--standard-json` to US Treasury debt, cash flows and auctions.
75. Extend `--standard-json` to Chinese PMI, industrial value added and unemployment.
76. Extend `--standard-json` to Chinese GDP, household income, investment and industrial enterprises.
77. Extend `--standard-json` to Chinese social financing, loans and deposits.
78. Extend `--standard-json` to Chinese fiscal data and trade.
79. Extend `--standard-json` to Chinese LPR, reverse repo, RRR and Treasury yields.
80. Extend `--standard-json` to Chinese CPI, core CPI and PPI.

### v0.4.0

1. Desktop 新增「黄金行情」，展示上海黄金交易所 Au99.99 最新日行情
2. 黄金行情支持日期范围、快捷查询和历史日 K 线
3. 新增黄金行情 API，K 线支持键盘选择和横向滚动
4. 修复黄金 K 线长区间滚动后价格刻度不可见
5. 「自选与行情」的证券历史改用带成交量的日 K 线
6. Add Desktop Treasury yields.
7. Keep missing Treasury yields as null and reject incomplete annual responses.
8. Add industry, PE, PB and market cap to Desktop overview and company pages.
9. Add Desktop financial statement exports and annual report PDF downloads.
10. Move Desktop security search into the Stocks and Watchlist page.
11. Add date filters and adjustment choices to Desktop security history.
12. Add Desktop IPO prospectus lookup and downloads.
13. Add periodic report filters to Desktop announcements.
14. Add Desktop annual report year-range queries and batch downloads.
15. Expand Desktop Annual Reports into Periodic Reports.
16. Use Lucide icons in the Desktop sidebar.
17. Use the sec logo and SEC branding in the Desktop header.

### v0.3.15

1. Desktop 升级为研究工作台：顶部全局搜索、左侧工作空间导航、中间证券列表、右侧个股研究，切换功能时保留当前证券
2. 个股研究新增公司资料、财报、分红与公告栏目，支持三类财报及报告期切换，概览展示近 60 个交易日收盘价走势
3. 新增 IPO 上市排期与列表、公告中心及分页查询，公告原文通过系统浏览器打开并支持复制链接
4. 新增自选股增删与本地持久化，设置页支持刷新间隔与深色、浅色、跟随系统外观，数据保存至 `~/.sec/desktop/workspace.json`
5. 桌面接口补充鉴权、参数校验、写入同源检查与原子文件替换，增加接口映射与持久化测试；切换页面取消旧请求并停止行情轮询
6. 修复新浪未声明 GBK 编码的响应被清空，兼容 UTF-8 页面
7. README 新增 Desktop WebView 编译警告待办，记录新版 Clang 警告原因、临时隐藏命令与依赖修复方向
8. 将本地页面布局参考与工作产物目录 `/work/` 加入 Git 忽略规则
9. macOS Desktop Release 安装包文件名复用构建版本 `SEC_VERSION`，例如 `sec-v0.3.14-desktop-darwin-arm64.dmg`，打包、校验与上传统一使用带版本的文件名

### v0.3.14

1. 新增 sec Desktop 应用 logo 与 macOS 多尺寸 `.icns` 图标，配置应用 bundle 图标资源
2. 新增 `desktop/package-macos.sh`，统一本地与 Release 的 `.app` 打包流程，将图标集成到 macOS 安装包
3. 更新桌面版构建文档，补充本地打包、启动和应用图标说明
4. 修复 macOS 桌面版组装 `.app` 后未重新签署应用包的问题，打包完成后执行 ad-hoc 签名与严格完整性校验
5. Release 新增 DMG 完整性校验，并挂载最终镜像验证内部应用签名，校验失败时阻止上传
6. 修正 macOS 安装说明，区分签名完整性与 Developer ID 签名、公证及 Gatekeeper 信任

### v0.3.13

1. 新增桌面版（Desktop）MVP：参考 Ollama Desktop 架构，Go + 系统 WebView（webview_go）+ React 前端，本地 HTTP JSON API 复用 `provider/` 数据层
2. 支持证券搜索（`/api/v1/search`）与实时行情（`/api/v1/quote`），前端每 5 秒轮询刷新
3. 新增 `docs/desktop.md` 设计文档：记录架构、目录结构、API、构建与分阶段计划
4. `provider/sina` 的 `BasicSecurity`、`SecurityQuote` 补充 JSON tag，供桌面 API 序列化
5. 修复 `QuerySecQuote` 美股行情 key 归一化（`$`→`gb_`），并给 A/H/美股行情解析加长度守卫，避免选中美股搜索结果（如「美团」ADR）时越界 panic
6. GitHub Release workflow 新增 macOS 桌面端安装包：构建前端 + 桌面二进制，封装为 `.app` 并打包成 `.dmg` 上传到 Release（新增 `desktop/Info.plist`）
7. 修正 Release workflow 中 CLI 构建的 Go 版本 1.22 → 1.25，与 `go.mod` 对齐

### v0.3.12

1. 新增 AGENT.md

### v0.3.11

1. 新增 `sec ipo download` 命令：支持交互选择、批量下载、指定编号下载招股说明书 PDF
2. 数据来源：巨潮资讯 cninfo（复用 `cninfo.QueryIPOs` + `cninfo.DownloadPDF`）
3. 提取 `resolveStock` 公共函数，供 `prospectus` 和 `download` 命令共用
4. 支持 `--all`（全部下载）、`--index`（指定编号）、`--force`（覆盖已有）、`--dry-run`（预览）、`-o`（输出目录）等参数

### v0.3.10

1. 修复依赖报错 https://github.com/alwqx/sec/security/dependabot/3

### v0.3.9

1. 新增 `sec ipo` 命令族：`ipo list`（新股上市列表）、`ipo calendar`（新股排期视图）、`ipo prospectus`（IPO 招股说明书 PDF 链接）
2. 数据来源：东方财富 push2（新股列表）+ 巨潮资讯 cninfo（IPO 公告 / 招股书）
3. `cninfo.QueryIPOs`、`cninfo.QueryIPOByDateRange` 新增：对 IPO 公告自动填充日期和 PDF 直链
4. 东方财富 push2 对 Go 的 keep-alive 连接返回 EOF：新增 `newHTTPClient` 禁用 keep-alive 和 IPv6，`fetchIPOListBatch` 内置 5 次指数退避重试

### v0.3.8

1. 初始化 `sec insider` 命令
2. 修正输出函数，传出 io.Writer

### v0.3.7

1. 初始化 `sec watch` 命令
2. `sec kline` 新增叠加指标
3. 初始化 `sec announcements` 命令

### v0.3.6

1. `sec upgrade` 升级时下载文件大小使用 HumanByte 可读改造
2. `HumanByte/HumanNum` 从 types 迁移到 utils

### v0.3.5

1. `sec strategy` 基础策略
2. 格式化 markdown

### v0.3.4

1. 新增 `sec valuation` 命令，给个股粗略估值

### v0.3.3

1. 修复 cmd 中 RunE 和 Run 重复
2. 修复 sina.go 中赋值错误
3. 修复 cmd/quote/quote.go 中上下文丢失
4. 删除 types.go 中重复 JSONify
5. 修复 typos
6. adjustRespBodyByEncode 读完 body 后关闭 http 连接
7. 修复参数判断
8. 统一在 ParseBeginEnd 中解析 begin/end 时间
9. 修复 bug，删除冗余代码
10. 修改 log，删除无用赋值

### v0.3.2

1. `sec balance-sheet` 支持下载报表信息
2. 新增 HumanBytes 优化文件大小显示

### v0.3.1

1. `sec balance-sheet` 显示财报信息

### v0.3.0

1. 修复 `sec upgrade` 报错

   > 2026/05/14 20:29:24 ERROR replaceBinary failed to remove tmpPath tmpPath=/ error="remove : no such file or directory"

2. `sec kline` 添加基本证券信息
3. 更新 README

### v0.2.16

1. `sec kline` 终端绘制 K 线图显示行情数据

### v0.2.15

1. 优化 `quote-history` 命令内部时间范围逻辑
2. 添加 [opencode.json](https://opencode.ai/docs/zh-cn/config/) 配置
3. 美债收益率
4. 新增文档 `docs/basic.md` 和 `docs/quote.md`
5. utils.MakeRequest 新增 timeout 参数
6. 新增 `sec upgrade` 自更新命令

### v0.2.14

1. `sec metal` 获取贵金属价格，默认 Au999

### v0.2.13

1. 移除 bond 相关代码

### v0.2.12

[Deprecation of Node 20 on GitHub Actions runners](https://github.blog/changelog/2025-09-19-deprecation-of-node-20-on-github-actions-runners/)

1. actions/checkout@v4 -> v6
2. actions/setup-go@v4 -> v6
3. `bond` 命令只返回最新一条数据
4. 新增 `bond—history` 命令

### v0.2.11

1. github tag `v0.2.10` 误设置成不可变导致发版失败，改正后新建 `v0.2.11`

### v0.2.10

1. `sec bond` 打印中国国债信息
2. 使用 `cmd.Context` 作为接口调用中的 ctx

### v0.2.9

1. 修复 [issue-57](https://github.com/alwqx/sec/issues/57)：`sec q nvdia` 查不到结果 hang 住
2. sina 返回指针、QuoteWs 接口添加 context.Context 参数
3. provider 中接口添加 context.Context 参数
4. 修正 slog 用法

### v0.2.8

1. 更新`quote-history`命令描述
2. `quote-history` 支持港股
3. `quote-history` 支持美股
4. `quote-history` A 股成交量单位从 `手` 改为 `股`，要乘 100
5. `quote` 支持美股
6. 东方财富 行情接口支持香港证券交易所

### v0.2.7

1. `quote-history` 命令添加选项 `begin`、`end`
2. `quote-history` 命令添加选项 `fqt` 复权类型，选项为
   - bfq 不复权
   - qfq 前复权
   - hfq 后复权

### v0.2.6

1. 修复 github workflow 权限
2. 修复 go.mod 中 `golang.org/x/net` dependabot 版本告警

### v0.2.5

`quote-history` 命令改进：

1. 输出中，将`涨跌幅`、`涨跌额` 合并到收盘价
2. 证券代码添加交易所前缀
3. 多个行情信息，按照时间`升序`、`降序`排列

### v0.2.4

1. 拆出 `utils`
2. `quote-history` 命令初始化

### v0.2.3

1. 删除 debug 日志
2. 添加短命令 `info->i` `quote-q` `search-s`
3. 修复 info 等查询美股 panic 问题

### v0.2.2

1. 修复 A 股只判断上交所，没有判断深交所和北京交所的问题

### v0.2.1

1. 更新版本信息

### v0.2.0

1. sina 搜索接口返回数据新增一个字段，支持该变化
2. `info`/`quote` 支持港股

### v0.1.4

1. 股票信息打印价格变化

### v0.1.3

1. 全部命令添加 `--debug`/`-D` flag
2. quote 命令最多支持查询 5 个证券
3. quote 支持实时 (3s) 更新行情信息

### v0.1.2

1. 修复行情命令输出格式不稳定
2. 对多个证券进行排序

### v0.1.1

1. 添加 github actions

### v0.1.0

1. quote 拆分成子命令
