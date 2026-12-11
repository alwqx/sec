package render

import (
	"bytes"
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var ansiRegexp = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiRegexp.ReplaceAllString(s, "")
}

func makeTestCandles(n int) []Candle {
	base := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	candles := make([]Candle, n)
	price := 40.0
	for i := 0; i < n; i++ {
		open := price
		delta := 0.45
		if i%3 == 0 {
			delta = -0.35
		}
		closePrice := open + delta
		high := max(open, closePrice) + 0.35
		low := min(open, closePrice) - 0.30
		candles[i] = Candle{
			Date:   base.AddDate(0, 0, i),
			Open:   open,
			Close:  closePrice,
			High:   high,
			Low:    low,
			Volume: int64(10000 + (i%7)*15000),
		}
		price = closePrice
	}
	return candles
}

func TestRenderEmpty(t *testing.T) {
	var buf bytes.Buffer
	err := Render(&buf, nil, DefaultConfig())
	require.NoError(t, err)
	require.Equal(t, "", buf.String())
}

func TestRenderSingleCandle(t *testing.T) {
	candles := makeTestCandles(1)
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 100
	err := Render(&buf, candles, cfg)
	require.NoError(t, err)

	plain := stripANSI(buf.String())
	require.NotEmpty(t, plain)
	require.Contains(t, plain, "01/05")
	require.Contains(t, plain, "2026-01-05")
}

func TestRenderMultipleCandlesAndSnugYAxis(t *testing.T) {
	// 56 candles (typical 90-calendar-day A-share kline) at 120 cols:
	// Y-axis must hug the rightmost candle closely without a 50-col empty chasm.
	candles := makeTestCandles(56)
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 120
	err := Render(&buf, candles, cfg)
	require.NoError(t, err)

	plain := stripANSI(buf.String())
	lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
	// Header (1) + price (20) + divider (1) + volume (4) + x-axis (1) + dates (1) = 28 lines
	require.Equal(t, 28, len(lines), "expected 28 lines, got %d", len(lines))

	// Check every line fits within configured width and Y-axis sits snugly next to the 56 candles.
	for idx, line := range lines {
		w := displayWidth(line)
		require.LessOrEqual(t, w, 120, "line %d exceeds width 120: %q", idx, line)
	}
	// Find the x-axis baseline row (index 26) and verify the corner '┘' is right after the 56-col plot (~col 58), not way out at col 111.
	axisCornerByteIdx := strings.IndexRune(lines[26], '┘')
	require.Greater(t, axisCornerByteIdx, 0)
	axisCornerCol := displayWidth(lines[26][:axisCornerByteIdx])
	require.Greater(t, axisCornerCol, 50)
	require.Less(t, axisCornerCol, 70, "Y-axis should be snug to the 56-candle plot, got col %d", axisCornerCol)
}

func TestRenderChineseRedUpGreenDown(t *testing.T) {
	candles := []Candle{
		{Date: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), Open: 10, Close: 15, High: 16, Low: 9, Volume: 10000},
		{Date: time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC), Open: 15, Close: 11, High: 16, Low: 10, Volume: 20000},
		{Date: time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC), Open: 12, Close: 12, High: 14, Low: 10, Volume: 15000},
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 80
	require.NoError(t, Render(&buf, candles, cfg))

	out := buf.String()
	// Bullish candle uses red, bearish uses green, doji uses yellow.
	require.Contains(t, out, ansiRed)
	require.Contains(t, out, ansiGreen)
	require.Contains(t, out, ansiYellow)
	require.Contains(t, stripANSI(out), "┼") // doji with upper and lower wicks
}

func TestRenderWithoutVolume(t *testing.T) {
	candles := makeTestCandles(10)
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Volume = false
	cfg.Width = 120
	err := Render(&buf, candles, cfg)
	require.NoError(t, err)

	plain := stripANSI(buf.String())
	lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
	// Header (1) + Height (20) + x-axis (1) + dates (1) = 23
	require.Equal(t, 23, len(lines), "expected 23 lines without volume, got %d", len(lines))
	require.NotContains(t, plain, "成交量")
}

func TestRenderHalfBlock(t *testing.T) {
	// Include a candle with no upper/lower wick so half-block top/bottom transitions emit ▀/▄.
	candles := []Candle{
		{Date: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), Open: 10.0, Close: 13.7, High: 13.7, Low: 10.0, Volume: 10000},
		{Date: time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC), Open: 13.5, Close: 11.2, High: 15.0, Low: 9.0, Volume: 20000},
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 80
	cfg.HalfBlock = true
	err := Render(&buf, candles, cfg)
	require.NoError(t, err)

	plain := stripANSI(buf.String())
	require.Contains(t, plain, "█")
	require.True(t, strings.Contains(plain, "▀") || strings.Contains(plain, "▄"), "expected half-block body glyph in %s", plain)
}

func TestRenderPagingShowsLatestAndAlignsOverlays(t *testing.T) {
	candles := makeTestCandles(50)
	ma := make([]float64, len(candles))
	for i, c := range candles {
		ma[i] = c.Close
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 80
	cfg.Paging = true
	cfg.Overlays = []OverlayLine{{Values: ma, Color: AnsiWhite, Label: "MA5"}}
	err := Render(&buf, candles, cfg)
	require.NoError(t, err)

	plain := stripANSI(buf.String())
	// Header should show latest candle date and paging note, not truncate to oldest candles.
	lastDate := candles[len(candles)-1].Date.Format("2006-01-02")
	require.Contains(t, plain, lastDate)
	require.Contains(t, plain, "最近")
	// Verify every line stays within Width=80 (overlays did not spill onto Y-axis).
	for _, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
		require.LessOrEqual(t, displayWidth(line), 80, "line overflowed 80 cols: %q", line)
	}
}

func TestAdaptiveDateFormatAndNoLeftClipping(t *testing.T) {
	// Span Jan → Feb with enough candles so month boundary and intra-month day labels both render.
	dates := []time.Time{
		time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 21, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 22, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 23, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 26, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 27, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 28, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 29, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 30, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 4, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 5, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 6, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 9, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC),
	}
	candles := make([]Candle, len(dates))
	for i, d := range dates {
		candles[i] = Candle{Date: d, Open: 40 + float64(i%3), Close: 41 + float64(i%3), High: 42 + float64(i%3), Low: 39 + float64(i%3), Volume: 10000}
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 120
	err := Render(&buf, candles, cfg)
	require.NoError(t, err)

	plain := stripANSI(buf.String())
	// First label must NOT have leading '0' clipped off (was "9/14" bug).
	require.Contains(t, plain, "01/20")
	// Should contain an intra-month day label without month prefix and a Feb month-boundary label.
	require.Contains(t, plain, "02/")
	lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
	dateLine := lines[len(lines)-1]
	// Check there's at least one 2-digit day label (not preceded by '/') on the date line.
	tokens := strings.Fields(dateLine)
	hasShortDay := false
	for _, tok := range tokens {
		if len(tok) == 2 {
			hasShortDay = true
			break
		}
	}
	require.True(t, hasShortDay, "expected intra-month DD label in %q", dateLine)
}

func TestMultiYearDateFormat(t *testing.T) {
	base := time.Date(2023, 1, 15, 0, 0, 0, 0, time.UTC)
	candles := make([]Candle, 36)
	for i := range candles {
		candles[i] = Candle{
			Date:   base.AddDate(0, i, 0),
			Open:   20 + float64(i)*0.5,
			Close:  20.5 + float64(i)*0.5,
			High:   21 + float64(i)*0.5,
			Low:    19.5 + float64(i)*0.5,
			Volume: 50000,
		}
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 120
	require.NoError(t, Render(&buf, candles, cfg))

	plain := stripANSI(buf.String())
	require.Contains(t, plain, "2023/01")
	require.Contains(t, plain, "2025/01")
}

func TestRenderNegativePricesYAxisNotTruncated(t *testing.T) {
	// Reproduces TODO.md:101: long qfq history where minLow is negative (-15.00) and maxHigh is small positive (5.00).
	candles := []Candle{
		{Date: time.Date(2005, 1, 5, 0, 0, 0, 0, time.UTC), Open: -14.5, Close: -13.0, High: -12.0, Low: -15.0, Volume: 10000},
		{Date: time.Date(2015, 1, 5, 0, 0, 0, 0, time.UTC), Open: -4.0, Close: -2.0, High: -1.0, Low: -5.0, Volume: 20000},
		{Date: time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC), Open: 3.0, Close: 4.5, High: 5.0, Low: 2.0, Volume: 30000},
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 80
	require.NoError(t, Render(&buf, candles, cfg))

	plain := stripANSI(buf.String())
	require.Contains(t, plain, "-15.00")
	require.Contains(t, plain, "5.00")
}

func TestRenderAllSamePrice(t *testing.T) {
	candles := []Candle{
		{Date: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), Open: 10.0, Close: 10.0, High: 10.0, Low: 10.0, Volume: 1000},
		{Date: time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC), Open: 10.0, Close: 10.0, High: 10.0, Low: 10.0, Volume: 2000},
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 80
	require.NoError(t, Render(&buf, candles, cfg))
	require.NotEmpty(t, buf.String())
}

func TestRenderZeroVolumeSkipsBlankVolumePane(t *testing.T) {
	candles := []Candle{
		{Date: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), Open: 40.0, Close: 41.0, High: 41.5, Low: 39.5, Volume: 0},
	}
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 80
	require.NoError(t, Render(&buf, candles, cfg))

	plain := stripANSI(buf.String())
	require.NotEmpty(t, plain)
	require.NotContains(t, plain, "成交量")
}

func TestPriceScaleMapping(t *testing.T) {
	sc := computePriceScale(0.0, 100.0, 10)
	require.Equal(t, 0, sc.row(sc.max, 10))
	require.Equal(t, 9, sc.row(sc.min, 10))
	require.Equal(t, 0, sc.subRow(sc.max, 20))
	require.Equal(t, 19, sc.subRow(sc.min, 20))
}

func TestScaleLabelWidthCoversMinAndMax(t *testing.T) {
	scPos := computePriceScale(1.0, 5.0, 20)
	scNeg := computePriceScale(-15.0, 5.0, 20)
	require.Greater(t, scNeg.labelWidth(), scPos.labelWidth())
	require.Equal(t, len("-15.00"), scNeg.labelWidth())
}

func TestScaleDecimalsAndTransitiveSelection(t *testing.T) {
	for _, tc := range []struct {
		low, high  float64
		rows, want int
	}{
		{10, 50, 20, 2},
		{40, 43, 20, 2},
		{0.10, 0.20, 20, 2},
		{0.098, 0.103, 20, 3},
		{1e-9, 2e-9, 20, 6},
		{5, 5, 20, 2},
	} {
		sc := computePriceScale(tc.low, tc.high, tc.rows)
		require.Equal(t, tc.want, sc.decimals, "%v-%v rows %d", tc.low, tc.high, tc.rows)
	}

	// Regression: on short charts (e.g. height=8, 0.1..2.4), a 1-interval candidate must never
	// overwrite a >=2-interval candidate even if utilization is higher.
	shortScale := computePriceScale(0.1, 2.4, 8)
	require.GreaterOrEqual(t, len(shortScale.ticks), 3, "short chart should retain interior ticks, got %v", shortScale.ticks)

	// Adjacent ticks must format to distinct strings.
	for _, span := range []float64{0.1, 0.05, 1, 0.3, 0.005} {
		sc := computePriceScale(0.1, 0.1+span, 20)
		for i := 1; i < len(sc.ticks); i++ {
			require.NotEqual(t, sc.formatPrice(sc.ticks[i-1]), sc.formatPrice(sc.ticks[i]), "span %v", span)
		}
	}
}

func TestCandleGlyph(t *testing.T) {
	require.Equal(t, '┃', candleGlyph(subBody, subBody, false))
	require.Equal(t, '█', candleGlyph(subBody, subBody, true))
	require.Equal(t, '│', candleGlyph(subWick, subWick, false))
	require.Equal(t, '╿', candleGlyph(subBody, subWick, false))
	require.Equal(t, '╽', candleGlyph(subWick, subBody, false))
	require.Equal(t, '╹', candleGlyph(subBody, subEmpty, false))
	require.Equal(t, '╻', candleGlyph(subEmpty, subBody, false))
	require.Equal(t, '▀', candleGlyph(subBody, subEmpty, true))
	require.Equal(t, '▄', candleGlyph(subEmpty, subBody, true))
	require.Equal(t, '╵', candleGlyph(subWick, subEmpty, false))
	require.Equal(t, '╷', candleGlyph(subEmpty, subWick, false))
	require.Equal(t, '╵', candleGlyph(subWick, subEmpty, true))
	require.Equal(t, '╷', candleGlyph(subEmpty, subWick, true))
}

func TestFormatVolume(t *testing.T) {
	require.Equal(t, "0", formatVolume(0))
	require.Equal(t, "9500", formatVolume(9500))
	require.Equal(t, "12.5万", formatVolume(125000))
	require.Equal(t, "1.25亿", formatVolume(125000000))
}

func TestMergeCandleGroup(t *testing.T) {
	group := []Candle{
		{Date: time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), Open: 40, Close: 41, High: 42, Low: 39, Volume: 1000},
		{Date: time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC), Open: 41, Close: 40, High: 43, Low: 38, Volume: 2000},
		{Date: time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC), Open: 40, Close: 42, High: 44, Low: 37, Volume: 3000},
	}
	c := mergeCandleGroup(group)
	require.Equal(t, time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC), c.Date)
	require.Equal(t, 40.0, c.Open)
	require.Equal(t, 42.0, c.Close)
	require.Equal(t, 44.0, c.High)
	require.Equal(t, 37.0, c.Low)
	require.Equal(t, int64(6000), c.Volume)
}

func TestDownsampleCandles(t *testing.T) {
	candles := makeTestCandles(20)
	result, groupSize := downsampleCandles(candles, 5)
	require.Equal(t, 4, groupSize)
	require.Equal(t, 5, len(result))

	noop, g := downsampleCandles(candles[:5], 10)
	require.Equal(t, 1, g)
	require.Equal(t, 5, len(noop))
}

func TestDownsampleTrailingIncompleteGroupUsesAverageVolume(t *testing.T) {
	// 17 identical-volume candles downsampled to max 5 -> groupSize=4 (4,4,4,4,1).
	// The 1-day trailing group must have the same per-bar average volume as the 4-day groups.
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]Candle, 17)
	for i := range candles {
		candles[i] = Candle{
			Date:   base.AddDate(0, 0, i),
			Open:   100,
			Close:  101,
			High:   102,
			Low:    99,
			Volume: 50000,
		}
	}
	merged, groupSize := downsampleCandles(candles, 5)
	require.Equal(t, 4, groupSize)
	require.Equal(t, 5, len(merged))
	require.Equal(t, int64(50000), merged[0].Volume)
	require.Equal(t, int64(50000), merged[4].Volume)

	// Rendered volume divider should label "均量" when downsampled.
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 24
	require.NoError(t, Render(&buf, candles, cfg))
	require.Contains(t, stripANSI(buf.String()), "均量")
}

func TestDownsampleHeaderAndYAxisCloseColorConsistent(t *testing.T) {
	// 20 candles downsampled to width 24 -> merged groups of 2+.
	// Construct the final merged group so group Open=100, group Close=110 (net UP / red),
	// while the very last raw candle opens at 115 and closes at 110 (raw day DOWN / green).
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]Candle, 20)
	for i := range candles {
		candles[i] = Candle{
			Date:   base.AddDate(0, 0, i),
			Open:   100,
			Close:  102,
			High:   103,
			Low:    99,
			Volume: 10000,
		}
	}
	// Make the last 2 raw candles (merged into the last bar) go 100->115 then 115->110.
	candles[18] = Candle{Date: base.AddDate(0, 0, 18), Open: 100, Close: 115, High: 116, Low: 99, Volume: 10000}
	candles[19] = Candle{Date: base.AddDate(0, 0, 19), Open: 115, Close: 110, High: 116, Low: 109, Volume: 10000}

	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 24
	require.NoError(t, Render(&buf, candles, cfg))

	out := buf.String()
	// Both header "收 110.00" and Y-axis latest close highlight must use bold red (matching the rightmost merged bar).
	require.Contains(t, out, ansiBoldRed+"收 110.00")
	require.Contains(t, out, ansiBoldRed+"├")
}

func TestLayoutConvergenceDoesNotOverwriteYAxis(t *testing.T) {
	// Older candles span 10..100 (2 decimals -> short label), while the most recent 25 candles
	// sit in 0.0001..0.0009 (6 decimals -> wider label). Under --paging, pass 1 shrinks the
	// price range and widens the Y-axis label; layout convergence must re-fit so candles never
	// overwrite the Y-axis spine.
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]Candle, 60)
	for i := 0; i < 35; i++ {
		candles[i] = Candle{Date: base.AddDate(0, 0, i), Open: 10, Close: 90, High: 100, Low: 10, Volume: 1000}
	}
	for i := 35; i < 60; i++ {
		v := 0.0001 + float64(i-35)*0.00003
		candles[i] = Candle{Date: base.AddDate(0, 0, i), Open: v, Close: v + 0.00001, High: v + 0.00002, Low: v - 0.00001, Volume: 2000}
	}

	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 60
	cfg.Paging = true
	require.NoError(t, Render(&buf, candles, cfg))

	plain := stripANSI(buf.String())
	lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
	// Locate the x-axis corner '┘' column and verify every price + volume row has an intact spine char there.
	cornerLineIdx := -1
	cornerCol := -1
	for i, line := range lines {
		if idx := strings.IndexRune(line, '┘'); idx >= 0 {
			cornerLineIdx = i
			cornerCol = displayWidth(line[:idx])
			break
		}
	}
	require.Greater(t, cornerLineIdx, 10)
	require.Greater(t, cornerCol, 10)

	// Every row from the first chart row down to cornerLineIdx-1 must have a spine char ('│', '├', or '┼') at cornerCol.
	// Skip header rows (find first row containing '├' at cornerCol).
	startRow := 0
	for i := 0; i < cornerLineIdx; i++ {
		if ch, ok := runeAtDisplayCol(lines[i], cornerCol); ok && (ch == '│' || ch == '├') {
			startRow = i
			break
		}
	}
	require.Less(t, startRow, 4)
	for r := startRow; r < cornerLineIdx; r++ {
		ch, ok := runeAtDisplayCol(lines[r], cornerCol)
		require.True(t, ok, "row %d shorter than spine col %d: %q", r, cornerCol, lines[r])
		require.True(t, ch == '│' || ch == '├' || ch == '┼', "row %d spine corrupted at col %d: got %q in %q", r, cornerCol, ch, lines[r])
	}
}

func runeAtDisplayCol(s string, target int) (rune, bool) {
	col := 0
	for _, r := range s {
		if col == target {
			return r, true
		}
		col += runeWidth(r)
	}
	return 0, false
}

func TestRender80ColKeepsHighLowCloseHeader(t *testing.T) {
	candles := makeTestCandles(59)
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Title = "日K · 不复权"
	cfg.Width = 80
	require.NoError(t, Render(&buf, candles, cfg))

	plain := stripANSI(buf.String())
	require.Contains(t, plain, "高 ")
	require.Contains(t, plain, "低 ")
	require.Contains(t, plain, "收 ")
	for _, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
		require.LessOrEqual(t, displayWidth(line), 80, "line exceeded 80 cols: %q", line)
	}
}

func TestScanCandlesSkipsLeadingNaN(t *testing.T) {
	candles := []Candle{
		{Open: math.NaN(), Close: math.NaN(), High: math.NaN(), Low: math.NaN(), Volume: 100},
		{Open: 10, Close: 12, High: 15, Low: 9, Volume: 500},
		{Open: 12, Close: 11, High: 14, Low: 8, Volume: 300},
	}
	minLow, maxHigh, maxVol, hasNeg := scanCandles(candles)
	require.Equal(t, 8.0, minLow)
	require.Equal(t, 15.0, maxHigh)
	require.Equal(t, int64(500), maxVol)
	require.False(t, hasNeg)
}

func TestRenderOverflowDownsampleAndOverlayAlignment(t *testing.T) {
	candles := makeTestCandles(200)
	ma20 := make([]float64, len(candles))
	sum := 0.0
	for i, c := range candles {
		sum += c.Close
		if i >= 19 {
			ma20[i] = sum / 20
			sum -= candles[i-19].Close
		}
	}

	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 80
	cfg.Overlays = []OverlayLine{{Values: ma20, Start: 19, Color: AnsiYellow, Label: "MA20"}}
	err := Render(&buf, candles, cfg)
	require.NoError(t, err)

	plain := stripANSI(buf.String())
	require.Contains(t, plain, "合1)")
	require.Contains(t, plain, "MA20")
	for _, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
		require.LessOrEqual(t, displayWidth(line), 80, "downsampled line exceeded width 80: %q", line)
	}
}

func TestRenderOverlaysExpandScaleAndShowValuesInLegend(t *testing.T) {
	candles := makeTestCandles(30)
	upper := make([]float64, len(candles))
	lower := make([]float64, len(candles))
	mid := make([]float64, len(candles))
	for i, c := range candles {
		if i >= 5 {
			mid[i] = c.Close
			upper[i] = c.High + 5.0
			lower[i] = c.Low - 5.0
		}
	}

	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 120
	cfg.Overlays = []OverlayLine{
		{Values: mid, Start: 5, Color: AnsiYellow, Label: "MID20", Style: '─'},
		{Values: upper, Start: 5, Color: AnsiCyan, Label: "UP2.0", Style: '·'},
		{Values: lower, Start: 5, Color: AnsiCyan, Label: "LO2.0", Style: '·'},
	}
	require.NoError(t, Render(&buf, candles, cfg))

	plain := stripANSI(buf.String())
	require.Contains(t, plain, "MID20")
	require.Contains(t, plain, "UP2.0")
	require.Contains(t, plain, "LO2.0")
	// Scale should accommodate the expanded Bollinger upper bound (+5 above candle highs).
	lastUpper := fmt.Sprintf("%.2f", upper[len(upper)-1])
	require.Contains(t, plain, lastUpper)
}

func TestRenderVeryNarrowWidthDoesNotPanic(t *testing.T) {
	candles := makeTestCandles(40)
	var buf bytes.Buffer
	cfg := DefaultConfig()
	cfg.Width = 30
	cfg.Height = 6
	require.NoError(t, Render(&buf, candles, cfg))
	plain := stripANSI(buf.String())
	require.NotEmpty(t, plain)
	for _, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
		require.LessOrEqual(t, displayWidth(line), 30, "narrow line exceeded 30 cols: %q", line)
	}
}
