package render

import (
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

type subState uint8

const (
	subEmpty subState = iota
	subWick
	subBody
)

var volBlocks = [8]rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

type chartLayout struct {
	termWidth    int
	chartHeight  int
	volHeight    int
	showVolume   bool
	halfBlock    bool
	leftPad      int
	plotLeft     int
	plotCols     int
	axisCol      int
	labelCol     int
	labelWidth   int
	candleStep   int
	groupSize    int
	sliceStart   int
	sliceEnd     int
	totalCandles int
	candles      []Candle
	rawCandles   []Candle
	overlays     []preparedOverlay
	scale        priceScale
	maxVol       int64
	title        string
}

func (l *chartLayout) candleCol(i int) int {
	return l.plotLeft + i*l.candleStep + (l.candleStep-1)/2
}

func candleColor(c Candle) (normal, bold string) {
	switch {
	case c.Close > c.Open:
		return ansiRed, ansiBoldRed
	case c.Close < c.Open:
		return ansiGreen, ansiBoldGrn
	default:
		return ansiYellow, ansiBoldYel
	}
}

func candleGlyph(top, bot subState, halfBlock bool) rune {
	switch {
	case top == subEmpty && bot == subEmpty:
		return ' '
	case top == subBody && bot == subBody:
		if halfBlock {
			return '█'
		}
		return '┃'
	case top == subWick && bot == subWick:
		return '│'
	case top == subBody && bot == subWick:
		return '╿'
	case top == subWick && bot == subBody:
		return '╽'
	case top == subBody && bot == subEmpty:
		if halfBlock {
			return '▀'
		}
		return '╹'
	case top == subEmpty && bot == subBody:
		if halfBlock {
			return '▄'
		}
		return '╻'
	case top == subWick && bot == subEmpty:
		return '╵'
	case top == subEmpty && bot == subWick:
		return '╷'
	default:
		return ' '
	}
}

func (l *chartLayout) drawGridlines(cv *canvas) {
	used := make([]bool, l.chartHeight)
	for _, t := range l.scale.ticks {
		row := l.scale.row(t, l.chartHeight)
		if row < 0 || row >= l.chartHeight || used[row] {
			continue
		}
		used[row] = true
		for col := l.plotLeft; col < l.axisCol-1; col++ {
			if (col-l.plotLeft)%2 == 0 {
				cv.set(row, col, '·', ansiDim)
			}
		}
	}
}

func (l *chartLayout) drawYAxis(cv *canvas) {
	for row := 0; row < l.chartHeight; row++ {
		cv.set(row, l.axisCol, '│', ansiDim)
	}

	last := l.candles[len(l.candles)-1]
	lastRow := l.scale.row(last.Close, l.chartHeight)

	used := make([]bool, l.chartHeight)
	for _, t := range l.scale.ticks {
		row := l.scale.row(t, l.chartHeight)
		if row < 0 || row >= l.chartHeight || used[row] || row == lastRow {
			continue
		}
		used[row] = true
		cv.set(row, l.axisCol, '├', ansiDim)
		label := fmt.Sprintf("%*s", l.labelWidth, l.scale.formatPrice(t))
		cv.setString(row, l.labelCol, label, ansiDim)
	}

	// Highlight latest close price right on the Y-axis.
	if lastRow >= 0 && lastRow < l.chartHeight {
		_, bold := candleColor(last)
		cv.set(lastRow, l.axisCol, '├', bold)
		label := fmt.Sprintf("%*s", l.labelWidth, l.scale.formatPrice(last.Close))
		cv.setString(lastRow, l.labelCol, label, bold)
	}
}

func (l *chartLayout) drawCandles(cv *canvas) [][]bool {
	bodyMask := make([][]bool, l.chartHeight)
	for r := range bodyMask {
		bodyMask[r] = make([]bool, cv.cols)
	}

	subRows := l.chartHeight * 2
	for i, c := range l.candles {
		col := l.candleCol(i)
		if col < l.plotLeft || col >= l.axisCol {
			continue
		}
		high := max(c.High, max(c.Open, c.Close))
		low := min(c.Low, min(c.Open, c.Close))

		highSub := l.scale.subRow(high, subRows)
		lowSub := l.scale.subRow(low, subRows)
		openSub := l.scale.subRow(c.Open, subRows)
		closeSub := l.scale.subRow(c.Close, subRows)
		bodyTop := min(openSub, closeSub)
		bodyBot := max(openSub, closeSub)

		fg, _ := candleColor(c)
		isDoji := c.Open == c.Close

		startRow := highSub / 2
		endRow := lowSub / 2
		for r := startRow; r <= endRow; r++ {
			if isDoji && r == bodyTop/2 {
				hasUp := highSub < bodyTop
				hasDown := lowSub > bodyBot
				var ch rune
				switch {
				case hasUp && hasDown:
					ch = '┼'
				case hasUp:
					ch = '┴'
				case hasDown:
					ch = '┬'
				default:
					ch = '─'
				}
				cv.set(r, col, ch, fg)
				bodyMask[r][col] = true
				continue
			}

			sTop := stateAtSubRow(2*r, highSub, lowSub, bodyTop, bodyBot, isDoji)
			sBot := stateAtSubRow(2*r+1, highSub, lowSub, bodyTop, bodyBot, isDoji)
			ch := candleGlyph(sTop, sBot, l.halfBlock)
			if ch != ' ' {
				cv.set(r, col, ch, fg)
				if sTop == subBody || sBot == subBody {
					bodyMask[r][col] = true
				}
			}
		}
	}
	return bodyMask
}

func stateAtSubRow(sr, highSub, lowSub, bodyTop, bodyBot int, isDoji bool) subState {
	if sr < highSub || sr > lowSub {
		return subEmpty
	}
	if !isDoji && sr >= bodyTop && sr <= bodyBot {
		return subBody
	}
	return subWick
}

func (l *chartLayout) drawOverlays(cv *canvas, bodyMask [][]bool) {
	if len(l.overlays) == 0 {
		return
	}
	n := len(l.candles)
	for _, ol := range l.overlays {
		limit := min(len(ol.values), n)
		for i := 0; i < limit; i++ {
			if !ol.valid[i] {
				continue
			}
			col := l.candleCol(i)
			row := l.scale.row(ol.values[i], l.chartHeight)
			if row >= 0 && row < l.chartHeight && col >= l.plotLeft && col < l.axisCol {
				if l.candleStep == 1 || !bodyMask[row][col] {
					cv.set(row, col, ol.style, ol.color)
				}
			}
			// Interpolate across gap columns between consecutive valid points for smooth lines.
			if l.candleStep >= 2 && i > 0 && ol.valid[i-1] {
				prevCol := l.candleCol(i - 1)
				v0 := ol.values[i-1]
				v1 := ol.values[i]
				spanCols := float64(col - prevCol)
				for c := prevCol + 1; c < col; c++ {
					t := float64(c-prevCol) / spanCols
					v := v0 + (v1-v0)*t
					r := l.scale.row(v, l.chartHeight)
					if r >= 0 && r < l.chartHeight && c >= l.plotLeft && c < l.axisCol {
						cv.set(r, c, ol.style, ol.color)
					}
				}
			}
		}
	}
}

func (l *chartLayout) drawVolumeSection(cv *canvas, divRow int) {
	// Horizontal divider between price chart and volume subgraph.
	for col := l.plotLeft; col < l.axisCol; col++ {
		cv.set(divRow, col, '─', ansiDim)
	}
	cv.set(divRow, l.axisCol, '┼', ansiDim)
	cv.setString(divRow, l.labelCol, volumeTitle(l.groupSize), ansiDim)

	volStart := divRow + 1
	// Spine + scale labels.
	for r := 0; r < l.volHeight; r++ {
		cv.set(volStart+r, l.axisCol, '│', ansiDim)
	}
	cv.set(volStart, l.axisCol, '├', ansiDim)
	cv.setString(volStart, l.labelCol, formatVolume(l.maxVol), ansiDim)
	if l.volHeight >= 2 {
		botRow := volStart + l.volHeight - 1
		cv.set(botRow, l.axisCol, '├', ansiDim)
		cv.setString(botRow, l.labelCol, "0", ansiDim)
	}

	// Eighth-block color-coded volume bars (8 levels per row).
	totalLevels := float64(l.volHeight * 8)
	for i, c := range l.candles {
		if c.Volume <= 0 {
			continue
		}
		col := l.candleCol(i)
		if col < l.plotLeft || col >= l.axisCol {
			continue
		}
		units := int(math.Round(float64(c.Volume) / float64(l.maxVol) * totalLevels))
		if units == 0 {
			units = 1
		}
		if units > l.volHeight*8 {
			units = l.volHeight * 8
		}
		fullRows := units / 8
		rem := units % 8
		fg, _ := candleColor(c)

		for j := 0; j < fullRows; j++ {
			row := volStart + l.volHeight - 1 - j
			cv.set(row, col, '█', fg)
		}
		if rem > 0 {
			row := volStart + l.volHeight - 1 - fullRows
			if row >= volStart {
				cv.set(row, col, volBlocks[rem-1], fg)
			}
		}
	}
}

func (l *chartLayout) drawXAxis(cv *canvas, baseRow, labelRow int) {
	for col := l.plotLeft; col < l.axisCol; col++ {
		cv.set(baseRow, col, '─', ansiDim)
	}
	cv.set(baseRow, l.axisCol, '┘', ansiDim)

	n := len(l.candles)
	if n == 0 {
		return
	}

	multiYear := l.candles[n-1].Date.Sub(l.candles[0].Date) > 365*24*time.Hour
	maxLabelW := 5
	if multiYear {
		maxLabelW = 7
	}
	minGap := 2
	usableWidth := l.axisCol - l.plotLeft
	maxLabels := max(1, usableWidth/(maxLabelW+minGap+2))

	// Pick candidate indices evenly spaced from 0 to n-1.
	step := max(1, (n+maxLabels-1)/maxLabels)
	indices := make([]int, 0, maxLabels+1)
	for i := 0; i < n; i += step {
		indices = append(indices, i)
	}
	// Only append the final candle tick if it won't bunch up right against the previous tick.
	if n > 1 && indices[len(indices)-1] != n-1 {
		lastIdx := indices[len(indices)-1]
		if l.candleCol(n-1)-l.candleCol(lastIdx) >= max(maxLabelW+minGap, step*l.candleStep/2) {
			indices = append(indices, n-1)
		}
	}

	lastMonth := -1
	lastYear := -1
	prevEnd := l.plotLeft - minGap

	for idxPos, i := range indices {
		d := l.candles[i].Date
		var label string
		if multiYear {
			yr := d.Year()
			if yr != lastYear {
				label = d.Format("2006/01")
			} else {
				label = d.Format("01/02")
			}
		} else {
			m := int(d.Month())
			if m != lastMonth {
				label = d.Format("01/02")
			} else {
				label = d.Format("02")
			}
		}

		col := l.candleCol(i)
		lw := len(label)
		startCol := col - lw/2
		if startCol < l.plotLeft {
			startCol = l.plotLeft
		}
		if startCol+lw > l.axisCol {
			startCol = l.axisCol - lw
		}
		if startCol < l.plotLeft {
			continue
		}

		// If this is the trailing last-candle label and it collides with the previous label,
		// simply skip it rather than overlapping.
		if idxPos > 0 && startCol < prevEnd+minGap {
			continue
		}

		cv.set(baseRow, col, '┬', ansiDim)
		cv.setString(labelRow, startCol, label, ansiDim)
		prevEnd = startCol + lw
		lastMonth = int(d.Month())
		lastYear = d.Year()
	}
}

func (l *chartLayout) writeHeader(w io.Writer) {
	firstRaw := l.rawCandles[l.sliceStart]
	lastRaw := l.rawCandles[l.sliceEnd-1]
	lastBar := l.candles[len(l.candles)-1]

	// Compute exact high/low across the displayed slice.
	hi, lo := l.candles[0].High, l.candles[0].Low
	for _, c := range l.candles {
		if c.High > hi {
			hi = c.High
		}
		if c.Low < lo {
			lo = c.Low
		}
	}

	dateRange := firstRaw.Date.Format("2006-01-02")
	if l.sliceEnd-l.sliceStart > 1 {
		dateRange += " ~ " + lastRaw.Date.Format("2006-01-02")
	}
	shortDateRange := firstRaw.Date.Format("01/02")
	if l.sliceEnd-l.sliceStart > 1 {
		shortDateRange += "~" + lastRaw.Date.Format("01/02")
	}

	var countNote string
	switch {
	case l.groupSize > 1:
		countNote = fmt.Sprintf("(%d→%d根, %d合1)", l.sliceEnd-l.sliceStart, len(l.candles), l.groupSize)
	case l.sliceStart > 0:
		countNote = fmt.Sprintf("(最近%d/%d根)", len(l.candles), l.totalCandles)
	default:
		countNote = fmt.Sprintf("(%d根)", len(l.candles))
	}

	pad := strings.Repeat(" ", l.leftPad)
	avail := l.termWidth - l.leftPad

	prefixPlain := dateRange + " " + countNote
	prefixStyled := ansiDim + prefixPlain + ansiReset
	if l.title != "" {
		candPlain := l.title + " · " + prefixPlain
		if displayWidth(candPlain) <= avail {
			prefixPlain = candPlain
			prefixStyled = ansiBold + l.title + ansiReset + ansiDim + " · " + dateRange + " " + countNote + ansiReset
		}
	}
	if displayWidth(prefixPlain) > avail {
		shortCand := shortDateRange + " " + countNote
		if displayWidth(shortCand) <= avail {
			prefixPlain = shortCand
			prefixStyled = ansiDim + prefixPlain + ansiReset
		} else {
			prefixPlain = shortDateRange
			prefixStyled = ansiDim + prefixPlain + ansiReset
		}
	}

	// Period change from displayed slice's first open to latest close.
	var pctPlain, pctStyled string
	if firstRaw.Open > 0 {
		pct := (lastBar.Close - firstRaw.Open) / firstRaw.Open * 100
		pctPlain = fmt.Sprintf(" (%+.2f%%)", pct)
		var pctColor string
		switch {
		case pct > 0:
			pctColor = ansiBoldRed
		case pct < 0:
			pctColor = ansiBoldGrn
		default:
			pctColor = ansiDim
		}
		pctStyled = pctColor + pctPlain + ansiReset
	}

	// Match the rightmost plotted candle's color so header "收" and Y-axis highlight never disagree.
	_, lastBold := candleColor(lastBar)
	hiStr := l.scale.formatPrice(hi)
	loStr := l.scale.formatPrice(lo)
	closeStr := l.scale.formatPrice(lastBar.Close)

	statsPlain := fmt.Sprintf("高 %s  低 %s  收 %s%s", hiStr, loStr, closeStr, pctPlain)
	statsStyled := fmt.Sprintf("%s高 %s  低 %s  %s收 %s%s%s",
		ansiDim, hiStr, loStr, lastBold, closeStr, ansiReset, pctStyled)
	if displayWidth(statsPlain) > avail {
		compactPlain := fmt.Sprintf("收 %s%s", closeStr, pctPlain)
		compactStyled := fmt.Sprintf("%s收 %s%s%s", lastBold, closeStr, ansiReset, pctStyled)
		if displayWidth(compactPlain) <= avail {
			statsPlain = compactPlain
			statsStyled = compactStyled
		} else {
			statsPlain = fmt.Sprintf("收 %s", closeStr)
			statsStyled = fmt.Sprintf("%s收 %s%s", lastBold, closeStr, ansiReset)
		}
	}

	legendPlain := "红涨/绿跌"
	legendStyled := ansiRed + "红涨" + ansiReset + ansiDim + "/" + ansiReset + ansiGreen + "绿跌" + ansiReset

	// Prefer keeping prefix + stats on one line; when that doesn't fit (e.g. 80-col terminals),
	// put stats on a clean second header line so core High/Low/Close figures are never silently dropped.
	if displayWidth(prefixPlain)+2+displayWidth(statsPlain) <= avail {
		linePlain := prefixPlain + "  " + statsPlain
		lineStyled := prefixStyled + "  " + statsStyled
		if displayWidth(linePlain)+2+displayWidth(legendPlain) <= avail {
			lineStyled += "  " + legendStyled
		}
		fmt.Fprintln(w, pad+lineStyled)
		return
	}

	line1 := prefixStyled
	if displayWidth(prefixPlain)+2+displayWidth(legendPlain) <= avail {
		line1 += "  " + legendStyled
	}
	fmt.Fprintln(w, pad+line1)
	if displayWidth(statsPlain) <= avail {
		fmt.Fprintln(w, pad+statsStyled)
	}
}

func (l *chartLayout) writeLegend(w io.Writer) {
	if len(l.overlays) == 0 {
		return
	}
	var sb strings.Builder
	sb.WriteString(strings.Repeat(" ", l.leftPad))
	curW := l.leftPad
	for i, ol := range l.overlays {
		valStr := ""
		for j := len(ol.values) - 1; j >= 0; j-- {
			if ol.valid[j] {
				valStr = " " + l.scale.formatPrice(ol.values[j])
				break
			}
		}
		plain := fmt.Sprintf("%c %s%s", ol.style, ol.label, valStr)
		sep := ""
		if i > 0 {
			sep = "  "
		}
		if curW+len(sep)+displayWidth(plain) > l.termWidth && curW > l.leftPad {
			sb.WriteByte('\n')
			sb.WriteString(strings.Repeat(" ", l.leftPad))
			curW = l.leftPad
			sep = ""
		}
		sb.WriteString(sep)
		if ol.color != "" {
			sb.WriteString(ol.color)
		}
		sb.WriteString(plain)
		if ol.color != "" {
			sb.WriteString(ansiReset)
		}
		curW += len(sep) + displayWidth(plain)
	}
	fmt.Fprintln(w, sb.String())
}
