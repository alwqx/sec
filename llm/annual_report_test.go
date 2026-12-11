package llm

import (
	"context"
	"strings"
	"testing"

	"github.com/alwqx/sec/annualreport"
	"github.com/alwqx/sec/provider/cninfo"
	"github.com/stretchr/testify/require"
)

const annualTestURL = "https://static.cninfo.com.cn/finalpage/2025-04-03/1222993920.PDF"

func TestAnnualReportSummarizerExtractsMDAAndVerifiesNumbers(t *testing.T) {
	readCalls := 0
	reader := func(ctx context.Context, url string) (*cninfo.Document, error) {
		readCalls++
		doc, err := cninfo.DocumentURL(url)
		require.NoError(t, err)
		doc.Pages = []cninfo.DocumentPage{
			{Number: 1, Text: "某公司2024年年度报告\n第一节 释义\n公司代码 600519"},
			{Number: 2, Text: "目录\n第三节 管理层讨论与分析 .... 3\n第四节 公司治理 .... 5\n第十节 财务报告 .... 6"},
			{Number: 3, Text: "第三节 管理层讨论与分析\n一、经营情况讨论与分析\n单位：亿元\n报告期内实现营业总收入 1,741.44 亿元，同比增长 15.66%。"},
			{Number: 4, Text: "六、公司关于公司未来发展的讨论与分析\n(三)经营计划\n2025年主要目标是：实现营业总收入较上年度增长 9% 左右，完成固定资产投资 47.11 亿元。"},
			{Number: 5, Text: "第四节 公司治理\n董事会召开会议 99 次。"},
			{Number: 6, Text: "第十节 财务报告\n附注明细金额 88,888 万元。"},
		}
		return doc, nil
	}

	fake := &Fake{Replies: []FakeReply{
		FakeText(`{"sections":[
			{"text":"2024 年实现营业总收入 1,741.44 亿元，同比增长 15.66%。","pages":[3]},
			{"text":"管理层计划 2025 年营业总收入较上年度增长 9% 左右，固定资产投资 47.11 亿元。","pages":[4]}
		]}`),
	}}
	s := AnnualReportSummarizer{
		Client:   fake,
		Model:    Model{Profile: "default", API: "openai", BaseURL: "http://localhost/v1", Name: "qwen"},
		CacheDir: t.TempDir(),
		Read:     reader,
	}

	res, err := s.Summarize(context.Background(), annualTestURL)
	require.NoError(t, err)
	require.Equal(t, 1, readCalls)
	require.Equal(t, 2024, res.ReportYear)
	require.Equal(t, "第三节 管理层讨论与分析", res.SectionTitle)
	require.Equal(t, 3, res.StartPage)
	require.Equal(t, 4, res.EndPage)
	require.Equal(t, 6, res.PageCount)
	require.True(t, res.Check.OK(), res.Check.String())
	require.Contains(t, res.Text, "（PDF 第 3 页）")
	require.Contains(t, res.Text, "（PDF 第 4 页）")
	require.Contains(t, res.Disclaimer, "不构成投资建议")

	// 验证发给模型的正文只包含第 3、4 页的 MD&A，不含第 5 页公司治理和第 6 页财务报告附注。
	require.Len(t, fake.Requests, 1)
	sent := fake.Requests[0].Messages[0].Text
	require.Contains(t, sent, `"page":3`)
	require.Contains(t, sent, `"page":4`)
	require.NotContains(t, sent, "88,888", "财务附注不应发给模型")
	require.NotContains(t, sent, `"page":5`, "公司治理章节不应发给模型")

	// 第二次调用命中缓存，不再读取 PDF 或请求模型。
	s.Model.Profile = "other"
	cached, err := s.Summarize(context.Background(), annualTestURL)
	require.NoError(t, err)
	require.True(t, cached.Cached)
	require.Equal(t, "other", cached.Profile)
	require.Equal(t, 1, readCalls)
	require.Len(t, fake.Requests, 1)
}

func TestAnnualReportSummarizerRejectsNonMDAPageCitationAndMissingSection(t *testing.T) {
	// 1. 模型引用了 MD&A 之外的页码时直接拒绝
	reader := func(ctx context.Context, url string) (*cninfo.Document, error) {
		doc, _ := cninfo.DocumentURL(url)
		doc.Pages = []cninfo.DocumentPage{
			{Number: 3, Text: "第三节 管理层讨论与分析\n一、经营情况讨论与分析\n报告期内公司主营业务稳步推进，实现营业收入 50 亿元。"},
			{Number: 5, Text: "第四节 公司治理\n治理规范。"},
		}
		return doc, nil
	}
	fake := &Fake{Replies: []FakeReply{FakeText(`{"sections":[{"text":"实现营业收入 50 亿元。","pages":[5]}]}`)}}
	s := AnnualReportSummarizer{Client: fake, Model: Model{Name: "test"}, Read: reader}
	_, err := s.Summarize(context.Background(), annualTestURL)
	require.ErrorIs(t, err, ErrAnnualReportSummary)
	require.ErrorContains(t, err, "不存在的 PDF 页码")

	// 2. 年报摘要 PDF 缺章节时原样返回 annualreport.ErrSection，不请求模型
	summaryReader := func(ctx context.Context, url string) (*cninfo.Document, error) {
		doc, _ := cninfo.DocumentURL(url)
		doc.Pages = []cninfo.DocumentPage{{Number: 1, Text: "2024年年度报告摘要\n重要提示"}}
		return doc, nil
	}
	fake2 := &Fake{}
	s2 := AnnualReportSummarizer{Client: fake2, Model: Model{Name: "test"}, Read: summaryReader}
	_, err = s2.Summarize(context.Background(), annualTestURL)
	require.ErrorIs(t, err, annualreport.ErrSection)
	require.True(t, strings.Contains(err.Error(), "年度报告摘要"))
	require.Empty(t, fake2.Requests)
}

func TestCapAnnualMDAPagesReportsOmittedPageRanges(t *testing.T) {
	chunk40k := strings.Repeat("经", 40000)
	pages := []cninfo.DocumentPage{
		{Number: 10, Text: chunk40k},
		{Number: 11, Text: chunk40k},
		{Number: 12, Text: chunk40k},
		{Number: 13, Text: chunk40k},
		{Number: 14, Text: "十一、公司未来发展的展望\n" + strings.Repeat("展", 10000)},
	}
	ext := &annualreport.ExtractedReport{
		MDA:     annualreport.Section{Title: "第三节 管理层讨论与分析", StartPage: 10, EndPage: 14, RuneCount: 170000},
		Outlook: &annualreport.Subsection{Title: "十一、公司未来发展的展望", StartPage: 14, EndPage: 14, RuneCount: 10012},
		Pages:   pages,
	}
	selected, note := capAnnualMDAPages(ext)
	require.NotEmpty(t, selected)
	require.Contains(t, note, "第 10–12、14 页参与摘要")
	require.Contains(t, note, "省略 PDF 第 13 页")
	require.Contains(t, note, "第 12 页仅保留前 5000 字")
}
