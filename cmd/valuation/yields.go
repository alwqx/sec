package valuation

import (
	"fmt"
	"io"

	shared "github.com/alwqx/sec/valuation"
)

// printYields 并列盈利收益率、所有者收益率、FCF 收益率与 10 年期国债收益率，只做事实对照。
func printYields(out io.Writer, r *shared.Result) {
	fmt.Fprintln(out, "方法: 收益率与 10 年期国债收益率对照（只并列事实，不判断高估低估）")
	fmt.Fprintln(out)
	y := r.Yields
	if y == nil {
		fmt.Fprintln(out, "【评估】没有收益率对照数据")
		return
	}
	if !y.Supported {
		fmt.Fprintf(out, "【评估】%s\n", y.Note)
		return
	}
	if y.Warning != "" {
		fmt.Fprintf(out, "注意: %s\n\n", y.Warning)
	}
	treasury, treasuryNote := "-", y.TreasuryNote
	if y.Treasury != nil {
		treasury = fmt.Sprintf("%.2f%%", y.Treasury.Rate)
		treasuryNote = fmt.Sprintf("%s，%s", y.Treasury.Source, y.Treasury.Date)
	}
	cashPeriod := "最近一个财年年报"
	if y.CashYear != "" {
		cashPeriod = y.CashYear + " 年报"
	}
	richTable(out, []string{"指标", "数值", "减国债（百分点）", "口径"}, [][]string{
		{"盈利收益率", fpct2(y.EarningsYield), fpp(y.EarningsSpread), orNote(fmt.Sprintf("100 ÷ PE(TTM) %s", ff(y.PE)), y.EarningsYieldNote)},
		{"所有者收益率", fpct2(y.OwnerYield), fpp(y.OwnerSpread), orNote(fmt.Sprintf("所有者收益 %s ÷ 市值，%s", moneyOrDash(y.OwnerEarnings), cashPeriod), y.OwnerYieldNote)},
		{"FCF 收益率", fpct2(y.FCFYield), fpp(y.FCFSpread), orNote(fmt.Sprintf("自由现金流 %s ÷ 市值，%s", moneyOrDash(y.FCF), cashPeriod), y.FCFYieldNote)},
		{"10 年期国债收益率", treasury, "-", treasuryNote},
	})
	marketCap := "不可用"
	if y.MarketCap > 0 {
		marketCap = humanMoney(y.MarketCap)
	}
	fmt.Fprintf(out, "市值: %s（%s）。所有者收益 = 归母净利润 + 折旧摊销 − 维持性资本支出（以折旧摊销近似，不超过实际资本支出），自由现金流 = 经营现金流 − 资本支出，与 DCF 逐年科目同一口径。\n", marketCap, y.TradeDate)

	if h := y.History; h != nil && h.Stats != nil {
		s := h.Stats
		var latestSpread *float64
		if len(h.Series) > 0 {
			latestSpread = h.Series[len(h.Series)-1]
		}
		fmt.Fprintln(out, "\n【盈利收益率减国债收益率的历史】")
		richTable(out, []string{"项目", "数值"}, [][]string{
			{"当前", fpp(latestSpread)},
			{"历史最低", fmt.Sprintf("%+.2f", s.Min)},
			{"历史中位", fmt.Sprintf("%+.2f", s.Median)},
			{"历史最高", fmt.Sprintf("%+.2f", s.Max)},
			{"历史分位", historyPercentile(s)},
			{"样本", fmt.Sprintf("%s 以来 %d 个交易日；国债收益率 %s 至 %s", s.Since, s.Samples, h.TreasuryStart, h.TreasuryEnd)},
		})
		fmt.Fprintf(out, "规则: %s\n", h.Rule)
	}
	if y.HistoryNote != "" {
		fmt.Fprintf(out, "说明: %s\n", y.HistoryNote)
	}
}

// overviewYields 是概览里的一行收益率对照。
func overviewYields(out io.Writer, r *shared.Result) {
	y := r.Yields
	if y == nil || !y.Supported {
		return
	}
	treasury := "-"
	if y.Treasury != nil {
		treasury = fmt.Sprintf("%.2f%% (%s)", y.Treasury.Rate, y.Treasury.Date)
	}
	fmt.Fprintf(out, "收益率对照: 盈利收益率 %s  所有者收益率 %s  FCF 收益率 %s  10 年期国债 %s，详见 -m yield\n",
		fpct2(y.EarningsYield), fpct2(y.OwnerYield), fpct2(y.FCFYield), treasury)
}

func fpct2(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f%%", *v)
}

// fpp 显示百分点差值。
func fpp(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%+.2f", *v)
}

func orNote(basis, note string) string {
	if note == "" {
		return basis
	}
	return basis + "；" + note
}
