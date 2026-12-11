package watch

import (
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/lookthrough"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// loadLookThrough 计算看透盈余，测试时替换。
var loadLookThrough = lookthrough.Load

func newWatchEarningsCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "earnings",
		Short: "Look-through earnings of holdings: attributable net profit, dividends, retained earnings and owner earnings",
		Long: "Treat the watchlist holdings (securities with shares set by sec watch position) as one business owned in proportion:\n" +
			"ownership = shares held ÷ current total shares, multiplied by company-level net profit and owner earnings,\n" +
			"split into pre-tax cash dividends and retained earnings. Subtotals are per currency; --currency converts them with one FX source.",
		Args: cobra.NoArgs,
		RunE: runWatchEarnings,
	}
	cmd.Flags().String("tag", "", "Only include holdings with this tag")
	cmd.Flags().String("period", lookthrough.PeriodAnnual, "Net profit period: annual (latest annual report, split into dividends and retained) or ttm (last four quarters)")
	cmd.Flags().String("currency", "", "Also convert subtotals into a total in CNY, USD or HKD (FRED H.10 noon buying rates of one observation date)")
	return cmd
}

func runWatchEarnings(cmd *cobra.Command, _ []string) error {
	asJSON, _ := cmd.Flags().GetBool("json")
	tag, _ := cmd.Flags().GetString("tag")
	period, _ := cmd.Flags().GetString("period")
	currency, _ := cmd.Flags().GetString("currency")
	period = strings.ToLower(strings.TrimSpace(period))
	if period != lookthrough.PeriodAnnual && period != lookthrough.PeriodTTM {
		return fmt.Errorf("--period 须为 %s 或 %s", lookthrough.PeriodAnnual, lookthrough.PeriodTTM)
	}
	if strings.TrimSpace(currency) != "" {
		var err error
		if currency, err = lookthrough.ValidCurrency(currency); err != nil {
			return err
		}
	}
	store, err := newWatchStore()
	if err != nil {
		return err
	}
	items, err := store.List(cmd.Context())
	if err != nil {
		return fmt.Errorf("读取自选列表失败: %w", err)
	}
	positions := lookthrough.Positions(items, tag)
	if len(positions) == 0 {
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), lookthrough.Compute(nil, period))
		}
		if strings.TrimSpace(tag) != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "没有带标签 %q 且设置了持仓股数的自选证券。使用 sec watch position <代码> <股数> 设置\n", tag)
		} else {
			fmt.Fprintln(cmd.OutOrStdout(), "还没有设置持仓股数。使用 sec watch position <代码> <股数> 设置")
		}
		return nil
	}
	opts := lookthrough.Options{Period: period, Currency: currency, Tag: tag}
	// 美股数据来自 SEC，访问 SEC 需要共享配置里的联系邮箱，只在有美股持仓时读取配置。
	for _, item := range positions {
		if item.Exchange == types.ExChangeNyse || item.Exchange == types.ExChangeNasdaq {
			cfg, err := config.LoadOrWarn(cmd.Context(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			opts.Client = &edgar.Client{Email: cfg.SECEmail}
			break
		}
	}
	report, err := loadLookThrough(cmd.Context(), positions, opts)
	if err != nil {
		return err
	}
	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), report)
	}
	printLookThrough(cmd.OutOrStdout(), report)
	return nil
}

func hasNoPrice(buckets []lookthrough.Bucket) bool {
	for _, b := range buckets {
		if b.NoPrice > 0 {
			return true
		}
	}
	return false
}

// amountText 用亿、万显示金额，保留符号；nil 显示 —。
func amountText(v *float64) string {
	if v == nil {
		return "—"
	}
	abs, sign := math.Abs(*v), ""
	if *v < 0 {
		sign = "-"
	}
	switch {
	case abs >= 1e8:
		return fmt.Sprintf("%s%.2f亿", sign, abs/1e8)
	case abs >= 1e4:
		return fmt.Sprintf("%s%.2f万", sign, abs/1e4)
	}
	return fmt.Sprintf("%s%.2f", sign, abs)
}

func pctText(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f%%", *v)
}

// ownershipText 显示所有权比例：小比例用有效数字，避免显示成 0.00%。
func ownershipText(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.4g%%", *v*100)
}

func printLookThrough(out io.Writer, r *lookthrough.Report) {
	title := "年报口径"
	if r.Period == lookthrough.PeriodTTM {
		title = "最近四个季度（TTM）口径"
	}
	tag := ""
	if r.Tag != "" {
		tag = "，标签 " + r.Tag
	}
	fmt.Fprintf(out, "\n看透盈余 (%d 只持仓，%s%s)\n\n", len(r.Rows), title, tag)

	headers := []string{"代码", "名称", "币种", "持仓股数", "持仓市值", "所有权比例", "报告期", "应占净利润"}
	if r.Period == lookthrough.PeriodAnnual {
		headers = append(headers, "应占分红", "应占留存")
	}
	headers = append(headers, "应占所有者收益", "所有者收益3年均值")
	table := termtable.New(out, headers, termtable.LeftHeader)
	for _, row := range r.Rows {
		shares := row.Shares
		period := "—"
		if row.ReportEnd != "" {
			period = row.ReportEnd
		}
		cells := []string{row.ExCode, row.Name, row.Currency, sharesText(&shares), amountText(row.MarketValue), ownershipText(row.Ownership), period, amountText(row.LookProfit)}
		if r.Period == lookthrough.PeriodAnnual {
			dividend := amountText(row.LookDividend)
			if row.DividendPending && row.LookDividend != nil {
				dividend += "*"
			}
			cells = append(cells, dividend, amountText(row.LookRetained))
		}
		owner := amountText(row.LookOwner)
		if row.LookOwner != nil && row.OwnerYear != "" {
			owner += "（" + row.OwnerYear + "）"
		}
		cells = append(cells, owner, amountText(row.LookOwnerAvg))
		table.Append(cells)
	}
	table.Render()
	if r.Period == lookthrough.PeriodAnnual {
		for _, row := range r.Rows {
			if row.DividendPending && row.LookDividend != nil {
				fmt.Fprintln(out, "* 含已公告、尚未除息的分红方案")
				break
			}
		}
	}

	fmt.Fprintln(out, "\n分币种汇总（只汇总有数据的持仓，比率以对应的已覆盖市值为分母）")
	buckets := append([]lookthrough.Bucket{}, r.Buckets...)
	summaryHeaders := []string{"项目"}
	for _, b := range buckets {
		summaryHeaders = append(summaryHeaders, b.Currency)
	}
	if r.Total != nil {
		summaryHeaders = append(summaryHeaders, "折合 "+r.Total.Currency)
		buckets = append(buckets, r.Total.Bucket)
	}
	summary := termtable.New(out, summaryHeaders, termtable.LeftHeader)
	type line struct {
		label string
		value func(lookthrough.Bucket) string
		show  bool
	}
	annual := r.Period == lookthrough.PeriodAnnual
	lines := []line{
		{"持仓数", func(b lookthrough.Bucket) string { return fmt.Sprintf("%d", b.Holdings) }, true},
		{"持仓市值", func(b lookthrough.Bucket) string { return amountText(&b.MarketValue) }, true},
		{"缺价未计入", func(b lookthrough.Bucket) string { return fmt.Sprintf("%d", b.NoPrice) }, hasNoPrice(buckets)},
		{"净利润覆盖市值", func(b lookthrough.Bucket) string { return amountText(&b.ProfitCovered) }, true},
		{"净利润覆盖率", func(b lookthrough.Bucket) string { return pctText(b.ProfitCoverage) }, true},
		{"应占净利润", func(b lookthrough.Bucket) string { return amountText(b.LookProfit) }, true},
		{"组合 PE", func(b lookthrough.Bucket) string {
			if b.PE == nil {
				return "—"
			}
			return fmt.Sprintf("%.2f", *b.PE)
		}, true},
		{"盈利收益率", func(b lookthrough.Bucket) string { return pctText(b.EarningsYield) }, true},
		{"应占分红", func(b lookthrough.Bucket) string { return amountText(b.LookDividend) }, annual},
		{"应占留存", func(b lookthrough.Bucket) string { return amountText(b.LookRetained) }, annual},
		{"分红率", func(b lookthrough.Bucket) string { return pctText(b.PayoutRatio) }, annual},
		{"所有者收益覆盖率", func(b lookthrough.Bucket) string { return pctText(b.OwnerCoverage) }, true},
		{"应占所有者收益", func(b lookthrough.Bucket) string { return amountText(b.LookOwner) }, true},
		{"所有者收益率", func(b lookthrough.Bucket) string { return pctText(b.OwnerYield) }, true},
		{"所有者收益率（3年均值）", func(b lookthrough.Bucket) string { return pctText(b.OwnerAvgYield) }, true},
	}
	for _, l := range lines {
		if !l.show {
			continue
		}
		cells := []string{l.label}
		for _, b := range buckets {
			cells = append(cells, l.value(b))
		}
		summary.Append(cells)
	}
	summary.Render()

	if r.Total != nil && r.Total.FX != nil && len(r.Total.Rates) > 0 {
		rates := make([]string, 0, len(r.Total.Rates))
		for _, rate := range r.Total.Rates {
			rates = append(rates, fmt.Sprintf("1 %s = %.6f %s（%s）", rate.From, rate.Rate, rate.To, rate.Formula))
		}
		fmt.Fprintf(out, "\n汇率：%s，观测日 %s %s（%s）\n", strings.Join(rates, "；"), r.Total.FX.Date, r.Total.FX.ObservationTime, r.Total.FX.Source)
	}

	fmt.Fprintln(out, "\n逐只说明")
	for _, row := range r.Rows {
		if len(row.Notes) == 0 {
			continue
		}
		fmt.Fprintf(out, "  %s %s：%s\n", row.ExCode, row.Name, strings.Join(row.Notes, "；"))
	}
	fmt.Fprintln(out, "\n口径")
	for _, note := range r.Notes {
		fmt.Fprintf(out, "  - %s\n", note)
	}
	fmt.Fprintf(out, "\n%s\n", r.Disclaimer)
}
