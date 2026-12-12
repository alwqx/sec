package render

import (
	"fmt"
	"math"
	"strconv"
)

type priceScale struct {
	min      float64
	max      float64
	step     float64
	ticks    []float64
	decimals int
}

type scaleCandidate struct {
	step  float64
	lo    float64
	hi    float64
	nInt  int
	util  float64
	score float64
}

func computePriceScale(minVal, maxVal float64, chartHeight int) priceScale {
	if math.IsNaN(minVal) || math.IsInf(minVal, 0) {
		minVal = 0
	}
	if math.IsNaN(maxVal) || math.IsInf(maxVal, 0) {
		maxVal = minVal
	}
	if maxVal < minVal {
		minVal, maxVal = maxVal, minVal
	}

	span := maxVal - minVal
	if span <= 0 {
		pad := math.Abs(maxVal) * 0.02
		if pad == 0 {
			pad = 1.0
		}
		minVal -= pad
		maxVal += pad
		span = maxVal - minVal
	}

	if chartHeight <= 1 {
		dec := decimalsForStep(span)
		return priceScale{
			min:      minVal,
			max:      maxVal,
			step:     span,
			ticks:    []float64{maxVal},
			decimals: dec,
		}
	}

	maxIntervals := max(2, (chartHeight-1)/3)
	targetIntervals := min(maxIntervals, max(2, chartHeight/4))
	rawStep := span / float64(targetIntervals)
	mag := math.Pow(10, math.Floor(math.Log10(rawStep)))

	multipliers := []float64{0.5, 1, 2, 2.5, 5, 10, 20}
	var best *scaleCandidate
	for _, m := range multipliers {
		step := m * mag
		if step <= 0 {
			continue
		}
		lo := math.Floor(minVal/step+1e-9) * step
		hi := math.Ceil(maxVal/step-1e-9) * step
		nInt := int(math.Round((hi - lo) / step))
		if nInt < 1 || nInt > maxIntervals || hi <= lo {
			continue
		}
		util := span / (hi - lo)
		score := util - 0.02*float64(absInt(nInt-targetIntervals))
		c := scaleCandidate{step: step, lo: lo, hi: hi, nInt: nInt, util: util, score: score}
		if best == nil || betterScaleCandidate(c, *best) {
			cand := c
			best = &cand
		}
	}

	if best == nil {
		best = &scaleCandidate{
			step: rawStep,
			lo:   minVal,
			hi:   maxVal,
			nInt: max(1, targetIntervals),
			util: 1,
		}
	}

	ticks := make([]float64, 0, best.nInt+1)
	for i := 0; i <= best.nInt; i++ {
		v := best.lo + float64(i)*best.step
		if math.Abs(v) < best.step*1e-9 {
			v = 0
		}
		ticks = append(ticks, v)
	}

	lo := best.lo
	hi := best.hi
	if math.Abs(lo) < best.step*1e-9 {
		lo = 0
	}
	if math.Abs(hi) < best.step*1e-9 {
		hi = 0
	}

	dec := decimalsForStep(best.step)
	return priceScale{
		min:      lo,
		max:      hi,
		step:     best.step,
		ticks:    ticks,
		decimals: dec,
	}
}

// betterScaleCandidate defines a strict, transitive ordering over scale candidates:
// always prefer >= 2 intervals over 1 interval, then higher score, then finer step.
func betterScaleCandidate(c, best scaleCandidate) bool {
	if (c.nInt >= 2) != (best.nInt >= 2) {
		return c.nInt >= 2
	}
	if c.score != best.score {
		return c.score > best.score
	}
	return c.step < best.step
}

func (s priceScale) subRow(price float64, subRows int) int {
	if subRows <= 1 {
		return 0
	}
	span := s.max - s.min
	if span <= 0 {
		return subRows / 2
	}
	ratio := (price - s.min) / span
	sr := (subRows - 1) - int(math.Round(ratio*float64(subRows-1)))
	if sr < 0 {
		return 0
	}
	if sr >= subRows {
		return subRows - 1
	}
	return sr
}

// row maps a price to the exact physical row where its sub-row lands.
func (s priceScale) row(price float64, rows int) int {
	if rows <= 1 {
		return 0
	}
	return s.subRow(price, rows*2) / 2
}

func (s priceScale) formatPrice(price float64) string {
	if math.Abs(price) < 0.5*math.Pow(10, -float64(s.decimals)) {
		price = 0
	}
	return fmt.Sprintf("%.*f", s.decimals, price)
}

func (s priceScale) labelWidth(extraPrices ...float64) int {
	maxW := 0
	for _, t := range s.ticks {
		if w := len(s.formatPrice(t)); w > maxW {
			maxW = w
		}
	}
	for _, p := range extraPrices {
		if w := len(s.formatPrice(p)); w > maxW {
			maxW = w
		}
	}
	return maxW
}

// decimalsForStep returns how many decimal places are needed to represent step cleanly
// (at least 2, at most 6).
func decimalsForStep(step float64) int {
	if step <= 0 || math.IsNaN(step) || math.IsInf(step, 0) {
		return 2
	}
	d := max(int(math.Ceil(-math.Log10(step))), 2)
	if d > 6 {
		return 6
	}
	// Handle steps like 0.025 where ceil(-log10(0.025)) == 2 but 3 decimals are needed.
	for d < 6 {
		scaled := step * math.Pow(10, float64(d))
		if math.Abs(scaled-math.Round(scaled)) < 1e-4 {
			break
		}
		d++
	}
	return d
}

// formatVolume formats volume compactly in Chinese units (万 / 亿).
func formatVolume(v int64) string {
	if v < 0 {
		v = 0
	}
	fv := float64(v)
	switch {
	case fv >= 1e10:
		return fmt.Sprintf("%.0f亿", fv/1e8)
	case fv >= 1e9:
		return fmt.Sprintf("%.1f亿", fv/1e8)
	case fv >= 1e8:
		return fmt.Sprintf("%.2f亿", fv/1e8)
	case fv >= 1e7:
		return fmt.Sprintf("%.0f万", fv/1e4)
	case fv >= 1e4:
		return fmt.Sprintf("%.1f万", fv/1e4)
	default:
		return strconv.FormatInt(v, 10)
	}
}

// downsampleCandles merges consecutive candles into at most maxCandles uniform groups.
// Merged bars store per-bar average volume so an incomplete trailing group stays on the
// exact same scale as full groups. Returns the merged candles and the group size used
// (1 when no downsampling occurred).
func downsampleCandles(candles []Candle, maxCandles int) ([]Candle, int) {
	n := len(candles)
	if n <= maxCandles || maxCandles <= 0 {
		return candles, 1
	}
	groupSize := (n + maxCandles - 1) / maxCandles
	result := make([]Candle, 0, (n+groupSize-1)/groupSize)
	for i := 0; i < n; i += groupSize {
		end := min(i+groupSize, n)
		group := candles[i:end]
		merged := mergeCandleGroup(group)
		if merged.Volume > 0 && len(group) > 1 {
			avg := int64(math.Round(float64(merged.Volume) / float64(len(group))))
			if avg == 0 {
				avg = 1
			}
			merged.Volume = avg
		}
		result = append(result, merged)
	}
	return result, groupSize
}

// mergeCandleGroup merges consecutive candles into a single OHLCV bar.
func mergeCandleGroup(group []Candle) Candle {
	if len(group) == 1 {
		return group[0]
	}
	c := Candle{
		Date:  group[len(group)-1].Date,
		Open:  group[0].Open,
		Close: group[len(group)-1].Close,
		High:  group[0].High,
		Low:   group[0].Low,
	}
	for i := range group {
		if group[i].High > c.High {
			c.High = group[i].High
		}
		if group[i].Low < c.Low {
			c.Low = group[i].Low
		}
		if group[i].Volume > 0 {
			c.Volume += group[i].Volume
		}
	}
	return c
}

// preparedOverlay holds an overlay series aligned 1:1 with displayCandles.
type preparedOverlay struct {
	values []float64
	valid  []bool
	color  string
	label  string
	style  rune
}

// prepareOverlays aligns overlays with the display candles (handling slicing for paging
// or uniform grouping for downsampling, plus warmup/NaN/negative-price validity).
func prepareOverlays(overlays []OverlayLine, totalCandles, sliceStart, sliceEnd, groupSize int, hasNegativePrice bool) []preparedOverlay {
	if len(overlays) == 0 {
		return nil
	}
	out := make([]preparedOverlay, 0, len(overlays))
	for _, ol := range overlays {
		style := ol.Style
		if style == 0 {
			style = '•'
		}
		isValidAt := func(idx int) (float64, bool) {
			if idx < 0 || idx >= len(ol.Values) {
				return 0, false
			}
			v := ol.Values[idx]
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return 0, false
			}
			if ol.Start > 0 {
				if idx < ol.Start {
					return 0, false
				}
				return v, true
			}
			// Backward-compatible sentinel when Start is unset: 0 (or <=0 for positive-only data) means no value.
			if hasNegativePrice {
				return v, v != 0
			}
			return v, v > 0
		}

		subLen := sliceEnd - sliceStart
		if subLen <= 0 || sliceEnd > totalCandles {
			continue
		}

		if groupSize <= 1 {
			vals := make([]float64, subLen)
			valid := make([]bool, subLen)
			for i := 0; i < subLen; i++ {
				if v, ok := isValidAt(sliceStart + i); ok {
					vals[i] = v
					valid[i] = true
				}
			}
			out = append(out, preparedOverlay{
				values: vals,
				valid:  valid,
				color:  ol.Color,
				label:  ol.Label,
				style:  style,
			})
			continue
		}

		groups := (subLen + groupSize - 1) / groupSize
		vals := make([]float64, groups)
		valid := make([]bool, groups)
		for g := 0; g < groups; g++ {
			gStart := sliceStart + g*groupSize
			gEnd := min(gStart+groupSize, sliceEnd)
			// Take the latest valid value within the merged group to match mergeCandleGroup's Close/Date.
			for idx := gEnd - 1; idx >= gStart; idx-- {
				if v, ok := isValidAt(idx); ok {
					vals[g] = v
					valid[g] = true
					break
				}
			}
		}
		out = append(out, preparedOverlay{
			values: vals,
			valid:  valid,
			color:  ol.Color,
			label:  ol.Label,
			style:  style,
		})
	}
	return out
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
