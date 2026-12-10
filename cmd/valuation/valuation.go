package valuation

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/llm"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	shared "github.com/alwqx/sec/valuation"
	"github.com/spf13/cobra"
)

func NewValuationCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "valuation",
		Aliases:       []string{"val", "v"},
		Short:         "Show valuation metrics of specific security",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ExactArgs(1),
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		RunE: ValuationHandler,
	}
	cmd.Flags().BoolP("debug", "D", false, "Enable debug mode")
	cmd.Flags().Bool("json", false, "Output the valuation as JSON (yields.history is included only with --method yield); with --explain, output the explanation")
	cmd.Flags().Bool("explain", false, "Explain the valuation with the AI model after the table; it covers the whole valuation regardless of --method")
	cmd.Flags().String("ai", "", "AI model profile for --explain, omit to use the default profile")
	cmd.Flags().StringP("method", "m", "overview",
		"Valuation method: overview, pe, pb, ps, peg, graham, dcf, peers, dividend, yield (earnings / owner / FCF yield vs 10-year government bond yield, with the earnings yield spread history)")
	// DCF parameters
	defaults := shared.DefaultDCFParams()
	cmd.Flags().Float64("growth-rate", 0, "DCF: growth rate %, omit to use the 5-year CAGR, limited to ±15%")
	cmd.Flags().Float64("terminal-growth", defaults.TerminalGrowth, "DCF: terminal growth rate %")
	cmd.Flags().String("wacc", strconv.FormatFloat(defaults.WACC, 'f', -1, 64), "DCF: discount rate %, or \"treasury\" to use the current 10-year government bond yield (ChinaBond for A shares, US Treasury for US stocks)")
	cmd.Flags().String("dcf-base", defaults.Base, "DCF: cash base, owner (owner earnings: net profit + D&A - maintenance capex), fcf (operating cash flow - capex) or profit (TTM net profit × 70%)")
	cmd.Flags().Float64("margin-of-safety", defaults.MarginOfSafety, "DCF: margin of safety %")
	return cmd
}

var methods = []string{"overview", "pe", "pb", "ps", "peg", "graham", "dcf", "peers", "dividend", "yield"}

func ValuationHandler(cmd *cobra.Command, args []string) error {
	method, _ := cmd.Flags().GetString("method")
	if !slices.Contains(methods, method) {
		return fmt.Errorf("不支持的估值方法 %s，可选 %s", method, strings.Join(methods, "、"))
	}
	explainFlag, _ := cmd.Flags().GetBool("explain")
	if cmd.Flags().Changed("ai") && !explainFlag {
		return errors.New("--ai 只能和 --explain 一起用")
	}
	params := shared.DCFParams{}
	if cmd.Flags().Changed("growth-rate") {
		growth, _ := cmd.Flags().GetFloat64("growth-rate")
		params.Growth = &growth
	}
	params.TerminalGrowth, _ = cmd.Flags().GetFloat64("terminal-growth")
	params.TerminalGrowthExplicit = cmd.Flags().Changed("terminal-growth")
	waccText, _ := cmd.Flags().GetString("wacc")
	var err error
	if params.WACCMode, params.WACC, err = parseWACC(waccText); err != nil {
		return err
	}
	params.Base, _ = cmd.Flags().GetString("dcf-base")
	params.BaseExplicit = cmd.Flags().Changed("dcf-base")
	params.MarginOfSafety, _ = cmd.Flags().GetFloat64("margin-of-safety")
	if err := params.Validate(); err != nil {
		return err
	}
	var explainer *llm.ValuationExplainer
	var cfg *config.Config
	if explainFlag {
		if explainer, cfg, err = openExplainer(cmd); err != nil {
			return err
		}
	}

	secs, err := sina.Resolve(cmd.Context(), args[0])
	if err != nil {
		return fmt.Errorf("搜索证券失败: %w", err)
	}
	asJSON, _ := cmd.Flags().GetBool("json")
	if len(secs) == 0 {
		if asJSON {
			return fmt.Errorf("未找到证券: %s", args[0])
		}
		fmt.Fprintf(cmd.OutOrStdout(), "未找到证券: %s\n", args[0])
		return nil
	}
	// noData 是第一只候选证券没有估值数据的原因，美股会说明具体原因。
	noData := fmt.Errorf("%s %s: %w", secs[0].ExCode, secs[0].Name, shared.ErrNoData)
	first := true
	for _, sec := range shared.Candidates(secs, args[0]) {
		var result *shared.Result
		if strings.HasPrefix(sec.ExCode, "$") {
			// 美股估值来自 SEC XBRL 和新浪日线，访问 SEC 需要共享配置里的联系邮箱。--explain 时已经读过配置。
			if cfg == nil {
				loaded, cfgErr := config.LoadOrWarn(cmd.Context(), cmd.ErrOrStderr())
				if cfgErr != nil {
					return cfgErr
				}
				cfg = &loaded
			}
			result, err = shared.AnalyzeUS(cmd.Context(), &edgar.Client{Email: cfg.SECEmail}, sec.ExCode, params, nil)
		} else if types.IsHCode(sec.ExCode) {
			result, err = shared.AnalyzeHK(cmd.Context(), sec.ExCode, params)
		} else {
			result, err = shared.Analyze(cmd.Context(), sec.ExCode, params)
		}
		if errors.Is(err, shared.ErrNoData) {
			if first {
				noData, first = fmt.Errorf("%s %s: %w", sec.ExCode, sec.Name, err), false
			}
			continue
		}
		if err != nil {
			return err
		}
		// 利差历史要逐年读取国债收益率，只在 -m yield 时计算。
		if method == "yield" {
			shared.LoadYieldHistory(cmd.Context(), result)
		}
		if explainer != nil {
			input, err := explainInput(cmd, args[0])
			if err != nil {
				return err
			}
			if !asJSON {
				render(cmd.OutOrStdout(), method, result)
			}
			if !asJSON && terminalOutput(cmd.OutOrStdout()) {
				return explainStreaming(cmd.Context(), cmd.OutOrStdout(), explainer, input, sec, result)
			}
			return explain(cmd.Context(), cmd.OutOrStdout(), explainer, input, sec, result, asJSON)
		}
		if asJSON {
			return utils.PrintJSON(cmd.OutOrStdout(), result)
		}
		render(cmd.OutOrStdout(), method, result)
		return nil
	}
	if asJSON {
		return noData
	}
	fmt.Fprintln(cmd.OutOrStdout(), noData)
	return nil
}

func render(out io.Writer, method string, r *shared.Result) {
	fmt.Fprintf(out, "\n证券代码: %s  证券名称: %s  行业: %s\n", r.Code, r.Name, r.Industry)
	unit := "元"
	if r.Currency == "USD" {
		unit = "美元"
	} else if r.Currency == "HKD" {
		unit = "港元"
	}
	fmt.Fprintf(out, "收盘价: %.2f %s  总市值: %s%s  日期: %s\n\n", r.Price, unit, humanMoney(r.MarketCap), unit, r.TradeDate)
	switch method {
	case "pe":
		printMultiple(out, "市盈率法 (P/E TTM)", "PE", r.PE)
		fmt.Fprintf(out, "每股收益 (TTM，由 PE 反推): %s\n", ff(r.EPS))
		printGrowth(out, r)
	case "pb":
		printMultiple(out, "市净率法 (P/B MRQ)", "PB", r.PB)
		fmt.Fprintf(out, "每股净资产 (由 PB 反推): %s\nROE (%s): %s\n", ff(r.BVPS), roeLabel(r), fpct(r.ROE))
	case "ps":
		printMultiple(out, "市销率法 (P/S TTM)", "PS", r.PS)
		fmt.Fprintf(out, "营业收入 (TTM，由 PS 反推): %s\n", moneyOrDash(r.RevenueTTM))
	case "peg":
		printPEG(out, r)
	case "graham":
		printGraham(out, r)
	case "dcf":
		printDCF(out, r)
	case "peers":
		printPeers(out, r)
	case "dividend":
		printDividend(out, r)
	case "yield":
		printYields(out, r)
	default:
		printOverview(out, r)
	}
	if r.SharesNote != "" {
		fmt.Fprintf(out, "\n股数说明：%s", r.SharesNote)
	}
	fmt.Fprintf(out, "\n%s\n\n", r.Disclaimer)
}

func printOverview(out io.Writer, r *shared.Result) {
	fmt.Fprintln(out, "【估值指标】")
	richTable(out, []string{"指标", "当前值", "历史分位", "口径"}, [][]string{
		{"P/E", ff(r.PE.Current), percentile(r.PE), multipleNote(r.PE, "TTM")},
		{"P/B", ff(r.PB.Current), percentile(r.PB), multipleNote(r.PB, "MRQ")},
		{"P/S", ff(r.PS.Current), percentile(r.PS), multipleNote(r.PS, "TTM")},
		overviewYield(r),
		{"PEG", ff(r.PEG), "-", "P/E ÷ 净利润 CAGR"},
		{"ROE", fpct(r.ROE), "-", roeLabel(r)},
		{"每股收益", ff(r.EPS), "-", "TTM，由 PE 反推"},
		{"每股净资产", ff(r.BVPS), "-", "由 PB 反推"},
		{"格雷厄姆数", ff(r.Graham), "-", "√(22.5 × 每股收益 × 每股净资产)"},
	})
	printGrowth(out, r)
	overviewYields(out, r)
	if r.Peers != nil {
		printPeerMetrics(out, r.Peers)
	}

	if len(r.Annuals) > 0 {
		fmt.Fprintln(out, "\n【近年年报】")
		rows := [][]string{}
		for i, annual := range r.Annuals {
			if i >= 5 {
				break
			}
			rows = append(rows, []string{annual.Year, ff(annual.EPS), ff(annual.BPS), fpct(annual.ROE), moneyOrDash(annual.Revenue), moneyOrDash(annual.Profit)})
		}
		richTable(out, []string{"年度", epsLabel(r), "每股净资产", "ROE", "营收", "归母净利润"}, rows)
	}

	fmt.Fprintf(out, "\n【规则汇总】→ %s\n", r.Assessment)
	for _, note := range []string{r.PeersNote, r.DividendsNote} {
		if note != "" {
			fmt.Fprintf(out, "  注意: %s\n", note)
		}
	}
	for _, signal := range r.Signals {
		fmt.Fprintf(out, "  %s: %s\n", signal.Name, signal.Rule)
	}
}

func printMultiple(out io.Writer, title, name string, m shared.Multiple) {
	fmt.Fprintf(out, "方法: %s\n\n", title)
	if m.Current == nil {
		fmt.Fprintf(out, "当前 %s 不可用: %s\n", name, multipleNote(m, "不可用"))
	}
	if m.History != nil {
		richTable(out, []string{"项目", "数值"}, [][]string{
			{"当前 " + name, ff(m.Current)},
			{"历史最低", fmt.Sprintf("%.2f", m.History.Min)},
			{"历史中位", fmt.Sprintf("%.2f", m.History.Median)},
			{"历史最高", fmt.Sprintf("%.2f", m.History.Max)},
			{"历史分位", percentile(m)},
			{"样本", fmt.Sprintf("%s 以来 %d 个交易日", m.History.Since, m.History.Samples)},
		})
	}
	if len(m.Scenarios) > 0 {
		fmt.Fprintln(out, "\n【估值情景】假设盈利和净资产不变，只调整估值倍数")
		rows := [][]string{}
		for _, item := range m.Scenarios {
			rows = append(rows, []string{fmt.Sprintf("%s (%.2fx)", item.Label, item.Multiple), fmt.Sprintf("%.2f", item.Price), fmt.Sprintf("%+.0f%%", item.Change)})
		}
		richTable(out, []string{"假设", "对应股价", "涨跌幅"}, rows)
	}
	fmt.Fprintln(out)
}

func printGrowth(out io.Writer, r *shared.Result) {
	if r.Growth.Rate != nil {
		fmt.Fprintf(out, "净利润 CAGR (%s–%s): %.1f%%\n", r.Growth.FromYear, r.Growth.ToYear, *r.Growth.Rate)
	} else {
		fmt.Fprintf(out, "净利润 CAGR: - (%s)\n", r.Growth.Note)
	}
}

func printPEG(out io.Writer, r *shared.Result) {
	fmt.Fprintln(out, "方法: PEG = P/E ÷ 净利润 CAGR(%)")
	fmt.Fprintln(out)
	printGrowth(out, r)
	fmt.Fprintf(out, "P/E (TTM): %s\nPEG: %s\n", ff(r.PE.Current), ff(r.PEG))
	if len(r.Annuals) > 0 {
		fmt.Fprintln(out, "\n【历年归母净利润】")
		for _, annual := range r.Annuals {
			fmt.Fprintf(out, "  %s  %s\n", annual.Year, moneyOrDash(annual.Profit))
		}
	}
	fmt.Fprintln(out)
	if r.PEG == nil {
		fmt.Fprintln(out, "【评估】亏损、盈利没有增长或增长率不可用，PEG 不适用")
	}
}

func printGraham(out io.Writer, r *shared.Result) {
	fmt.Fprintln(out, "方法: 格雷厄姆公式 — √(22.5 × 每股收益 × 每股净资产)，每股数据由 PE、PB 反推")
	fmt.Fprintln(out)
	margin := "-"
	if r.GrahamMargin != nil {
		margin = fmt.Sprintf("%+.1f%%", *r.GrahamMargin)
	}
	richTable(out, []string{"项目", "数值"}, [][]string{
		{"每股收益 (TTM)", ff(r.EPS)}, {"每股净资产", ff(r.BVPS)}, {"格雷厄姆数", ff(r.Graham)},
		{"收盘价", fmt.Sprintf("%.2f", r.Price)}, {"格雷厄姆数相对收盘价", margin},
	})
	if r.Graham == nil {
		fmt.Fprintln(out, "\n【评估】亏损或净资产为负，格雷厄姆数不适用")
	}
}

// parseWACC 解析 --wacc：数字是固定折现率，treasury 是按 10 年期国债收益率折现，此时取不到收益率回退为默认 8%。
func parseWACC(text string) (string, float64, error) {
	text = strings.TrimSpace(text)
	if strings.EqualFold(text, shared.WACCTreasury) {
		return shared.WACCTreasury, shared.DefaultDCFParams().WACC, nil
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return "", 0, fmt.Errorf("--wacc 须为数字（单位 %%）或 %s", shared.WACCTreasury)
	}
	return shared.WACCFixed, value, nil
}

func printDCF(out io.Writer, r *shared.Result) {
	dcf := r.DCF
	fmt.Fprintf(out, "方法: 两阶段股权现金流折现，现金基数为%s，折现结果视为股权价值，不再扣净负债\n\n", dcf.BaseLabel)
	if dcf.Warning != "" {
		fmt.Fprintf(out, "注意: %s\n\n", dcf.Warning)
	}
	printDCFBaseYears(out, dcf)
	if !dcf.Applicable {
		fmt.Fprintf(out, "【评估】%s\n", dcf.Note)
		return
	}
	if dcf.Note != "" {
		fmt.Fprintf(out, "说明: %s\n\n", dcf.Note)
	}
	waccFlag := "--wacc"
	if dcf.Params.WACCMode == shared.WACCTreasury {
		waccFlag = "--wacc treasury"
	}
	terminalNote := "--terminal-growth"
	if dcf.TerminalGrowthSource != "" {
		terminalNote += "，" + dcf.TerminalGrowthSource
	}
	richTable(out, []string{"参数", "数值", "说明"}, [][]string{
		{"现金基数", humanMoney(*dcf.BaseCash), fmt.Sprintf("--dcf-base %s，%s", dcf.Params.Base, dcf.BasePeriod)},
		{"增长期", "5 年", ""},
		{"增长率", fpct(dcf.Params.Growth), dcf.GrowthSource},
		{"永续增长率", fmt.Sprintf("%.1f%%", dcf.Params.TerminalGrowth), terminalNote},
		{"折现率", fmt.Sprintf("%.2f%%", dcf.Params.WACC), waccFlag + "，" + dcf.WACCSource},
		{"安全边际", fmt.Sprintf("%.1f%%", dcf.Params.MarginOfSafety), "--margin-of-safety"},
	})
	upside := "-"
	if dcf.Upside != nil {
		upside = fmt.Sprintf("%+.1f%%", *dcf.Upside)
	}
	implied := "-"
	if dcf.ImpliedGrowth != nil {
		implied = fmt.Sprintf("%.1f%%", *dcf.ImpliedGrowth)
	} else if dcf.ImpliedGrowthNote != "" {
		implied = dcf.ImpliedGrowthNote
	}
	fmt.Fprintln(out, "\n【DCF 估值结果】")
	richTable(out, []string{"项目", "数值"}, [][]string{
		{"增长期现值", humanMoney(*dcf.GrowthPV)},
		{"终值现值", fmt.Sprintf("%s (占 %.0f%%)", humanMoney(*dcf.TerminalPV), *dcf.TerminalShare)},
		{"股权价值", humanMoney(*dcf.Value)},
		{"每股价值", fmt.Sprintf("%.2f", *dcf.PerShare)},
		{"扣除安全边际后", fmt.Sprintf("%.2f", *dcf.FairPrice)},
		{"收盘价", fmt.Sprintf("%.2f", r.Price)},
		{"相对收盘价", upside},
		{"反向 DCF 隐含 5 年增长率", implied},
	})
	fmt.Fprintln(out, "\n反向 DCF：沿用上面的现金基数、永续增长率和折现率，求每股价值（未扣安全边际）等于收盘价时的 5 年增长率。")
	fmt.Fprintln(out, "DCF 对参数高度敏感，可通过 --dcf-base、--growth-rate、--wacc、--terminal-growth 调整")
}

// printDCFBaseYears 列出所有者收益、自由现金流用到的逐年科目，便于和现金流量表核对。
func printDCFBaseYears(out io.Writer, dcf shared.DCF) {
	if len(dcf.BaseYears) == 0 {
		return
	}
	fmt.Fprintln(out, "【现金基数逐年科目】")
	rows := [][]string{}
	for _, y := range dcf.BaseYears {
		rows = append(rows, []string{y.Year, moneyOrDash(y.NetProfit), moneyOrDash(y.DA), moneyOrDash(y.Capex), moneyOrDash(y.Maintenance),
			moneyOrDash(y.Owner), moneyOrDash(y.OCF), moneyOrDash(y.FCF), y.Note})
	}
	richTable(out, []string{"年度", "归母净利润", "折旧摊销", "资本支出", "维持性资本支出", "所有者收益", "经营现金流", "自由现金流", "说明"}, rows)
	average := "-"
	if dcf.BaseAverage != nil {
		average = humanMoney(*dcf.BaseAverage)
	}
	fmt.Fprintf(out, "最近一年: %s  3 年平均: %s  所用期间: %s\n", moneyOrDash(dcf.BaseLatest), average, dcf.BasePeriod)
	fmt.Fprintln(out, "维持性资本支出以折旧摊销近似，不超过实际资本支出；折旧摊销、资本支出和经营现金流来自合并现金流量表，含少数股东部分。")
	fmt.Fprintln(out)
}

// --- Helpers ---

func richTable(out io.Writer, headers []string, data [][]string) {
	table := termtable.New(out, headers, termtable.Compact)
	for _, row := range data {
		table.Append(row)
	}
	table.Render()
}

func ff(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *v)
}

func fpct(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", *v)
}

func humanMoney(v float64) string {
	if v < 0 {
		return "-" + utils.HumanNum(-v)
	}
	return utils.HumanNum(v)
}

func moneyOrDash(v *float64) string {
	if v == nil {
		return "-"
	}
	return humanMoney(*v)
}

func percentile(m shared.Multiple) string {
	return historyPercentile(m.History)
}

func historyPercentile(h *shared.History) string {
	if h != nil && h.Short {
		return "样本不足"
	}
	if h == nil || h.Percentile == nil {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", *h.Percentile)
}

// multipleNote 说明倍数的口径；不适用或上游返回负值时说明原因。
func multipleNote(m shared.Multiple, basis string) string {
	if m.Note != "" {
		return m.Note
	}
	if m.Current == nil && m.Raw != nil && *m.Raw <= 0 {
		return fmt.Sprintf("上游值 %.2f，亏损或净资产为负时没有意义", *m.Raw)
	}
	if m.Current == nil {
		return "上游缺失"
	}
	return basis
}
