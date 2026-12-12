# sec kline — Terminal Candlestick Chart

## Overview

`sec kline` renders OHLCV (Open/High/Low/Close/Volume) data as candlestick charts directly in the terminal, using Unicode box-drawing/block characters and ANSI color codes. No external charting library required.

## Architecture

```text
cmd/kline/kline.go          CLI command handler
    ↓
provider/sina/              Search security code → exchange mapping
    ↓
provider/eastmoney/         Fetch K-line history from East Money API (with Sina fallback)
    ↓
render/                     Core rendering engine (framework-agnostic)
  ├─ candlestick.go         Public types, layout convergence & orchestration
  ├─ scale.go               Nice Y-axis ticks, decimals, downsampling & overlay alignment
  ├─ canvas.go              Cell grid, CJK display width, ANSI run-merging & TTY width detection
  └─ draw.go                Gridlines, Y-axis, 2x candles, overlays, volume, X-axis, header & legend
    ↓
terminal stdout             Unicode + ANSI color output
```

### Layer Separation

- **`render/`** — Pure rendering engine, no dependencies on providers or CLI framework
  - `Candle` struct: minimal OHLCV interface
  - `OverlayLine` struct: indicator overlay (`Values`, `Start`, `Color`, `Label`, `Style`)
  - `CandlestickConfig`: rendering parameters (`Title`, `Width`, `Height`, `Volume`, `Paging`, `HalfBlock`, `Overlays`)
  - `Render(w io.Writer, candles []Candle, cfg CandlestickConfig) error`
- **`cmd/kline/`** — Cobra command, data fetching, `[]*eastmoney.Quote` → `[]render.Candle` adapter
  - `toCandles()` converts provider-specific types to the generic `Candle` type
  - `computeMAOverlay()` / `computeBollOverlay()` calculate indicator values for overlay rendering
  - `maColor()` assigns colors by MA period

This separation allows future data sources (e.g., bond yields) to reuse the rendering engine by implementing a `→ []render.Candle` adapter.

## Usage

```bash
# Basic usage: last 90 days of daily candles
sec kline 600036

# Custom date range
sec kline 600036 -b 20260101 -e 20260430

# Custom chart height / width
sec kline 600036 -H 30 -W 120

# Thicker half-block candle bodies (█/▀/▄) instead of default box-drawing (┃/╹/╻)
sec kline 600036 --half-block

# Fixed candle spacing showing the latest candles that fit
sec kline 600036 --paging

# Hide volume subgraph
sec kline 600036 --no-volume

# With 复权 type
sec kline 600036 -f qfq

# 等比前复权：长区间的涨跌幅和回撤不受分红影响（见 adjust.md）
sec kline 600036 -f ratio --freq month -b 20020101

# MA overlays (comma-separated periods)
sec kline 600036 --ma 5,20,60

# Bollinger Bands overlay (period,k)
sec kline 600036 --boll 20,2.0

# Combined: K-line + MA + Bollinger
sec kline 600036 --ma 5,20 --boll 20,2.0

# Alias
sec kl 600036
```

## Flags

| Flag           | Short | Default     | Description                                                                        |
| -------------- | ----- | ----------- | ---------------------------------------------------------------------------------- |
| `--begin`      | `-b`  | 90 days ago | Start date `20260101`                                                              |
| `--end`        | `-e`  | today       | End date `20260430`                                                                |
| `--freq`       |       | day         | K-line frequency: `day`, `week`, `month`                                           |
| `--height`     | `-H`  | 20          | Price chart height in rows                                                         |
| `--width`      | `-W`  | 0 (auto)    | Chart width in columns (`0` auto-detects live TTY width via `term.GetSize`)        |
| `--half-block` |       | false       | Use thicker half-block candle bodies (`█`/`▀`/`▄`)                                 |
| `--paging`     |       | false       | Fixed 3-col candle spacing showing the most recent candles that fit                |
| `--no-volume`  |       | false       | Hide volume subgraph                                                               |
| `--fq`         | `-f`  | bfq         | 复权：bfq (none), qfq (front), hfq (post), ratio (proportional front)；其他值报错  |
| `--ma`         |       | —           | MA periods, comma-separated (e.g. `5,20,60`)                                       |
| `--boll`       |       | —           | Bollinger Bands: `period,k` (e.g. `20,2.0`)                                        |
| `--json`       |       | false       | Output K-line data as JSON instead of a chart                                      |

## Indicator Overlays

`--ma` and `--boll` overlay technical indicator lines on the candlestick chart using colored Unicode markers and a legend with each indicator's latest value at the bottom of the chart.

- Overlay bounds are included when computing the Y-axis price scale, so Bollinger Bands and long MAs are never clipped flat at the top or bottom edge.
- When candles are downsampled (long date ranges) or sliced (`--paging`), overlays are downsampled/sliced in lockstep so lines stay aligned with the plotted candles.
- When `candleStep >= 2`, overlay lines interpolate smoothly across gap columns while letting candle bodies stay crisp and unobstructed.

### MA (Moving Average)

```bash
sec kline 600036 --ma 5,20,60
```

Each MA period is rendered with a distinctive color and `•` marker:

| Period          | Color  | ANSI   |
| --------------- | ------ | ------ |
| ≤5 (short-term) | White  | `37;1` |
| ≤10 (medium)    | Yellow | `33`   |
| ≤30 (long)      | Cyan   | `36`   |
| >30 (very long) | Blue   | `34`   |

### Bollinger Bands

```bash
sec kline 600036 --boll 20,2.0
```

Three lines are overlaid:

| Line   | Character | Color  | Meaning        |
| ------ | --------- | ------ | -------------- |
| Middle | `─`       | Yellow | SMA(period)    |
| Upper  | `·`       | Cyan   | Middle + k × σ |
| Lower  | `·`       | Cyan   | Middle − k × σ |

### Legend

A colored legend row with the latest values is printed below the X-axis:

```text
 • MA5 93.86  • MA20 94.54  ─ MID20 94.54  · UP2.0 101.20  · LO2.0 87.88
```

## Rendering Techniques

### Color Convention

Consistent with the rest of `sec` (CLI tables and Desktop workbench), candlesticks and volume bars follow Chinese market **红涨绿跌**:

- Bullish (`close > open`): Red (`31`)
- Bearish (`close < open`): Green (`32`)
- Doji / flat (`close == open`): Yellow (`33`)

### 2x Vertical Sub-Row Resolution

Every chart row is divided into two vertical sub-rows (`2 × height`), giving 2x vertical precision by default without relying on terminal background colors:

| Upper Half | Lower Half | Default (Box-Drawing) | `--half-block` | Meaning                     |
| ---------- | ---------- | --------------------- | -------------- | --------------------------- |
| Body       | Body       | `┃` (U+2503)          | `█` (U+2588)   | Full candle body            |
| Wick       | Wick       | `│` (U+2502)          | `│` (U+2502)   | Full wick / shadow          |
| Body       | Wick       | `╿` (U+257F)          | `╿` (U+257F)   | Upper body + lower wick     |
| Wick       | Body       | `╽` (U+257D)          | `╽` (U+257D)   | Upper wick + lower body     |
| Body       | Empty      | `╹` (U+2579)          | `▀` (U+2580)   | Upper half body             |
| Empty      | Body       | `╻` (U+257B)          | `▄` (U+2584)   | Lower half body             |
| Wick       | Empty      | `╵` (U+2575)          | `╵` (U+2575)   | Upper half wick             |
| Empty      | Wick       | `╷` (U+2577)          | `╷` (U+2577)   | Lower half wick             |
| Doji       | —          | `┼`/`┴`/`┬`/`─`       | `┼`/`┴`/`┬`/`─` | Open == Close with wicks   |

Because box-drawing `┃` has built-in horizontal glyph padding, even dense 1-column-per-candle charts keep individual candles sharp and visually separated instead of fusing into solid blocks.

### Snug Right Y-Axis, Nice Ticks & Gridlines

- **Snug plot width:** The right-hand Y-axis spine (`│`/`├`) hugs the rightmost plotted candle closely rather than floating at the far edge of the terminal when candle count does not divide terminal width evenly.
- **Nice price ticks:** Y-axis bounds and intervals snap to clean round steps (`1 / 2 / 2.5 / 5 × 10^k`), with subtle dim dotted horizontal gridlines (`·`) connecting ticks across the plot area.
- **Latest close highlight:** The latest candle's closing price is highlighted in bold red/green/yellow directly on its row of the right Y-axis.
- **Full label width:** Y-axis width accounts for both minimum and maximum prices (including negative forward-adjusted prices like `-15.00`) as well as volume labels so labels are never truncated.

### Volume Subgraph

- Rendered directly below the price chart under a single `───┼ 成交量` divider (or `───┼ 均量` when downsampled), sharing the exact vertical axis spine and X-axis dates below.
- Uses Unicode eighth-blocks (`▁▂▃▄▅▆▇█`) for 8x vertical resolution per row (32 levels across 4 rows), color-coded to match each candle's direction, with `maxVol` (`万`/`亿`) and `0` ticks on the right axis.
- When downsampling merges consecutive bars (`K合1`), volume bars display per-bar average volume (`均量`) so an incomplete trailing group stays on the same scale as full groups.
- Automatically omitted when all volumes are zero.

### X-Axis Date Labels

- Anchored with `┬` tick marks along the bottom baseline (`───┬───┘`) and clamped inside the plot boundaries so edge labels are never clipped.
- Adaptive formatting:
  - Span ≤ 365 days: `MM/DD` at first label and month transitions, `DD` within the same month.
  - Span > 365 days: `YYYY/MM` at first label and year transitions, `MM/DD` within the same year.

### Width Detection, Auto-Fit & Paging

- **Width priority:** explicit `-W`/`--width` > live terminal size via `golang.org/x/term` (`term.GetSize`) > `$COLUMNS` > fallback `100`.
- **Auto-fit mode (default):** Picks uniform integer spacing `candleStep` (`1..3`) to fit the terminal comfortably. When there are more candles than plot columns, merges consecutive candles into uniform OHLCV groups (`N→M根, K合1`) and reports the merge factor in the chart header.
- **Paging mode (`--paging`):** Fixed 3-column spacing showing the most recent candles that fit on screen (`最近M/N根`).

### Edge Cases Handled

| Case                       | Behavior                                                      |
| -------------------------- | ------------------------------------------------------------- |
| Zero candles               | No output                                                     |
| Single candle              | Clean minimum plot width with date label and Y-axis           |
| All same price (range = 0) | 2% padding added to price range                               |
| Zero volume                | Blank volume pane omitted cleanly                             |
| Doji (`open == close`)     | Yellow `┼`/`┴`/`┬`/`─` preserving upper/lower wicks           |
| Negative prices (`qfq`)    | Full Y-axis width (no truncation) and negative overlay values |
| Very narrow terminals      | Safe clamping and compact multi-line header without panics    |
