package annualreport

import (
	"strings"
	"testing"

	"github.com/alwqx/sec/provider/cninfo"
	"github.com/stretchr/testify/require"
)

func makeDoc(pages ...string) *cninfo.Document {
	doc := &cninfo.Document{
		ID:   "1222993920",
		URL:  "https://static.cninfo.com.cn/finalpage/2025-04-03/1222993920.PDF",
		AsOf: "2025-04-03",
	}
	for i, text := range pages {
		doc.Pages = append(doc.Pages, cninfo.DocumentPage{Number: i + 1, Text: text})
	}
	return doc
}

func TestExtractSSEShareFormat(t *testing.T) {
	doc := makeDoc(
		"某酒业股份有限公司2024年年度报告\n1 / 60\n公司代码：600519",
		"某酒业股份有限公司2024年年度报告\n2 / 60\n目录\n第一节 释义 ........ 3\n第二节 公司简介和主要财务指标 ........ 3\n第三节 管理层讨论与分析 ........ 4\n第四节 公司治理 ........ 7\n第十节 财务报告 ........ 20",
		"某酒业股份有限公司2024年年度报告\n3 / 60\n第一节 释义\n本报告中公司指某酒业。\n第二节 公司简介和主要财务指标\n法定代表人：张三",
		"某酒业股份有限公司2024年年度报告\n4 / 60\n第三节 管理层讨论与分析\n一、经营情况讨论与分析\n2024年公司扎实推进生产经营，营业总收入与利润稳步增长，核心产品保持良好竞争力。",
		"某酒业股份有限公司2024年年度报告\n5 / 60\n二、报告期内公司所处行业情况\n白酒行业进入存量竞争阶段，头部企业集中度持续提升。详见第十节财务报告附注。",
		"某酒业股份有限公司2024年年度报告\n6 / 60\n六、公司关于公司未来发展的讨论与分析\n(一)行业格局和趋势\n消费需求趋于理性。\n(三)经营计划\n√适用 □不适用\n2025年主要目标是：实现营业总收入较上年度增长9%左右，完成固定资产投资47.11亿元。\n（一）筑牢核心业务根基，巩固发展主航道。持续强化质量管理。\n(四)可能面对的风险\n√适用 □不适用\n宏观经济波动及市场竞争加剧风险。",
		"某酒业股份有限公司2024年年度报告\n7 / 60\n第四节 公司治理\n一、公司治理相关情况说明\n公司严格按照公司法运作。",
	)

	got, err := Extract(doc, 0, "")
	require.NoError(t, err)
	require.Equal(t, 2024, got.ReportYear)
	require.Equal(t, "第三节 管理层讨论与分析", got.MDA.Title)
	require.Equal(t, 4, got.MDA.StartPage)
	require.Equal(t, 6, got.MDA.EndPage)
	require.Len(t, got.Pages, 3)
	require.NotContains(t, got.MDA.Text, "4 / 60", "应清理页码页眉")
	require.NotContains(t, got.MDA.Text, "公司严格按照公司法运作", "不应越界到第四节")
	require.Contains(t, got.MDA.Headings, "一、经营情况讨论与分析")
	require.Contains(t, got.MDA.Headings, "六、公司关于公司未来发展的讨论与分析")

	require.NotNil(t, got.Outlook)
	require.Equal(t, "六、公司关于公司未来发展的讨论与分析", got.Outlook.Title)
	require.Equal(t, 6, got.Outlook.StartPage)

	require.NotNil(t, got.Plan)
	require.Equal(t, "(三)经营计划", got.Plan.Title)
	require.Contains(t, got.Plan.Text, "实现营业总收入较上年度增长9%左右")
	require.Contains(t, got.Plan.Text, "筑牢核心业务根基", "计划内的编号段落不应截断经营计划")
	require.NotContains(t, got.Plan.Text, "宏观经济波动", "应在(四)可能面对的风险处结束")

	require.Len(t, got.Targets, 2)
	require.Equal(t, MetricRevenue, got.Targets[0].Metric)
	require.InDelta(t, 9.0, *got.Targets[0].TargetGrowth, 1e-6)
	require.Equal(t, ComparatorApprox, got.Targets[0].Comparator)
	require.Equal(t, MetricFixedAssetInvestment, got.Targets[1].Metric)
	require.InDelta(t, 47.11e8, *got.Targets[1].TargetAmount, 1)
}

func TestExtractSZSEFormatSkipsPlanReviewAndInvestorVisits(t *testing.T) {
	doc := makeDoc(
		"2024年年度报告\n第一节 重要提示、目录和释义",
		"目录\n第一节 重要提示、目录和释义 .... 1\n第三节 管理层讨论与分析 .... 3\n第四节 公司治理 .... 5",
		"第三节 管理层讨论与分析\n一、报告期内公司所处行业情况\n公司深耕新能源电池制造，全年产能利用率提升。",
		"十一、公司未来发展的展望\n（三）2024年经营计划的完成情况\n年初规划：2024年营业总收入力争实现20%增长。报告期内，2024年公司实现营业总收入891.75亿元，同比增长7.09%。\n（四）2025年发展目标\n2025年主要发展目标是：实现营业总收入同比增长8%-12%。\n（五）可能面对的风险\n原材料价格波动风险。\n十二、报告期内接待调研、沟通、采访等活动登记表\n2024-05-10 机构调研 120 人。",
		"第四节 公司治理\n股东大会运行规范。",
	)

	got, err := Extract(doc, 2024, "2024年年度报告")
	require.NoError(t, err)
	require.Equal(t, 3, got.MDA.StartPage)
	require.Equal(t, 4, got.MDA.EndPage)
	require.NotNil(t, got.Outlook)
	require.Equal(t, "十一、公司未来发展的展望", got.Outlook.Title)
	require.NotContains(t, got.Outlook.Text, "接待调研", "未来发展展望应在十二节之前结束")

	require.NotNil(t, got.Plan)
	require.Equal(t, "（四）2025年发展目标", got.Plan.Title, "应跳过2024年经营计划的完成情况回顾")
	require.Len(t, got.Targets, 1)
	require.Equal(t, KindGrowthRange, got.Targets[0].Kind)
	require.InDelta(t, 8.0, *got.Targets[0].TargetGrowthMin, 1e-6)
	require.InDelta(t, 12.0, *got.Targets[0].TargetGrowthMax, 1e-6)
}

func TestExtractBSEFormatAndBankRunningHeaders(t *testing.T) {
	// 1. 北交所版式：第四节为管理层讨论与分析，前半部分有「(一) 经营计划」回顾本年，后面「三、未来展望 -> (三) 经营计划或目标」才是下一年计划。
	bse := makeDoc(
		"目录\n第三节 会计数据和财务指标 ... 2\n第四节 管理层讨论与分析 ... 3\n第五节 重大事件 ... 5",
		"第三节 会计数据和财务指标\n资产总计 20 亿元。",
		"第四节 管理层讨论与分析\n二、经营情况回顾\n(一) 经营计划\n报告期内，公司实现营业收入 14.43 亿元，较上年同期增长 84.92%。",
		"三、未来展望\n(三) 经营计划或目标\n2025年公司预计实现营业收入 20 亿元以上，持续加大重组胶原蛋白研发投入。\n(四) 不确定性因素\n行业监管政策变化。",
		"第五节 重大事件\n诉讼仲裁事项：无。",
	)
	gotBSE, err := Extract(bse, 2024, "2024年年度报告")
	require.NoError(t, err)
	require.Equal(t, "第四节 管理层讨论与分析", gotBSE.MDA.Title)
	require.Equal(t, 3, gotBSE.MDA.StartPage)
	require.Equal(t, 4, gotBSE.MDA.EndPage)
	require.NotNil(t, gotBSE.Plan)
	require.Equal(t, "(三) 经营计划或目标", gotBSE.Plan.Title)
	require.Len(t, gotBSE.Targets, 1)
	require.Equal(t, ComparatorMin, gotBSE.Targets[0].Comparator)
	require.InDelta(t, 20e8, *gotBSE.Targets[0].TargetAmount, 1)

	// 2. 银行版式：「第三章 管理层讨论与分析」作为每页页眉重复出现，且采用 3.7 / 3.7.2 编号。
	bank := makeDoc(
		"目录\n第二章 会计数据和财务指标 ... 2\n第三章 管理层讨论与分析 ... 3\n第四章 公司治理 ... 5",
		"第二章 会计数据和财务指标\n不良贷款率 1.06%。",
		"第三章 管理层讨论与分析\n3.1 总体经营情况\n本行坚持稳健经营，净息差保持行业合理水平，资产质量总体平稳。",
		"第三章 管理层讨论与分析\n3.7 未来展望\n3.7.2 经营计划\n2025年，本行坚持风险防控第一生命线，持续优化零售与对公业务结构，保持资产质量稳定。",
		"第四章 公司治理\n4.1 公司治理概况\n董事会勤勉尽责。",
	)
	gotBank, err := Extract(bank, 2024, "2024年年度报告")
	require.NoError(t, err)
	require.Equal(t, "第三章 管理层讨论与分析", gotBank.MDA.Title)
	require.Equal(t, 3, gotBank.MDA.StartPage)
	require.Equal(t, 4, gotBank.MDA.EndPage, "每页重复的同名章页眉不应提前截断章节")
	require.Equal(t, 1, strings.Count(gotBank.MDA.Text, "第三章 管理层讨论与分析"), "后续页的重复章页眉应被清理")
	require.NotNil(t, gotBank.Outlook)
	require.Equal(t, "3.7 未来展望", gotBank.Outlook.Title)
	require.NotNil(t, gotBank.Plan)
	require.Equal(t, "3.7.2 经营计划", gotBank.Plan.Title)
	require.Empty(t, gotBank.Targets, "定性经营计划不应臆造数字目标")
}

func TestExtractLegacy2020AndDividerCaption(t *testing.T) {
	doc := makeDoc(
		"目录\n第三节 公司业务概要 ... 2\n第四节 经营情况讨论与分析 ... 3\n第五节 重要事项 ... 4",
		"第三节 公司业务概要\n主要业务为工程建设。",
		"第四节经营情况讨论与分析　　渝湘复线高速公路项目\n一、经营情况讨论与分析\n全年工程项目推进顺利。\n三、公司关于公司未来发展的讨论与分析\n(三) 经营计划\n今年的经营目标是：一是营业总收入较上年度增长10.5%左右;二是完成基本建设投资68.21\n亿元。",
		"第五节重要事项　　三亚湾生态修复工程\n利润分配方案。",
	)
	got, err := Extract(doc, 2020, "2020年年度报告")
	require.NoError(t, err)
	require.Equal(t, "第四节 经营情况讨论与分析", got.MDA.Title)
	require.Equal(t, 3, got.MDA.StartPage)
	require.Equal(t, 3, got.MDA.EndPage)
	require.Len(t, got.Targets, 2)
	require.InDelta(t, 10.5, *got.Targets[0].TargetGrowth, 1e-6)
	require.InDelta(t, 68.21e8, *got.Targets[1].TargetAmount, 1, "跨行拆分的 68.21\\n亿元 应正确合并提取")
}

func TestExtractMissingAndInvalidSections(t *testing.T) {
	// 1. 年报摘要 PDF
	summaryDoc := makeDoc("某公司2024年年度报告摘要\n一、重要提示\n本年度报告摘要来自年度报告全文。")
	_, err := Extract(summaryDoc, 2024, "")
	require.ErrorIs(t, err, ErrSection)
	require.ErrorContains(t, err, "年度报告摘要")

	// 2. 完全缺少管理层讨论章节（有正常中文正文，但没有该章节）
	missingDoc := makeDoc(
		"第一节 释义\n在本年度报告中，除非文义另有所指，下列词语具有如下含义：本公司指某科技股份有限公司，报告期指本会计年度。",
		"第二节 财务报告\n会计师事务所为本公司出具了标准无保留意见的审计报告，财务报表在所有重大方面按照企业会计准则编制，公允反映财务状况。",
	)
	_, err = Extract(missingDoc, 2024, "")
	require.ErrorIs(t, err, ErrSection)
	require.ErrorContains(t, err, "未在年报 PDF 中定位到")

	// 2b. 内嵌中文字体缺少 Unicode 映射，仅提取出零星数字、乱码和极少数附页汉字
	unmappedFontDoc := makeDoc("2024 1 / 300", "123,456.78 9.5%")
	_, err = Extract(unmappedFontDoc, 2024, "")
	require.ErrorIs(t, err, ErrSection)
	require.ErrorContains(t, err, "Unicode 映射")

	sparseHanDoc := makeDoc(strings.Repeat("12345.67 ABCD ", 300), strings.Repeat("审计签字页补充说明", 15))
	_, err = Extract(sparseHanDoc, 2024, "")
	require.ErrorIs(t, err, ErrSection)
	require.ErrorContains(t, err, "Unicode 映射")

	// 3. 只有章节标题、正文过短（例如仅一句引用）
	shortDoc := makeDoc("第三节 管理层讨论与分析\n详见附件。", "第四节 公司治理\n公司治理结构完善。")
	_, err = Extract(shortDoc, 2024, "")
	require.ErrorIs(t, err, ErrSection)
	require.ErrorContains(t, err, "正文过短")

	// 4. 经营计划勾选「不适用」且有单页损坏记录
	naDoc := makeDoc(
		"第三节 管理层讨论与分析\n一、经营情况讨论与分析\n本年度公司主营业务稳定发展，各项生产经营工作有序推进，客户结构进一步优化。",
		"六、关于公司未来发展的讨论与分析\n(三)经营计划\n□适用 √不适用",
		"第四节 公司治理\n治理规范。",
	)
	naDoc.FailedPages = []int{2, 9}
	got, err := Extract(naDoc, 2024, "2024年年度报告")
	require.NoError(t, err)
	require.Nil(t, got.Plan)
	require.Empty(t, got.Targets)
	joinedNotes := strings.Join(got.Notes, "；")
	require.Contains(t, joinedNotes, "不适用")
	require.Contains(t, joinedNotes, "第 2 页")
	require.NotContains(t, joinedNotes, "第 9 页", "章节范围外的失败页不误报到本章节")
}
