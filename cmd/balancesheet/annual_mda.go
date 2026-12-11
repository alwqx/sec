package balancesheet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/alwqx/sec/annualreport"
	"github.com/alwqx/sec/cmd/internal/aicli"
	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/llm"
	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

// 单测中可替换的服务和模型打开函数。
var (
	newAnnualService = annualreport.NewService

	openAnnualSummarizer = func(cmd *cobra.Command) (*llm.AnnualReportSummarizer, error) {
		setup, err := aicli.Open(cmd, "annual-reports")
		if err != nil {
			return nil, err
		}
		return &llm.AnnualReportSummarizer{
			Client:   setup.Client,
			Model:    setup.Model,
			CacheDir: setup.CacheDir,
			Read:     newAnnualService().ReadDocument,
		}, nil
	}
)

func validateAnnualTarget(sec *sina.BasicSecurity) (string, error) {
	if cninfo.IsHKCode(sec.Code) || types.IsHCode(sec.ExCode) {
		return "", fmt.Errorf("A 股年报功能暂不支持港股（%s），可以用 sec announcements %s 查看公告", sec.Name, sec.ExCode)
	}
	if sec.SecurityType != "" && sec.SecurityType != types.SecurityTypeStock {
		kind := string(sec.SecurityType)
		switch sec.SecurityType {
		case types.SecurityTypeIndex:
			kind = "指数"
		case types.SecurityTypeFund:
			kind = "基金"
		}
		return "", fmt.Errorf("%w：%s（%s）是%s，无 A 股上市公司年度报告，暂不支持", annualreport.ErrUnsupported, sec.Name, sec.ExCode, kind)
	}
	return annualreport.ValidateAShareCode(sec.ExCode, sec.Name)
}

func isURLArg(arg string) bool {
	lower := strings.ToLower(strings.TrimSpace(arg))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// handleAnnualAnalysisModes 处理 --mda、--summary 和 --plan 三种阅读与对照模式；
// 未启用任一标志时返回 (false, nil)，交回原有的年报 PDF 下载逻辑。
func handleAnnualAnalysisModes(cmd *cobra.Command, args []string) (bool, error) {
	flags := cmd.Flags()
	mda, _ := flags.GetBool("mda")
	summary, _ := flags.GetBool("summary")
	plan, _ := flags.GetBool("plan")

	if flags.Changed("ai") && !summary {
		return true, fmt.Errorf("--ai 只能和 --summary 一起用")
	}
	if flags.Changed("years") && !plan {
		return true, fmt.Errorf("--years 只能和 --plan 一起用")
	}
	modeCount := 0
	for _, b := range []bool{mda, summary, plan} {
		if b {
			modeCount++
		}
	}
	if modeCount == 0 {
		if isURLArg(args[0]) {
			return true, fmt.Errorf("传入巨潮 PDF 链接时请指定 --mda 或 --summary")
		}
		return false, nil
	}
	if modeCount > 1 {
		return true, fmt.Errorf("--mda、--summary、--plan 请分别运行，每次指定其中一项")
	}
	if flags.Changed("output-dir") || flags.Changed("start-year") || flags.Changed("end-year") {
		return true, fmt.Errorf("--mda、--summary、--plan 不能和 -o、--start-year、--end-year 一起用")
	}

	asJSON, _ := flags.GetBool("json")
	yearStr, _ := flags.GetString("year")
	var reportYear int
	if strings.TrimSpace(yearStr) != "" {
		var err error
		reportYear, err = strconv.Atoi(strings.TrimSpace(yearStr))
		if err != nil || reportYear < 1990 || reportYear > 2100 {
			return true, fmt.Errorf("--year 须为有效报告年份（如 2024），实际为 %q", yearStr)
		}
	}

	arg := strings.TrimSpace(args[0])
	if isURLArg(arg) {
		if plan {
			return true, fmt.Errorf("--plan 需要提供 A 股证券代码以查询历年年报和财务报表，不支持单独传入 PDF 链接")
		}
		if flags.Changed("year") {
			return true, fmt.Errorf("使用巨潮 PDF 链接时不需要指定 --year")
		}
		doc, err := cninfo.DocumentURL(arg)
		if err != nil {
			return true, err
		}
		if summary {
			summarizer, err := openAnnualSummarizer(cmd)
			if err != nil {
				return true, err
			}
			return true, runAnnualSummaryURL(cmd, summarizer, doc.URL, asJSON)
		}
		ext, err := newAnnualService().ExtractURL(cmd.Context(), doc.URL, 0, "")
		if err != nil {
			return true, err
		}
		return true, printExtractedReport(cmd.OutOrStdout(), "", "", ext, asJSON)
	}

	// --summary 先校验 AI 模型配置，未启用或 Key 不可用时不请求新浪与巨潮。
	var summarizer *llm.AnnualReportSummarizer
	if summary {
		var err error
		summarizer, err = openAnnualSummarizer(cmd)
		if err != nil {
			return true, err
		}
	}

	yearsCount, _ := flags.GetInt("years")
	if plan && (yearsCount < 1 || yearsCount > 10) {
		return true, fmt.Errorf("--years 须在 1 到 10 之间")
	}

	secs, err := sina.Resolve(cmd.Context(), arg)
	if err != nil {
		return true, fmt.Errorf("搜索证券失败: %w", err)
	}
	if len(secs) == 0 {
		return true, fmt.Errorf("未找到证券: %s", arg)
	}
	sec := secs[0]
	if _, err := validateAnnualTarget(sec); err != nil {
		return true, err
	}

	svc := newAnnualService()
	switch {
	case mda:
		ext, filing, err := svc.ExtractByCode(cmd.Context(), sec.ExCode, sec.Name, reportYear)
		if err != nil {
			return true, err
		}
		name := sec.Name
		if filing != nil && filing.Name != "" {
			name = filing.Name
		}
		return true, printExtractedReport(cmd.OutOrStdout(), sec.ExCode, name, ext, asJSON)

	case summary:
		// 只查询巨潮年报列表定位 PDF URL，不提前下载/解析 PDF，让 Summarizer 优先命中本地 AI 摘要缓存。
		filing, err := svc.FindFilingByCode(cmd.Context(), sec.ExCode, sec.Name, reportYear)
		if err != nil {
			return true, err
		}
		return true, runAnnualSummaryURL(cmd, summarizer, filing.URL, asJSON)

	case plan:
		planReport, err := svc.ComparePlans(cmd.Context(), sec.ExCode, sec.Name, reportYear, yearsCount, "")
		if err != nil {
			return true, err
		}
		return true, printPlanReport(cmd.OutOrStdout(), planReport, asJSON)
	}
	return false, nil
}

func runAnnualSummaryURL(cmd *cobra.Command, summarizer *llm.AnnualReportSummarizer, rawURL string, asJSON bool) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), aicli.SummaryTimeout)
	defer cancel()
	result, err := summarizer.Summarize(ctx, rawURL)
	if errors.Is(err, cninfo.ErrDocument) || errors.Is(err, annualreport.ErrSection) {
		return err
	}
	if err != nil {
		return aicli.Error("年报管理层讨论摘要", err)
	}
	if asJSON {
		return utils.PrintJSON(cmd.OutOrStdout(), result)
	}
	out := cmd.OutOrStdout()
	yearPart := ""
	if result.ReportYear > 0 {
		yearPart = fmt.Sprintf("%d 年报 · ", result.ReportYear)
	}
	fmt.Fprintf(out, "【AI 年报管理层讨论摘要】%s%s（%s，共 %d 页）· 披露日期 %s · 模型 %s · 配置 %s\n",
		yearPart, result.SectionTitle, formatPageSpan(result.StartPage, result.EndPage), result.PageCount, result.AsOf, result.Model, result.Profile)
	if result.Cached {
		fmt.Fprintf(out, "缓存生成于 %s\n", result.CreatedAt.Local().Format(utils.StandardTimeLayout))
	}
	fmt.Fprintf(out, "原文：%s\n\n%s\n\n", result.SourceURL, result.Text)
	aicli.PrintSummaryFooter(out, result.Check, result.Notes, result.Disclaimer)
	return nil
}

func printExtractedReport(out io.Writer, exCode, name string, ext *annualreport.ExtractedReport, asJSON bool) error {
	if asJSON {
		if exCode == "" {
			return utils.PrintJSON(out, ext)
		}
		return utils.PrintJSON(out, struct {
			ExCode string `json:"ex_code"`
			Name   string `json:"name"`
			*annualreport.ExtractedReport
		}{ExCode: exCode, Name: name, ExtractedReport: ext})
	}

	who := ""
	if name != "" && exCode != "" {
		who = fmt.Sprintf("%s（%s）· ", name, exCode)
	}
	yearLabel := "年度报告"
	if ext.ReportYear > 0 {
		yearLabel = fmt.Sprintf("%d 年年度报告", ext.ReportYear)
	}
	fmt.Fprintf(out, "【A 股年报章节提取】%s%s · 披露日期 %s\n", who, yearLabel, ext.AsOf)
	fmt.Fprintf(out, "原文：%s\n", ext.SourceURL)
	fmt.Fprintf(out, "主章节：%s（%s，共 %d 页，%d 字）\n",
		ext.MDA.Title, formatPageSpan(ext.MDA.StartPage, ext.MDA.EndPage), ext.PageCount, ext.MDA.RuneCount)
	if len(ext.MDA.Headings) > 0 {
		fmt.Fprintf(out, "小节目录：%s\n", strings.Join(ext.MDA.Headings, " / "))
	}
	if ext.Outlook != nil {
		fmt.Fprintf(out, "未来发展展望：%s（%s，%d 字）\n",
			ext.Outlook.Title, formatPageSpan(ext.Outlook.StartPage, ext.Outlook.EndPage), ext.Outlook.RuneCount)
	}
	if ext.Plan != nil {
		fmt.Fprintf(out, "\n【%s】（%s）\n%s\n",
			ext.Plan.Title, formatPageSpan(ext.Plan.StartPage, ext.Plan.EndPage), annualreport.PlanExcerpt(ext.Plan.Text, 800))
	} else if ext.Outlook != nil {
		fmt.Fprintf(out, "\n【%s 摘录】（%s）\n%s\n",
			ext.Outlook.Title, formatPageSpan(ext.Outlook.StartPage, ext.Outlook.EndPage), annualreport.PlanExcerpt(ext.Outlook.Text, 600))
	}

	fmt.Fprintln(out, "\n确定性提取的下一年度量化目标：")
	if len(ext.Targets) == 0 {
		fmt.Fprintln(out, "  未检出量化的营收、利润或投资数字目标（原文为定性工作部署或未披露具体数值）。")
	} else {
		for i, t := range ext.Targets {
			fmt.Fprintf(out, "  %d. %s（原文：%s）\n", i+1, formatTargetLine(t), t.RawText)
		}
	}
	if len(ext.Notes) > 0 {
		fmt.Fprintln(out)
		for _, n := range ext.Notes {
			fmt.Fprintf(out, "说明：%s\n", n)
		}
	}
	fmt.Fprintln(out, ext.Disclaimer)
	return nil
}

func printPlanReport(out io.Writer, report *annualreport.PlanReport, asJSON bool) error {
	if asJSON {
		return utils.PrintJSON(out, report)
	}
	fmt.Fprintf(out, "【经营计划兑现对照】%s（%s）\n", report.Name, report.Code)
	for _, comp := range report.Comparisons {
		pageInfo := ""
		if comp.PlanStartPage != nil && comp.PlanEndPage != nil {
			if *comp.PlanStartPage == *comp.PlanEndPage {
				pageInfo = fmt.Sprintf(" · PDF 第 %d 页", *comp.PlanStartPage)
			} else {
				pageInfo = fmt.Sprintf(" · PDF 第 %d–%d 页", *comp.PlanStartPage, *comp.PlanEndPage)
			}
		}
		srcInfo := fmt.Sprintf("%d 年报", comp.SourceYear)
		if comp.SourceDate != "" {
			srcInfo += " · 披露日 " + comp.SourceDate
		}
		fmt.Fprintf(out, "\n■ %d 年度对照（计划出自 %s%s）\n", comp.TargetYear, srcInfo, pageInfo)
		if comp.ActualRevenue != nil || comp.ActualParentNetProfit != nil {
			fmt.Fprintf(out, "  本年财报实际（%s）：营业总收入 %s（同比 %s），归母净利润 %s（同比 %s）\n",
				comp.ActualReportDate,
				formatOptYuan(comp.ActualRevenue), formatOptPct(comp.ActualRevenueGrowth),
				formatOptYuan(comp.ActualParentNetProfit), formatOptPct(comp.ActualProfitGrowth))
		}
		if comp.PlanExcerpt != "" {
			fmt.Fprintf(out, "  上年计划摘录：%s\n", comp.PlanExcerpt)
		}
		if len(comp.Items) > 0 {
			table := termtable.New(out, []string{"指标", "上年年报计划", "本年财报实际", "确定性对照说明"}, termtable.Compact, termtable.ColWidth(56))
			for _, item := range comp.Items {
				actualCol := "—"
				if item.ActualAmount != nil {
					actualCol = formatOptYuan(item.ActualAmount)
					if item.ActualGrowth != nil {
						actualCol += fmt.Sprintf("（%s）", formatOptPct(item.ActualGrowth))
					}
				}
				rule := item.Rule
				if item.Note != "" {
					rule += "；" + item.Note
				}
				table.Append([]string{item.MetricLabel, item.RawTarget, actualCol, rule})
			}
			table.Render()
		}
		for _, n := range comp.Notes {
			fmt.Fprintf(out, "  说明：%s\n", n)
		}
		if comp.SourceURL != "" {
			fmt.Fprintf(out, "  计划原文：%s\n", comp.SourceURL)
		}
	}

	if np := report.NextPlan; np != nil {
		pageInfo := ""
		if np.StartPage != nil && np.EndPage != nil {
			if *np.StartPage == *np.EndPage {
				pageInfo = fmt.Sprintf(" · PDF 第 %d 页", *np.StartPage)
			} else {
				pageInfo = fmt.Sprintf(" · PDF 第 %d–%d 页", *np.StartPage, *np.EndPage)
			}
		}
		fmt.Fprintf(out, "\n■ %d 年度经营计划（出自 %d 年报%s）\n", np.TargetYear, np.ReportYear, pageInfo)
		if np.Excerpt != "" {
			fmt.Fprintf(out, "  计划摘录：%s\n", np.Excerpt)
		}
		for i, t := range np.Targets {
			fmt.Fprintf(out, "  %d. %s（原文：%s）\n", i+1, formatTargetLine(t), t.RawText)
		}
		for _, n := range np.Notes {
			fmt.Fprintf(out, "  说明：%s\n", n)
		}
		if np.SourceURL != "" {
			fmt.Fprintf(out, "  计划原文：%s\n", np.SourceURL)
		}
	}

	if len(report.Notes) > 0 {
		fmt.Fprintln(out)
		for _, n := range report.Notes {
			fmt.Fprintf(out, "说明：%s\n", n)
		}
	}
	fmt.Fprintln(out, report.Disclaimer)
	return nil
}

func formatTargetLine(t annualreport.PlanTarget) string {
	switch t.Kind {
	case annualreport.KindGrowth:
		if t.TargetGrowth != nil {
			return fmt.Sprintf("%s 计划同比增长 %.2f%%", t.MetricLabel, *t.TargetGrowth)
		}
	case annualreport.KindGrowthRange:
		if t.TargetGrowthMin != nil && t.TargetGrowthMax != nil {
			return fmt.Sprintf("%s 计划同比增长 %.2f%%–%.2f%%", t.MetricLabel, *t.TargetGrowthMin, *t.TargetGrowthMax)
		}
	case annualreport.KindAmount:
		if t.TargetAmount != nil {
			return fmt.Sprintf("%s 计划目标 %s", t.MetricLabel, formatOptYuan(t.TargetAmount))
		}
	case annualreport.KindAmountRange:
		if t.TargetAmountMin != nil && t.TargetAmountMax != nil {
			return fmt.Sprintf("%s 计划目标 %s–%s", t.MetricLabel, formatOptYuan(t.TargetAmountMin), formatOptYuan(t.TargetAmountMax))
		}
	}
	return t.RawText
}

func formatOptYuan(v *float64) string {
	if v == nil {
		return "—"
	}
	abs := math.Abs(*v)
	switch {
	case abs >= 1e12:
		return fmt.Sprintf("%.2f 万亿元", *v/1e12)
	case abs >= 1e8:
		return fmt.Sprintf("%.2f 亿元", *v/1e8)
	case abs >= 1e4:
		return fmt.Sprintf("%.2f 万元", *v/1e4)
	default:
		return fmt.Sprintf("%.2f 元", *v)
	}
}

func formatPageSpan(start, end int) string {
	if start == end || end <= 0 {
		return fmt.Sprintf("PDF 第 %d 页", start)
	}
	return fmt.Sprintf("PDF 第 %d–%d 页", start, end)
}

func formatOptPct(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%+.2f%%", *v)
}
