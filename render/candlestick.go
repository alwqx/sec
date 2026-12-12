package render

import (
	"io"
	"math"
	"time"
)

// Candle represents a single OHLCV candlestick data point.
type Candle struct {
	Date   time.Time
	Open   float64
	Close  float64
	High   float64
	Low    float64
	Volume int64
}

// OverlayLine defines an indicator line to overlay on the candlestick chart.
type OverlayLine struct {
	Values []float64 // one per candle
	Start  int       // optional first valid index (0 uses legacy >0 sentinel for warmup)
	Color  string    // ANSI foreground color
	Label  string    // legend label
	Style  rune      // marker char, default '•'
}

// CandlestickConfig holds configuration for candlestick chart rendering.
type CandlestickConfig struct {
	Title     string        // optional chart title prefix (e.g. "日K · 不复权")
	Width     int           // target width in columns, 0 = auto-detect terminal width
	Height    int           // price chart height in rows, default 20
	Volume    bool          // show volume subgraph below the chart
	Paging    bool          // fixed candle spacing showing the latest candles that fit
	HalfBlock bool          // render thicker half-block bodies (█/▀/▄) instead of box-drawing (┃/╹/╻)
	Overlays  []OverlayLine // indicator lines to overlay on the chart
}

// DefaultConfig returns a sensible default configuration.
func DefaultConfig() CandlestickConfig {
	return CandlestickConfig{
		Width:  0,
		Height: 20,
		Volume: true,
	}
}

const (
	defaultChartHeight = 20
	maxAutoCandleStep  = 3
	pagingCandleStep   = 3
	minPlotAreaCols    = 12
	maxLayoutPasses    = 4
)

func volumeTitle(groupSize int) string {
	if groupSize > 1 {
		return "均量"
	}
	return "成交量"
}

// Render renders a terminal candlestick chart to w.
func Render(w io.Writer, candles []Candle, cfg CandlestickConfig) error {
	if len(candles) == 0 {
		return nil
	}

	chartHeight := cfg.Height
	if chartHeight <= 0 {
		chartHeight = defaultChartHeight
	}
	volHeight := 0
	if cfg.Volume {
		volHeight = 4
		if chartHeight < 10 {
			volHeight = 3
		}
	}

	termWidth := detectWidth(w, cfg.Width)
	leftPad := 1
	rightPad := 1

	// Provisional bounds for initial Y-axis width estimate.
	initMin, initMax, initMaxVol, hasNeg := scanCandles(candles)
	initScale := computePriceScale(initMin, initMax, chartHeight)
	labelWidth := initScale.labelWidth(candles[len(candles)-1].Close)
	if cfg.Volume && initMaxVol > 0 {
		labelWidth = max(labelWidth, displayWidth(volumeTitle(1)), displayWidth(formatVolume(initMaxVol)))
	}

	maxPlotCols := max(10, termWidth-leftPad-rightPad-2-labelWidth)

	var (
		displayCandles []Candle
		overlays       []preparedOverlay
		scale          priceScale
		maxVol         int64
		showVolume     bool
		candleStep     int
		groupSize      int
		sliceStart     int
		sliceEnd       int
	)

	fit := func(availPlotCols int) {
		if cfg.Paging {
			candleStep = pagingCandleStep
			if availPlotCols < candleStep {
				candleStep = 1
			}
			perPage := max(1, availPlotCols/candleStep)
			sliceEnd = len(candles)
			sliceStart = max(0, len(candles)-perPage)
			displayCandles = candles[sliceStart:sliceEnd]
			groupSize = 1
		} else {
			sliceStart = 0
			sliceEnd = len(candles)
			if len(candles) > availPlotCols {
				displayCandles, groupSize = downsampleCandles(candles, availPlotCols)
			} else {
				displayCandles = candles
				groupSize = 1
			}
			candleStep = min(maxAutoCandleStep, max(1, availPlotCols/len(displayCandles)))
		}

		overlays = prepareOverlays(cfg.Overlays, len(candles), sliceStart, sliceEnd, groupSize, hasNeg)

		minLow, maxHigh, mv, _ := scanCandles(displayCandles)
		for _, ol := range overlays {
			for i, v := range ol.values {
				if !ol.valid[i] {
					continue
				}
				if v < minLow {
					minLow = v
				}
				if v > maxHigh {
					maxHigh = v
				}
			}
		}

		maxVol = mv
		showVolume = cfg.Volume && maxVol > 0
		scale = computePriceScale(minLow, maxHigh, chartHeight)
		labelWidth = scale.labelWidth(displayCandles[len(displayCandles)-1].Close)
		if showVolume {
			labelWidth = max(labelWidth, displayWidth(volumeTitle(groupSize)), displayWidth(formatVolume(maxVol)))
		}
	}

	// Converge layout monotonically: only tighten maxPlotCols when labelWidth grows,
	// guaranteeing len(displayCandles)*candleStep <= maxPlotCols upon exit.
	for pass := 0; pass < maxLayoutPasses; pass++ {
		fit(maxPlotCols)
		newMaxPlotCols := max(10, termWidth-leftPad-rightPad-2-labelWidth)
		if newMaxPlotCols >= maxPlotCols || len(displayCandles)*candleStep <= newMaxPlotCols {
			if newMaxPlotCols < maxPlotCols {
				maxPlotCols = newMaxPlotCols
			}
			break
		}
		maxPlotCols = newMaxPlotCols
		if pass == maxLayoutPasses-1 {
			fit(maxPlotCols)
		}
	}

	neededCols := len(displayCandles) * candleStep
	minCols := min(maxPlotCols, minPlotAreaCols)
	plotCols := min(maxPlotCols, max(neededCols, minCols))
	plotLeft := leftPad
	axisCol := plotLeft + plotCols + rightPad
	labelCol := axisCol + 2
	canvasCols := labelCol + labelWidth

	var divRow, baseRow, labelRow int
	if showVolume {
		divRow = chartHeight
		baseRow = divRow + 1 + volHeight
		labelRow = baseRow + 1
	} else {
		baseRow = chartHeight
		labelRow = baseRow + 1
	}
	canvasRows := labelRow + 1

	layout := &chartLayout{
		termWidth:    termWidth,
		chartHeight:  chartHeight,
		volHeight:    volHeight,
		showVolume:   showVolume,
		halfBlock:    cfg.HalfBlock,
		leftPad:      leftPad,
		plotLeft:     plotLeft,
		plotCols:     plotCols,
		axisCol:      axisCol,
		labelCol:     labelCol,
		labelWidth:   labelWidth,
		candleStep:   candleStep,
		groupSize:    groupSize,
		sliceStart:   sliceStart,
		sliceEnd:     sliceEnd,
		totalCandles: len(candles),
		candles:      displayCandles,
		rawCandles:   candles,
		overlays:     overlays,
		scale:        scale,
		maxVol:       maxVol,
		title:        cfg.Title,
	}

	layout.writeHeader(w)

	cv := newCanvas(canvasRows, canvasCols)
	layout.drawGridlines(cv)
	layout.drawYAxis(cv)
	bodyMask := layout.drawCandles(cv)
	layout.drawOverlays(cv, bodyMask)
	if showVolume {
		layout.drawVolumeSection(cv, divRow)
	}
	layout.drawXAxis(cv, baseRow, labelRow)
	cv.writeTo(w)

	layout.writeLegend(w)
	return nil
}

func scanCandles(candles []Candle) (minLow, maxHigh float64, maxVol int64, hasNegative bool) {
	minLow = math.Inf(1)
	maxHigh = math.Inf(-1)
	for _, c := range candles {
		for _, v := range []float64{c.Low, c.High, c.Open, c.Close} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			if v < minLow {
				minLow = v
			}
			if v > maxHigh {
				maxHigh = v
			}
			if v < 0 {
				hasNegative = true
			}
		}
		if c.Volume > maxVol {
			maxVol = c.Volume
		}
	}
	if math.IsInf(minLow, 1) || math.IsInf(maxHigh, -1) {
		return 0, 0, maxVol, false
	}
	return minLow, maxHigh, maxVol, hasNegative
}
