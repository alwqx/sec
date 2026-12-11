package annualreport

import (
	"context"
	"strings"
	"testing"

	"github.com/alwqx/sec/provider/cninfo"
	"github.com/stretchr/testify/require"
)

func floatPtr(v float64) *float64 { return &v }

func TestParsePlanTargetsRealPatterns(t *testing.T) {
	// 1. 跨年份战略口号干扰 + 基期年份干扰 + 同一句两项金额目标（今世缘 2023 年报真实句式）
	jsy2023 := `(三)经营计划
√适用 □不适用
2024年是百亿再出发的开局之年。根据市场形势、锚定“2025年挑战营收150亿”的既定战略目标，结合2023经营绩效情况，公司确定2024年经营目标为总营收122亿元左右，净利润37亿元左右。`
	targets := ParsePlanTargets(jsy2023, 2023)
	require.Len(t, targets, 2)
	require.Equal(t, MetricRevenue, targets[0].Metric)
	require.Equal(t, KindAmount, targets[0].Kind)
	require.Equal(t, ComparatorApprox, targets[0].Comparator)
	require.InDelta(t, 122e8, *targets[0].TargetAmount, 1, "不应误取引号内 2025 年的 150 亿")
	require.Equal(t, MetricNetProfit, targets[1].Metric)
	require.InDelta(t, 37e8, *targets[1].TargetAmount, 1)

	// 2. 跨行拆词（「经营目\n标」）+ 增长区间 + 定性利润描述（今世缘 2024 年报真实句式）
	jsy2024 := `(三)经营计划
结合2024年经营情况，公司确定2025年经营目
标为总营业收入同比增长5%-12%，净利润增幅略低于收入增幅，保持利润增长与经营质量的动态平衡。`
	targets = ParsePlanTargets(jsy2024, 2024)
	require.Len(t, targets, 1, "「净利润增幅略低于收入增幅」无明确数字，不应生成伪数字")
	require.Equal(t, MetricRevenue, targets[0].Metric)
	require.Equal(t, KindGrowthRange, targets[0].Kind)
	require.InDelta(t, 5.0, *targets[0].TargetGrowthMin, 1e-6)
	require.InDelta(t, 12.0, *targets[0].TargetGrowthMax, 1e-6)

	// 3. 金额区间 + 扣非归母净利润下限 + 千分位逗号
	complex := `2025年度公司预计实现营业收入 1,200 亿元至 1,350 亿元，归属于上市公司股东的扣除非经常性损益的净利润不低于 85.5 亿元。`
	targets = ParsePlanTargets(complex, 2024)
	require.Len(t, targets, 2)
	require.Equal(t, MetricRevenue, targets[0].Metric)
	require.Equal(t, KindAmountRange, targets[0].Kind)
	require.InDelta(t, 1200e8, *targets[0].TargetAmountMin, 1)
	require.InDelta(t, 1350e8, *targets[0].TargetAmountMax, 1)
	require.Equal(t, MetricDeductNetProfit, targets[1].Metric)
	require.Equal(t, ComparatorMin, targets[1].Comparator)
	require.InDelta(t, 85.5e8, *targets[1].TargetAmount, 1)

	// 4. 定性表述（「两位数增长」「稳健增长」）不产生目标数字
	qualitative := `2025年公司力争营业总收入实现两位数增长，全年营业收入继续保持稳健增长态势，覆盖终端机构约 4,000 家。`
	require.Empty(t, ParsePlanTargets(qualitative, 2024))

	// 5. 非货币量词（万吨、万家、万辆、亿股、万美元、单价）与同分句跨主语数字不得误判为人民币金额目标
	nonCurrency := `2025年公司围绕营业收入高质量增长并新增产能100万吨，提升营收规模并覆盖终端1万家，净利润稳步增长并交付50万辆，营业利润对应产量200万千升，总营收拓展海外1000万美元，研发费用控制在50万元/吨。`
	require.Empty(t, ParsePlanTargets(nonCurrency, 2024))

	// 省略「元」的合法人民币金额目标（如「122亿左右」）仍正常提取
	omittedYuan := `2025年经营目标为总营收122亿左右，净利润37亿左右。`
	targets = ParsePlanTargets(omittedYuan, 2024)
	require.Len(t, targets, 2)
	require.InDelta(t, 122e8, *targets[0].TargetAmount, 1)
	require.InDelta(t, 37e8, *targets[1].TargetAmount, 1)

	// 6. 背景/基期年份（「结合2024年」「立足2024年」「较2024年」）不得跨句或同句污染下一年度目标，远期年份仍正常过滤
	bgCrossSentence := "立足2024年经营基础，持续优化产品结构。\n计划营业总收入同比增长10%。"
	targets = ParsePlanTargets(bgCrossSentence, 2024)
	require.Len(t, targets, 1)
	require.InDelta(t, 10.0, *targets[0].TargetGrowth, 1e-6)

	bgSameSentence := "结合2024年行业环境，计划营业总收入同比增长10%，归母净利润较2024年增长12%左右。"
	targets = ParsePlanTargets(bgSameSentence, 2024)
	require.Len(t, targets, 2)
	require.InDelta(t, 10.0, *targets[0].TargetGrowth, 1e-6)
	require.InDelta(t, 12.0, *targets[1].TargetGrowth, 1e-6)

	multiYear := "到2027年，公司计划营业收入突破500亿元。2025年力争营业收入达到180亿元。"
	targets = ParsePlanTargets(multiYear, 2024)
	require.Len(t, targets, 1)
	require.InDelta(t, 180e8, *targets[0].TargetAmount, 1, "2027 年远期目标应过滤，下一句 2025 年目标应正常提取")
}

func TestCompareYearPlanCalculationsAndNilNotes(t *testing.T) {
	filing2024 := &cninfo.AnnualReportFiling{ID: "100", Year: 2024, Title: "2024年年度报告", Date: "2025-04-03", URL: "https://static.cninfo.com.cn/finalpage/2025-04-03/100.PDF"}
	ext2024 := &ExtractedReport{
		ReportYear: 2024,
		Plan:       &Subsection{Title: "(三)经营计划", StartPage: 21, EndPage: 21, Text: "(三)经营计划\n2025年主要目标是：实现营业总收入较上年度增长9%左右，完成固定资产投资47.11亿元。"},
		Targets: []PlanTarget{
			{Metric: MetricRevenue, MetricLabel: "营业总收入", TargetYear: 2025, Kind: KindGrowth, Comparator: ComparatorApprox, RawText: "营业总收入较上年度增长9%左右", TargetGrowth: floatPtr(9)},
			{Metric: MetricFixedAssetInvestment, MetricLabel: "固定资产投资", TargetYear: 2025, Kind: KindAmount, Comparator: ComparatorPoint, RawText: "完成固定资产投资47.11亿元", TargetAmount: floatPtr(47.11e8)},
		},
	}
	prev := &AnnualActuals{Year: 2024, ReportDate: "2024-12-31", Revenue: floatPtr(1741.44e8), ParentNetProfit: floatPtr(862.28e8)}
	cur := &AnnualActuals{Year: 2025, ReportDate: "2025-12-31", Revenue: floatPtr(1720.54e8), ParentNetProfit: floatPtr(823.20e8)}

	comp := CompareYearPlan(2025, filing2024, ext2024, nil, cur, prev)
	require.Equal(t, 2025, comp.TargetYear)
	require.Equal(t, 2024, comp.SourceYear)
	require.Len(t, comp.Items, 2)

	revItem := comp.Items[0]
	require.NotNil(t, revItem.ActualGrowth)
	require.InDelta(t, -1.200156, *revItem.ActualGrowth, 1e-3)
	require.NotNil(t, revItem.GrowthDiff)
	require.InDelta(t, -10.200156, *revItem.GrowthDiff, 1e-3)
	require.NotNil(t, revItem.ImpliedTargetAmount)
	require.InDelta(t, 1741.44e8*1.09, *revItem.ImpliedTargetAmount, 1e5)
	require.Contains(t, revItem.Rule, "-10.20 个百分点")

	capexItem := comp.Items[1]
	require.Nil(t, capexItem.ActualAmount, "无同口径财报科目时必须为 nil 而非 0")
	require.Nil(t, capexItem.AchievementRate)
	require.Contains(t, capexItem.Note, "口径不同")

	// 基期为负时同比增速无法计算，必须为 nil 并写明原因
	lossPrev := &AnnualActuals{Year: 2024, ReportDate: "2024-12-31", ParentNetProfit: floatPtr(-5e8)}
	profitCur := &AnnualActuals{Year: 2025, ReportDate: "2025-12-31", ParentNetProfit: floatPtr(2e8)}
	profitExt := &ExtractedReport{
		ReportYear: 2024,
		Plan:       &Subsection{Title: "经营计划", StartPage: 10, EndPage: 10, Text: "经营计划\n2025年归母净利润增长20%。"},
		Targets:    []PlanTarget{{Metric: MetricParentNetProfit, MetricLabel: "归母净利润", Kind: KindGrowth, Comparator: ComparatorPoint, TargetGrowth: floatPtr(20)}},
	}
	lossComp := CompareYearPlan(2025, filing2024, profitExt, nil, profitCur, lossPrev)
	require.Nil(t, lossComp.Items[0].ActualGrowth)
	require.Nil(t, lossComp.Items[0].GrowthDiff)
	require.Contains(t, lossComp.Items[0].Note, "基期")

	// 区分「研发费用」（直接与利润表 RESEARCH_EXPENSE 对照）与「研发投入」（含资本化口径不同，保持 nil 并说明）
	rdActual := &AnnualActuals{Year: 2025, ReportDate: "2025-12-31", RDExpense: floatPtr(5.5e8)}
	rdPrev := &AnnualActuals{Year: 2024, ReportDate: "2024-12-31", RDExpense: floatPtr(5.0e8)}
	rdExt := &ExtractedReport{
		ReportYear: 2024,
		Plan:       &Subsection{Title: "经营计划", StartPage: 10, EndPage: 10, Text: "经营计划\n2025年计划研发费用5亿元，研发投入8亿元。"},
		Targets:    ParsePlanTargets("2025年计划研发费用5亿元，研发投入8亿元。", 2024),
	}
	require.Len(t, rdExt.Targets, 2)
	require.Equal(t, MetricRDExpense, rdExt.Targets[0].Metric)
	require.Equal(t, MetricRDInvestment, rdExt.Targets[1].Metric)
	rdComp := CompareYearPlan(2025, filing2024, rdExt, nil, rdActual, rdPrev)
	require.Len(t, rdComp.Items, 2)
	require.NotNil(t, rdComp.Items[0].ActualAmount)
	require.InDelta(t, 110.0, *rdComp.Items[0].AchievementRate, 1e-6)
	require.Nil(t, rdComp.Items[1].ActualAmount, "研发投入与费用化研发费用口径不同，不应直接相除")
	require.Nil(t, rdComp.Items[1].AchievementRate)
	require.Contains(t, rdComp.Items[1].Note, "研发投入")
}

func TestServiceCachingUnsupportedAndInsufficientSamples(t *testing.T) {
	// 1. 市场校验：港股和美股明确返回「暂不支持」
	_, err := ValidateAShareCode("HK00700", "腾讯控股")
	require.ErrorIs(t, err, ErrUnsupported)
	require.ErrorContains(t, err, "暂不支持")
	require.ErrorContains(t, err, "sec announcements HK00700")

	_, err = ValidateAShareCode("$TSM", "台积电")
	require.ErrorIs(t, err, ErrUnsupported)
	require.ErrorContains(t, err, "暂不支持")

	// 指数（特别是上证指数 SH000001）、ETF/公募基金、可转债及 B 股均必须拒绝，绝不把 SH000001 误映射为 SZ000001
	for _, bad := range []string{"SH000001", "SH000300", "SZ399001", "BJ899050", "SH510300", "510300", "SZ159915", "OF005827", "SH113050", "113050", "SH900901", "SZ200002"} {
		_, _, err := NormalizeAShareStock(bad, "")
		require.ErrorIs(t, err, ErrUnsupported, bad)
	}
	ex, c6, err := NormalizeAShareStock("000001", "")
	require.NoError(t, err)
	require.Equal(t, "SZ000001", ex)
	require.Equal(t, "000001", c6)

	// 2. Service 页面缓存命中与上市仅 1 年样本不足说明
	reads := 0
	pdfURL := "https://static.cninfo.com.cn/finalpage/2026-04-10/999001.PDF"
	svc := &Service{
		CacheDir: t.TempDir(),
		LookupOrgID: func(ctx context.Context, code string) (string, string, error) {
			return "org1", "次新科技", nil
		},
		QueryFilings: func(ctx context.Context, stockParam string, maxPages int) ([]cninfo.AnnualReportFiling, error) {
			return []cninfo.AnnualReportFiling{
				{ID: "999001", Code: "688999", Name: "次新科技", Title: "2025年年度报告", Date: "2026-04-10", Year: 2025, URL: pdfURL},
			}, nil
		},
		ReadPDF: func(ctx context.Context, rawURL string) (*cninfo.Document, error) {
			reads++
			return &cninfo.Document{
				ID: "999001", URL: pdfURL, AsOf: "2026-04-10",
				Pages: []cninfo.DocumentPage{
					{Number: 1, Text: "第三节 管理层讨论与分析\n一、经营情况讨论与分析\n报告期内公司主营业务保持增长，新产品顺利量产。\n六、公司关于公司未来发展的讨论与分析\n(三)经营计划\n2026年计划实现营业收入 15 亿元左右。"},
					{Number: 2, Text: "第四节 公司治理\n治理规范。"},
				},
			}, nil
		},
		FetchActuals: func(ctx context.Context, code string) (map[int]*AnnualActuals, error) {
			return map[int]*AnnualActuals{2025: {Year: 2025, ReportDate: "2025-12-31", Revenue: floatPtr(12e8)}}, nil
		},
	}

	report, err := svc.ComparePlans(context.Background(), "SH688999", "次新科技", 0, 3, "")
	require.NoError(t, err)
	require.Equal(t, 1, reads)
	require.Equal(t, "CNY", report.Currency)
	require.Equal(t, 3, report.RequestedYears)
	require.True(t, report.Short)
	require.Empty(t, report.Comparisons)
	require.Contains(t, strings.Join(report.Notes, "；"), "样本不足")
	require.NotNil(t, report.NextPlan)
	require.Equal(t, 2026, report.NextPlan.TargetYear)
	require.Len(t, report.NextPlan.Targets, 1)

	// 再次提取同一份 PDF 命中本地缓存，不再调用 ReadPDF
	ext, _, err := svc.ExtractByCode(context.Background(), "SH688999", "次新科技", 2025)
	require.NoError(t, err)
	require.Equal(t, 1, reads, "本地页面缓存命中后不应重复下载解析 PDF")
	require.Equal(t, "第三节 管理层讨论与分析", ext.MDA.Title)

	// 未找到任何年报全文时返回 ErrNotFound 哨兵错误
	emptySvc := &Service{
		LookupOrgID: func(ctx context.Context, code string) (string, string, error) { return "org1", "空公司", nil },
		QueryFilings: func(ctx context.Context, stockParam string, maxPages int) ([]cninfo.AnnualReportFiling, error) {
			return nil, nil
		},
		FetchActuals: func(ctx context.Context, code string) (map[int]*AnnualActuals, error) { return nil, nil },
	}
	_, err = emptySvc.ComparePlans(context.Background(), "SH688999", "空公司", 0, 3, "")
	require.ErrorIs(t, err, ErrNotFound)
}
