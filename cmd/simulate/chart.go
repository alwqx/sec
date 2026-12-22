package simulate

import (
	"fmt"
	"io"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/render"
)

// minChartWidth 是画总资产曲线需要的最少终端列数，更窄时只输出提示。
const minChartWidth = 60

// chartHeight 是总资产曲线的行数。
const chartHeight = 15

// printChart 用 render 的 K 线图画总资产曲线：每个交易日一根，开盘是上一交易日的资产（第一天是总投入），
// 收盘是当天资产，红涨绿跌；数据多于终端列数时 render 按周期合并。
// 叠加累计分红线，画在「总投入 + 累计分红」的位置，和总资产共用一个纵轴（否则纵轴要从 0 开始，资产曲线被压扁）：
// 资产高于这条线的部分是价格上涨，低于它说明价格下跌抵掉了分红。扣税时用税后金额。
func printChart(out io.Writer, r *backtest.HoldResult) {
	if width := render.TerminalWidth(out); width < minChartWidth {
		fmt.Fprintf(out, "\n（终端宽度 %d 列，画总资产曲线至少需要 %d 列，已跳过；可以加宽终端，或用 --json 导出每日曲线）\n", width, minChartWidth)
		return
	}
	candles, dividends, label := equityCandles(r)
	if len(candles) == 0 {
		return
	}
	cum := dividends[len(dividends)-1]
	line := make([]float64, len(dividends))
	for i, v := range dividends {
		line[i] = r.Summary.Invested + v
	}
	cfg := render.CandlestickConfig{
		Title:  "总资产 · 不复权+分红送转",
		Height: chartHeight,
		Overlays: []render.OverlayLine{
			{Values: line, Color: render.AnsiYellow, Label: "总投入+" + label, Style: '─'},
		},
	}
	fmt.Fprintln(out)
	if err := render.Render(out, candles, cfg); err != nil {
		fmt.Fprintf(out, "（总资产曲线画图失败: %v）\n", err)
		return
	}
	fmt.Fprintf(out, " %s %.2f；资产高于黄线的部分是价格上涨\n", label, cum)
}

// equityCandles 把每日曲线转成 K 线和每日累计分红。
func equityCandles(r *backtest.HoldResult) ([]render.Candle, []float64, string) {
	label := "累计分红"
	taxed := r.Summary.TaxPaid != nil
	if taxed {
		label = "累计分红（税后）"
	}
	// 扣税时按流水累加每日税后分红：现金分红的税前金额减去它的税额。
	net := map[string]float64{}
	if taxed {
		for _, e := range r.Ledger {
			if e.Type == backtest.HoldDividend && e.Tax != nil {
				net[e.Date] += e.Amount - *e.Tax
			}
		}
	}
	candles := make([]render.Candle, 0, len(r.Curve))
	dividends := make([]float64, 0, len(r.Curve))
	open, cum := r.Summary.Invested, 0.0
	for _, p := range r.Curve {
		date, err := time.Parse(time.DateOnly, p.Date)
		if err != nil {
			continue
		}
		candles = append(candles, render.Candle{Date: date, Open: open, Close: p.Equity, High: max(open, p.Equity), Low: min(open, p.Equity)})
		if taxed {
			cum += net[p.Date]
			dividends = append(dividends, cum)
		} else {
			dividends = append(dividends, p.DividendsCum)
		}
		open = p.Equity
	}
	return candles, dividends, label
}
