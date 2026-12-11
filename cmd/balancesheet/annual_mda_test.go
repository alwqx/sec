package balancesheet

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alwqx/sec/annualreport"
	"github.com/alwqx/sec/llm"
	"github.com/alwqx/sec/provider/cninfo"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const testAnnualPDFURL = "https://static.cninfo.com.cn/finalpage/2025-04-03/1222993920.PDF"

func runAnnualCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewBalanceSheetDownloadCLI()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func mockAnnualService(t *testing.T) *int {
	t.Helper()
	old := newAnnualService
	cacheDir := t.TempDir()
	rev2024, rev2025 := 100e8, 112e8
	np2024, np2025 := 20e8, 23e8
	pdfReads := 0
	svc := &annualreport.Service{
		CacheDir: cacheDir,
		LookupOrgID: func(ctx context.Context, code string) (string, string, error) {
			return "org600519", "贵州茅台", nil
		},
		QueryFilings: func(ctx context.Context, stockParam string, maxPages int) ([]cninfo.AnnualReportFiling, error) {
			return []cninfo.AnnualReportFiling{
				{ID: "1225114741", Code: "600519", Name: "贵州茅台", Title: "贵州茅台2025年年度报告", Date: "2026-04-17", Year: 2025, URL: "https://static.cninfo.com.cn/finalpage/2026-04-17/1225114741.PDF"},
				{ID: "1222993920", Code: "600519", Name: "贵州茅台", Title: "贵州茅台2024年年度报告", Date: "2025-04-03", Year: 2024, URL: testAnnualPDFURL},
			}, nil
		},
		ReadPDF: func(ctx context.Context, rawURL string) (*cninfo.Document, error) {
			pdfReads++
			doc, err := cninfo.DocumentURL(rawURL)
			if err != nil {
				return nil, err
			}
			if strings.Contains(rawURL, "1222993920") {
				doc.Pages = []cninfo.DocumentPage{
					{Number: 1, Text: "贵州茅台2024年年度报告"},
					{Number: 7, Text: "第三节 管理层讨论与分析\n一、经营情况讨论与分析\n2024年实现营业总收入 100.00 亿元。"},
					{Number: 21, Text: "六、公司关于公司未来发展的讨论与分析\n(三)经营计划\n2025年主要目标是：实现营业总收入较上年度增长 10% 左右。"},
					{Number: 22, Text: "第四节 公司治理\n治理规范。"},
				}
			} else {
				doc.Pages = []cninfo.DocumentPage{
					{Number: 1, Text: "贵州茅台2025年年度报告"},
					{Number: 8, Text: "第三节 管理层讨论与分析\n一、经营情况讨论与分析\n2025年实现营业总收入 112.00 亿元。"},
					{Number: 22, Text: "六、公司关于公司未来发展的讨论与分析\n(三)经营计划\n2026年坚持稳健经营，持续推动高质量发展。"},
					{Number: 23, Text: "第四节 公司治理、环境和社会\n治理规范。"},
				}
			}
			return doc, nil
		},
		FetchActuals: func(ctx context.Context, code string) (map[int]*annualreport.AnnualActuals, error) {
			return map[int]*annualreport.AnnualActuals{
				2024: {Year: 2024, ReportDate: "2024-12-31", Revenue: &rev2024, ParentNetProfit: &np2024},
				2025: {Year: 2025, ReportDate: "2025-12-31", Revenue: &rev2025, ParentNetProfit: &np2025},
			}, nil
		},
	}
	newAnnualService = func() *annualreport.Service { return svc }
	t.Cleanup(func() { newAnnualService = old })
	return &pdfReads
}

func TestAnnualReportCLIMDAAndPlan(t *testing.T) {
	defer gock.Off()
	_ = mockAnnualService(t)

	// 1. 直接通过巨潮 PDF 链接提取章节（--mda --json）
	out, err := runAnnualCLI(t, "--mda", testAnnualPDFURL, "--json")
	require.NoError(t, err)
	var ext annualreport.ExtractedReport
	require.NoError(t, json.Unmarshal([]byte(out), &ext))
	require.Equal(t, 2024, ext.ReportYear)
	require.Equal(t, "第三节 管理层讨论与分析", ext.MDA.Title)
	require.Len(t, ext.Targets, 1)

	// 2. 按证券代码和年份提取文本
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,ESG,,";`)
	out, err = runAnnualCLI(t, "600519", "-y", "2024", "--mda")
	require.NoError(t, err)
	require.Contains(t, out, "【A 股年报章节提取】贵州茅台（SH600519）")
	require.Contains(t, out, "实现营业总收入较上年度增长 10% 左右")

	// 3. 经营计划兑现对照（--plan --json 及文本输出）
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,ESG,,";`)
	out, err = runAnnualCLI(t, "600519", "--plan", "--json")
	require.NoError(t, err)
	var planReport annualreport.PlanReport
	require.NoError(t, json.Unmarshal([]byte(out), &planReport))
	require.Equal(t, "SH600519", planReport.Code)
	require.Equal(t, "CNY", planReport.Currency)
	require.Equal(t, 3, planReport.RequestedYears)
	require.True(t, planReport.Short)
	require.Len(t, planReport.Comparisons, 1)
	require.Equal(t, 2025, planReport.Comparisons[0].TargetYear)
	require.InDelta(t, 2.0, *planReport.Comparisons[0].Items[0].GrowthDiff, 1e-6)

	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,ESG,,";`)
	out, err = runAnnualCLI(t, "600519", "--plan")
	require.NoError(t, err)
	require.Contains(t, out, "【经营计划兑现对照】贵州茅台（SH600519）")
	require.Contains(t, out, "+2.00 个百分点")
}

func TestAnnualReportCLISummaryAndValidation(t *testing.T) {
	defer gock.Off()
	pdfReads := mockAnnualService(t)

	summaryCacheDir := t.TempDir()
	oldSummarizer := openAnnualSummarizer
	fake := &llm.Fake{Replies: []llm.FakeReply{
		llm.FakeText(`{"sections":[{"text":"2024 年实现营业总收入 100.00 亿元。","pages":[7]},{"text":"管理层计划 2025 年营业总收入增长 10% 左右。","pages":[21]}]}`),
	}}
	openAnnualSummarizer = func(cmd *cobra.Command) (*llm.AnnualReportSummarizer, error) {
		return &llm.AnnualReportSummarizer{
			Client:   fake,
			Model:    llm.Model{Profile: "test", API: "openai", BaseURL: "http://localhost/v1", Name: "fake-model"},
			CacheDir: summaryCacheDir,
			Read:     newAnnualService().ReadDocument,
		}, nil
	}
	t.Cleanup(func() { openAnnualSummarizer = oldSummarizer })

	out, err := runAnnualCLI(t, "--summary", testAnnualPDFURL)
	require.NoError(t, err)
	require.Equal(t, 1, *pdfReads)
	require.Contains(t, out, "【AI 年报管理层讨论摘要】2024 年报")
	require.Contains(t, out, "PDF 第 7–21 页")
	require.Contains(t, out, "不构成投资建议")

	// 按代码执行 --summary：AI 摘要缓存已命中时不应重新下载/读取 PDF（即使清空页面缓存也 0 次 ReadPDF）
	newAnnualService().CacheDir = t.TempDir()
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,ESG,,";`)
	outCached, err := runAnnualCLI(t, "600519", "-y", "2024", "--summary")
	require.NoError(t, err)
	require.Equal(t, 1, *pdfReads, "AI 摘要缓存命中时不应提前下载或解析 PDF")
	require.Contains(t, outCached, "缓存生成于")

	// 参数组合校验（不发起任何网络请求）
	gock.Intercept()
	gock.CleanUnmatchedRequest()
	for _, badArgs := range [][]string{
		{"600519", "--ai", "default"},
		{"600519", "--years", "5"},
		{"600519", "--mda", "--plan"},
		{"600519", "--mda", "-o", "/tmp"},
		{"--plan", testAnnualPDFURL},
		{"--mda", "-y", "2024", testAnnualPDFURL},
		{"--mda", "https://evil.example/a.pdf"},
		{testAnnualPDFURL},
	} {
		_, err := runAnnualCLI(t, badArgs...)
		require.Error(t, err, badArgs)
	}
	require.Empty(t, gock.GetUnmatchedRequests())

	// 美股、港股、指数（上证指数 SH000001）与场内 ETF 均明确提示暂不支持，绝不把 SH000001 误查为平安银行
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="台积电,41,tsm,tsm,台积电,,台积电,99,1,ESG,,";`)
	_, err = runAnnualCLI(t, "TSM", "--plan")
	require.ErrorContains(t, err, "暂不支持")

	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="上证指数,12,000001,sh000001,上证指数,,上证指数,99,1,,,";`)
	_, err = runAnnualCLI(t, "SH000001", "--plan")
	require.ErrorContains(t, err, "暂不支持")
	require.ErrorContains(t, err, "指数")

	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).
		BodyString(`var suggestvalue="沪深300ETF,22,510300,sh510300,沪深300ETF,,沪深300ETF,99,1,,,";`)
	_, err = runAnnualCLI(t, "SH510300", "--mda")
	require.ErrorContains(t, err, "暂不支持")
}
