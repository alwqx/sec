// Package simulate 实现 sec simulate：某天买入一只 A 股后一直持有，按不复权价格和逐笔分红送转计算总资产。
package simulate

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/holding"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// NewSimulateCLI 返回 sec simulate 命令。
func NewSimulateCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "simulate <code>",
		Short: "Simulate buying an A-share on a date and holding it, with dividends and bonus shares",
		Long: `模拟投资：在 --date 买入 --shares 股或投入 --cash 元，一直持有到 --end，
按不复权日线和逐笔分红送转记账，输出总资产、年度明细和事件流水。目前只支持沪深 A 股个股。`,
		Example: `  sec simulate SH600036 --date 2015-06-01 --shares 1000
  sec simulate 600036 --date 2015-06-01 --cash 20000 --reinvest --json
  sec simulate SH600036 --date 2025-06-01 --shares 1000 --tax cn --chart`,
		Args: cobra.ExactArgs(1),
		RunE: run,
	}
	defaults := backtest.DefaultConfig()
	flags := cmd.Flags()
	flags.String("date", "", "Buy date YYYY-MM-DD; rolls forward to the next trading day (required)")
	flags.Int64("shares", 0, "Shares to buy, a multiple of 100")
	flags.Float64("cash", 0, "Cash to invest; with --shares it is the total investment and the rest stays as cash")
	flags.Float64("price", 0, "Actual fill price, default the close (or open with --at open) plus slippage")
	flags.String("at", "close", "Fill at the close or open of the buy date when --price is not given: close, open")
	flags.String("end", "", "End date YYYY-MM-DD, default the latest trading day")
	flags.Bool("reinvest", false, "Reinvest cash dividends at the close of the payment day in whole lots")
	flags.Float64("commission", defaults.Commission*100, "Commission rate %, charged on buys and reinvestment")
	flags.Float64("min-commission", defaults.MinCommission, "Minimum commission per trade")
	flags.Float64("stamp-tax", defaults.StampTax*100, "Stamp tax rate % on the final sell (display only)")
	flags.Float64("slippage", 0, "Slippage %, added to buys and taken from the final sell")
	flags.String("tax", backtest.TaxNone, "Dividend tax: none (pre-tax), cn (A-share holding-period tax, assuming a sell on the end date) or a fixed rate such as 0.1")
	flags.Bool("json", false, "Output JSON, including the daily curve")
	flags.Bool("chart", false, "Draw the total equity curve with cumulative dividends in the terminal (ignored with --json)")
	return cmd
}

// parseDate 接受 YYYY-MM-DD 和 YYYYMMDD，返回 YYYY-MM-DD。
func parseDate(name, text string) (string, error) {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.DateOnly, "20060102"} {
		if value, err := time.Parse(layout, text); err == nil {
			return value.Format(time.DateOnly), nil
		}
	}
	return "", fmt.Errorf("--%s 须为 YYYY-MM-DD: %q", name, text)
}

// options 读取并检查参数。费率以 % 为单位，和 sec strategy 一致。
func options(cmd *cobra.Command) (backtest.Order, string, backtest.HoldOptions, error) {
	flags := cmd.Flags()
	var order backtest.Order
	var opts backtest.HoldOptions
	dateText, _ := flags.GetString("date")
	if dateText == "" {
		return order, "", opts, errors.New("请用 --date 指定买入日")
	}
	date, err := parseDate("date", dateText)
	if err != nil {
		return order, "", opts, err
	}
	order.Date = date
	order.Shares, _ = flags.GetInt64("shares")
	order.Cash, _ = flags.GetFloat64("cash")
	order.Price, _ = flags.GetFloat64("price")
	if order.Shares == 0 && order.Cash == 0 {
		return order, "", opts, errors.New("--shares 和 --cash 至少给一个")
	}
	at, _ := flags.GetString("at")
	switch at {
	case "close":
	case "open":
		order.AtOpen = true
	default:
		return order, "", opts, fmt.Errorf("--at 只能是 close 或 open: %q", at)
	}
	end := ""
	if text, _ := flags.GetString("end"); text != "" {
		if end, err = parseDate("end", text); err != nil {
			return order, "", opts, err
		}
		if end < order.Date {
			return order, "", opts, fmt.Errorf("--end %s 早于 --date %s", end, order.Date)
		}
	}
	opts.Reinvest, _ = flags.GetBool("reinvest")
	taxText, _ := flags.GetString("tax")
	if opts.Tax, _, err = backtest.ParseTax(taxText); err != nil {
		return order, "", opts, fmt.Errorf("--tax: %w", err)
	}
	opts.Fees.MinCommission, _ = flags.GetFloat64("min-commission")
	for name, target := range map[string]*float64{"commission": &opts.Fees.Commission, "stamp-tax": &opts.Fees.StampTax, "slippage": &opts.Fees.Slippage} {
		value, _ := flags.GetFloat64(name)
		*target = value / 100
	}
	return order, end, opts, backtest.ValidateHold(order, opts)
}

func run(cmd *cobra.Command, args []string) error {
	// 能在本地判断的错误先报，不用等联网查询。
	order, end, opts, err := options(cmd)
	if err != nil {
		return err
	}
	secs, err := sina.Resolve(cmd.Context(), args[0])
	if err != nil {
		return fmt.Errorf("搜索证券失败: %w", err)
	}
	if len(secs) == 0 {
		return fmt.Errorf("未找到证券: %s", args[0])
	}
	sec := secs[0]
	result, err := holding.Simulate(cmd.Context(), sec.ExCode, order, end, opts)
	if err != nil {
		return err
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), map[string]any{"ex_code": strings.ToUpper(sec.ExCode), "name": sec.Name, "currency": "CNY", "result": result})
	}
	chart, _ := cmd.Flags().GetBool("chart")
	printResult(cmd.OutOrStdout(), strings.ToUpper(sec.ExCode), sec.Name, result, chart)
	return nil
}

func money(value float64) string { return fmt.Sprintf("%.2f", value) }

func signed(value float64) string { return fmt.Sprintf("%+.2f", value) }

func percent(value *float64) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprintf("%+.2f%%", *value)
}

func drawdown(p backtest.Performance) string {
	if p.MaxDrawdown == 0 {
		return "0.00%"
	}
	return fmt.Sprintf("-%.2f%%（%s 至 %s）", p.MaxDrawdown, p.DrawdownStart, p.DrawdownEnd)
}

var eventTypes = map[string]string{
	backtest.HoldBuy:      "买入",
	backtest.HoldDividend: "现金分红",
	backtest.HoldBonus:    "送转",
	backtest.HoldSplit:    "拆合股",
	backtest.HoldReinvest: "分红再投入",
}

var sources = map[string]string{"eastmoney": "东方财富", "sina": "新浪", "eastmoney+sina": "东方财富+新浪", "factor": "复权因子"}

// printResult 输出汇总、年度明细、事件流水和提示。
func printResult(out io.Writer, exCode, name string, r *backtest.HoldResult, chart bool) {
	s := r.Summary
	taxed := s.TaxPaid != nil
	fmt.Fprintf(out, "模拟投资: %s %s，%s 买入，持有到 %s\n", name, exCode, s.Begin, s.End)
	dividend := "现金分红留作现金"
	if r.Options.Reinvest {
		dividend = "现金分红当天按收盘价整手再投入"
	}
	taxText := "分红税前，没有扣红利税"
	switch {
	case s.Tax == backtest.TaxCN:
		taxText = fmt.Sprintf("按 A 股差别化红利税扣税（假设 %s 卖出）", s.End)
	case taxed:
		_, rate, _ := backtest.ParseTax(s.Tax)
		taxText = fmt.Sprintf("现金分红按固定税率 %.4g%% 扣税", rate*100)
	}
	fmt.Fprintf(out, "口径: 不复权日线 + 逐笔分红送转，%s；%s；金额单位人民币元\n", dividend, taxText)
	fmt.Fprintf(out, "成本: 佣金 %.4g%%（最低 %.0f 元），滑点 %.4g%%；期末卖出另计印花税 %.4g%%，只用于「期末卖出净额」\n\n", r.Options.Fees.Commission*100, r.Options.Fees.MinCommission, r.Options.Fees.Slippage*100, r.Options.Fees.StampTax*100)

	rows := [][]string{
		{"买入", fmt.Sprintf("%s，%d 股，成交价 %.3f", s.Begin, s.InitialShares, s.BuyPrice)},
		{"总投入", money(s.Invested)},
		{"期末资产", fmt.Sprintf("%s（现金 %s + 持股 %d × 收盘 %.2f）", money(s.FinalEquity), money(s.FinalCash), s.FinalShares, s.FinalClose)},
		{"总收益", fmt.Sprintf("%+.2f%%（%s 元）", s.TotalReturn, signed(s.FinalEquity-s.Invested))},
		{"年化收益", percent(s.Annualized)},
		{"最大回撤", drawdown(s.Performance)},
		{"累计现金分红", money(s.Dividends)},
		{"持仓市值变化", signed(s.PriceGain)},
		{"费用", money(s.Fees)},
		{"股数", fmt.Sprintf("%d → %d", s.InitialShares, s.FinalShares)},
		{"成本股息率", fmt.Sprintf("%.2f%%（近 12 个月分红 ÷ 总投入）", s.YieldOnCost)},
		{"期末卖出净额", fmt.Sprintf("%s（扣佣金和印花税 %s）", money(s.LiquidationValue), money(s.SellFee))},
	}
	if r.Options.Reinvest {
		rows = append(rows[:9], append([][]string{{"再投入金额", money(s.Reinvested)}}, rows[9:]...)...)
	}
	if taxed {
		// 累计现金分红后面接上税后分红和红利税。
		rows[6][0] = "累计分红（税前）"
		rows = append(rows[:7], append([][]string{{"累计分红（税后）", money(*s.DividendsAfterTax)}, {"红利税", money(*s.TaxPaid)}}, rows[7:]...)...)
	}
	if r.Reference != nil {
		rows = append(rows, []string{"等比复权对照", fmt.Sprintf("总收益 %+.2f%%，年化 %s（收盘买入、分红再投入、无费用和取整）", r.Reference.TotalReturn, percent(r.Reference.Annualized))})
	}
	table := termtable.New(out, []string{"项目", "数值"}, termtable.Compact, termtable.NoWrap, termtable.PlainHeader)
	table.AppendBulk(rows)
	table.Render()
	if taxed {
		fmt.Fprintln(out, "总收益 = 累计分红（税前） + 持仓市值变化 − 费用 − 红利税；持仓市值变化 = 期末市值 − 买入成交额 − 再投入成交额")
		fmt.Fprintf(out, "税制: %s\n", s.TaxNote)
	} else {
		fmt.Fprintln(out, "总收益 = 累计现金分红 + 持仓市值变化 − 费用；持仓市值变化 = 期末市值 − 买入成交额 − 再投入成交额")
	}
	if chart {
		printChart(out, r)
	}

	fmt.Fprintln(out, "\n【年度明细】")
	header := []string{"年份", "年初资产", "年末资产", "年收益率", "当年分红", "送转股数", "年末股数", "年末收盘"}
	if taxed {
		header = append(header[:5], append([]string{"红利税"}, header[5:]...)...)
	}
	years := termtable.New(out, header, termtable.Compact, termtable.NoWrap, termtable.PlainHeader)
	for _, y := range r.Years {
		row := []string{y.Year, money(y.BeginEquity), money(y.EndEquity), fmt.Sprintf("%+.2f%%", y.Return), money(y.Dividends), fmt.Sprint(y.BonusShares), fmt.Sprint(y.EndShares), fmt.Sprintf("%.2f", y.EndClose)}
		if taxed {
			row = append(row[:5], append([]string{money(*y.Tax)}, row[5:]...)...)
		}
		years.Append(row)
	}
	years.Render()

	fmt.Fprintln(out, "\n【事件流水】")
	header = []string{"日期", "类型", "股数变化", "持股", "价格", "金额", "费用", "现金", "说明"}
	if taxed {
		header = append(header[:7], append([]string{"税额"}, header[7:]...)...)
	}
	ledger := termtable.New(out, header, termtable.Compact, termtable.NoWrap, termtable.PlainHeader)
	for _, e := range r.Ledger {
		price, amount, fee := "-", "-", "-"
		if e.Price > 0 {
			price = fmt.Sprintf("%.3f", e.Price)
		}
		if e.Amount > 0 {
			amount = money(e.Amount)
		}
		if e.Type == backtest.HoldBuy || e.Type == backtest.HoldReinvest {
			fee = money(e.Fee)
		}
		change := "-"
		if e.Shares != 0 {
			change = fmt.Sprintf("%+d", e.Shares)
		}
		note := e.Note
		if source := sources[e.Source]; source != "" {
			note = strings.TrimSpace(note + "（" + source + "）")
		}
		row := []string{e.Date, eventTypes[e.Type], change, fmt.Sprint(e.SharesAfter), price, amount, fee, money(e.CashAfter), note}
		if taxed {
			tax := "-"
			if e.Tax != nil {
				tax = money(*e.Tax)
			}
			row = append(row[:7], append([]string{tax}, row[7:]...)...)
		}
		ledger.Append(row)
	}
	ledger.Render()

	if len(r.Warnings) > 0 {
		fmt.Fprintln(out, "\n【提示】")
		for _, w := range r.Warnings {
			fmt.Fprintf(out, "  - %s\n", w)
		}
	}
	taxText = "没有扣红利税"
	if taxed {
		taxText = "红利税按所选税制估算，实际以券商代扣为准"
	}
	fmt.Fprintf(out, "\n模拟按公开的分红送转记录机械计算：送转零碎股向下取整，配股不认购也不修正，%s；不构成投资建议。\n", taxText)
}
