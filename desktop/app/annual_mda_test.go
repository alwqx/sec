package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alwqx/sec/annualreport"
	"github.com/alwqx/sec/internal/testpdf"
	"github.com/alwqx/sec/llm"
	"github.com/alwqx/sec/provider/cninfo"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const (
	desktopAnnual2024URL = "https://static.cninfo.com.cn/finalpage/2025-04-03/1222993920.PDF"
	desktopAnnual2025URL = "https://static.cninfo.com.cn/finalpage/2026-04-17/1225114741.PDF"
)

func TestAnnouncementItemMarksAShareAnnualReports(t *testing.T) {
	full := announcementItem(&cninfo.Announcement{
		ID: "1", SecCode: "600519", SecName: "贵州茅台", Title: "贵州茅台2025年年度报告",
		AdjunctURL: "finalpage/2026-04-17/1225114741.PDF",
	})
	require.Equal(t, true, full["summarizable"])
	require.Equal(t, 2025, full["annual_year"])

	summary := announcementItem(&cninfo.Announcement{
		ID: "2", SecCode: "600519", SecName: "贵州茅台", Title: "贵州茅台2025年年度报告摘要",
		AdjunctURL: "finalpage/2026-04-17/1225114731.PDF",
	})
	require.NotContains(t, summary, "annual_year", "年报摘要不含完整管理层讨论章节，不标为年报全文")

	hk := announcementItem(&cninfo.Announcement{
		ID: "3", SecCode: "00700", SecName: "腾讯控股", Title: "2025年年度报告",
		AdjunctURL: "finalpage/2026-04-17/1225114799.PDF",
	})
	require.NotContains(t, hk, "annual_year", "港股公告不标为 A 股年报")
}

func TestHandleAnnualReportPlanAndValidation(t *testing.T) {
	old := newDesktopAnnualService
	cacheDir := t.TempDir()
	rev24, rev25 := 100e8, 108e8
	np24, np25 := 20e8, 22e8
	newDesktopAnnualService = func() *annualreport.Service {
		return &annualreport.Service{
			CacheDir: cacheDir,
			LookupOrgID: func(ctx context.Context, code string) (string, string, error) {
				return "org600519", "贵州茅台", nil
			},
			QueryFilings: func(ctx context.Context, stockParam string, maxPages int) ([]cninfo.AnnualReportFiling, error) {
				return []cninfo.AnnualReportFiling{
					{ID: "1225114741", Code: "600519", Name: "贵州茅台", Title: "贵州茅台2025年年度报告", Date: "2026-04-17", Year: 2025, URL: desktopAnnual2025URL},
					{ID: "1222993920", Code: "600519", Name: "贵州茅台", Title: "贵州茅台2024年年度报告", Date: "2025-04-03", Year: 2024, URL: desktopAnnual2024URL},
				}, nil
			},
			ReadPDF: func(ctx context.Context, rawURL string) (*cninfo.Document, error) {
				doc, err := cninfo.DocumentURL(rawURL)
				if err != nil {
					return nil, err
				}
				if strings.Contains(rawURL, "1222993920") {
					doc.Pages = []cninfo.DocumentPage{
						{Number: 1, Text: "贵州茅台2024年年度报告"},
						{Number: 7, Text: "第三节 管理层讨论与分析\n一、经营情况讨论与分析\n2024年公司生产经营保持稳定。"},
						{Number: 21, Text: "六、公司关于公司未来发展的讨论与分析\n(三)经营计划\n2025年主要目标是：实现营业总收入较上年度增长 9% 左右。"},
						{Number: 22, Text: "第四节 公司治理\n治理规范。"},
					}
				} else {
					doc.Pages = []cninfo.DocumentPage{
						{Number: 1, Text: "贵州茅台2025年年度报告"},
						{Number: 8, Text: "第三节 管理层讨论与分析\n一、经营情况讨论与分析\n2025年公司稳健发展。"},
						{Number: 22, Text: "六、公司关于公司未来发展的讨论与分析\n(三)经营计划\n2026年持续夯实主业基础。"},
						{Number: 23, Text: "第四节 公司治理、环境和社会\n治理规范。"},
					}
				}
				return doc, nil
			},
			FetchActuals: func(ctx context.Context, code string) (map[int]*annualreport.AnnualActuals, error) {
				return map[int]*annualreport.AnnualActuals{
					2024: {Year: 2024, ReportDate: "2024-12-31", Revenue: &rev24, ParentNetProfit: &np24},
					2025: {Year: 2025, ReportDate: "2025-12-31", Revenue: &rev25, ParentNetProfit: &np25},
				}, nil
			},
		}
	}
	t.Cleanup(func() { newDesktopAnnualService = old })

	s := &desktopServer{dev: true}
	// 同时兼容 6 位代码（公告中心）和带交易所前缀代码（个股研究页）
	for _, query := range []string{"code=600519&year=2025", "code=SH600519&year=2025&url=" + desktopAnnual2025URL} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/annual-reports/plan?"+query, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var report annualreport.PlanReport
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &report))
		require.Equal(t, "SH600519", report.Code)
		require.Equal(t, "CNY", report.Currency)
		require.Equal(t, 1, report.RequestedYears)
		require.False(t, report.Short)
		require.Len(t, report.Comparisons, 1)
		require.Equal(t, 2025, report.Comparisons[0].TargetYear)
		require.InDelta(t, -1.0, *report.Comparisons[0].Items[0].GrowthDiff, 1e-6)
		require.NotNil(t, report.NextPlan)
		require.Equal(t, 2026, report.NextPlan.TargetYear)
	}

	// 参数错误与不支持市场/证券类型状态码校验（包括上证指数 SH000001、深市指数、ETF、公募基金、可转债）
	for query, code := range map[string]int{
		"":                                      http.StatusBadRequest,
		"code=bad":                              http.StatusBadRequest,
		"code=SH600519&year=1800":               http.StatusBadRequest,
		"code=SH600519&years=0":                 http.StatusBadRequest,
		"code=SH600519&url=https://evil.test/x": http.StatusBadRequest,
		"code=HK00700":                          http.StatusUnprocessableEntity,
		"code=$AAPL":                            http.StatusUnprocessableEntity,
		"code=SH000001":                         http.StatusUnprocessableEntity,
		"code=SZ399001":                         http.StatusUnprocessableEntity,
		"code=SH510300":                         http.StatusUnprocessableEntity,
		"code=OF005827":                         http.StatusUnprocessableEntity,
		"code=SH113050":                         http.StatusUnprocessableEntity,
	} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/annual-reports/plan?"+query, nil))
		require.Equal(t, code, w.Code, query)
	}

	// 未找到任何年度报告全文时返回 404（非 502）
	newDesktopAnnualService = func() *annualreport.Service {
		return &annualreport.Service{
			LookupOrgID: func(ctx context.Context, code string) (string, string, error) { return "org688999", "次新股", nil },
			QueryFilings: func(ctx context.Context, stockParam string, maxPages int) ([]cninfo.AnnualReportFiling, error) {
				return nil, nil
			},
			FetchActuals: func(ctx context.Context, code string) (map[int]*annualreport.AnnualActuals, error) { return nil, nil },
		}
	}
	w404 := httptest.NewRecorder()
	s.Handler().ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "/api/v1/annual-reports/plan?code=SH688999", nil))
	require.Equal(t, http.StatusNotFound, w404.Code, w404.Body.String())
}

func TestHandleAIAnnualReportSummary(t *testing.T) {
	defer gock.Off()
	isolateHome(t)
	s := &desktopServer{dev: true, workspace: workspaceStore{path: filepath.Join(t.TempDir(), "workspace.json")}}
	configureAIValuation(t, s)

	gock.New("https://static.cninfo.com.cn").Get("/finalpage/2025-04-03/1222993920.PDF").Reply(200).
		Body(bytes.NewReader(testpdf.Build(
			"贵州茅台2024年年度报告\n第一节 释义",
			"第三节 管理层讨论与分析\n一、经营情况讨论与分析\n报告期内实现营业总收入 1741.44 亿元。\n六、公司关于公司未来发展的讨论与分析\n(三)经营计划\n2025年计划营业总收入较上年度增长 9% 左右。",
			"第四节 公司治理\n董事会运作规范，附注编号 99999。",
		)))

	var sent map[string]any
	gock.New("https://model.example").Post("/v1/chat/completions").MatchHeader("Authorization", "Bearer "+aiValuationKey).
		AddMatcher(func(r *http.Request, _ *gock.Request) (bool, error) {
			data, err := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(data))
			if err == nil {
				err = json.Unmarshal(data, &sent)
			}
			return err == nil, err
		}).Reply(200).JSON(map[string]any{
		"model": "served",
		"choices": []any{map[string]any{
			"finish_reason": "stop",
			"message": map[string]any{
				"role":    "assistant",
				"content": `{"sections":[{"text":"2024 年实现营业总收入 1741.44 亿元，管理层计划 2025 年营业总收入增长 9% 左右。","pages":[2]}]}`,
			},
		}},
	})

	r := httptest.NewRequest(http.MethodPost, "/api/v1/ai/annual-reports/summary", strings.NewReader(`{"url":"`+desktopAnnual2024URL+`"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var result llm.AnnualReportSummary
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, 2024, result.ReportYear)
	require.Equal(t, "第三节 管理层讨论与分析", result.SectionTitle)
	require.Equal(t, 2, result.StartPage)
	require.Equal(t, 2, result.EndPage)
	require.True(t, result.Check.OK(), result.Check)
	require.NotContains(t, sent["messages"].([]any)[1].(map[string]any)["content"], "99999", "非管理层讨论章节不发给模型")

	// 年报摘要 PDF 缺章节时返回 422 和具体原因
	summaryURL := "https://static.cninfo.com.cn/finalpage/2025-04-03/1222993909.PDF"
	gock.New("https://static.cninfo.com.cn").Get("/finalpage/2025-04-03/1222993909.PDF").Reply(200).
		Body(bytes.NewReader(testpdf.Build("贵州茅台2024年年度报告摘要\n一、重要提示")))
	r2 := httptest.NewRequest(http.MethodPost, "/api/v1/ai/annual-reports/summary", strings.NewReader(`{"url":"`+summaryURL+`"}`))
	r2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	s.Handler().ServeHTTP(w2, r2)
	require.Equal(t, http.StatusUnprocessableEntity, w2.Code, w2.Body.String())
	require.Contains(t, w2.Body.String(), "年度报告摘要")

	// 未知请求字段（仅允许 url 和 profile）返回 400
	r3 := httptest.NewRequest(http.MethodPost, "/api/v1/ai/annual-reports/summary", strings.NewReader(`{"url":"`+desktopAnnual2024URL+`","code":"SH600519"}`))
	r3.Header.Set("Content-Type", "application/json")
	w3 := httptest.NewRecorder()
	s.Handler().ServeHTTP(w3, r3)
	require.Equal(t, http.StatusBadRequest, w3.Code, w3.Body.String())
	require.True(t, gock.IsDone())
}
