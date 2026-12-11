package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/annualreport"
	"github.com/alwqx/sec/llm"
	"github.com/alwqx/sec/provider/cninfo"
)

const annualPlanTimeout = 2 * time.Minute

// newDesktopAnnualService 在单测中可替换为离线假实现。
var newDesktopAnnualService = annualreport.NewService

// handleAnnualReportPlan 确定性地对照某一年（或近几年）的上一年年报经营计划与本年财报实际结果（GET /api/v1/annual-reports/plan），不调用 AI 模型。
func (s *desktopServer) handleAnnualReportPlan(w http.ResponseWriter, r *http.Request) {
	rawCode := strings.TrimSpace(r.URL.Query().Get("code"))
	if rawCode == "" {
		writeError(w, http.StatusBadRequest, "缺少 code 参数")
		return
	}
	exCode, _, err := annualreport.NormalizeAShareStock(rawCode, "")
	if errors.Is(err, annualreport.ErrUnsupported) {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的沪深北 A 股证券代码")
		return
	}

	var targetYear int
	if yearText := strings.TrimSpace(r.URL.Query().Get("year")); yearText != "" {
		y, err := strconv.Atoi(yearText)
		if err != nil || y < 1990 || y > 2100 {
			writeError(w, http.StatusBadRequest, "无效的报告年度")
			return
		}
		targetYear = y
	}

	yearsCount := 3
	if yearsText := strings.TrimSpace(r.URL.Query().Get("years")); yearsText != "" {
		n, err := strconv.Atoi(yearsText)
		if err != nil || n < 1 || n > 10 {
			writeError(w, http.StatusBadRequest, "对照年数须在 1 到 10 之间")
			return
		}
		yearsCount = n
	}

	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL != "" {
		doc, err := cninfo.DocumentURL(rawURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rawURL = doc.URL
	}

	ctx, cancel := context.WithTimeout(r.Context(), annualPlanTimeout)
	defer cancel()

	report, err := newDesktopAnnualService().ComparePlans(ctx, exCode, "", targetYear, yearsCount, rawURL)
	switch {
	case err == nil:
		writeJSON(w, report)
	case r.Context().Err() != nil:
	case ctx.Err() != nil:
		writeError(w, http.StatusGatewayTimeout, "读取年报并对照经营计划超时，请稍后重试")
	case errors.Is(err, cninfo.ErrStockNotFound):
		writeLookupOrgIDError(w, err)
	case errors.Is(err, annualreport.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, annualreport.ErrUnsupported), errors.Is(err, annualreport.ErrSection):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	default:
		slog.ErrorContext(ctx, "对照年报经营计划失败", "code", exCode, "year", targetYear, "error", err)
		writeError(w, http.StatusBadGateway, "年报或财务数据获取失败，请稍后重试")
	}
}

// handleAIAnnualReportSummary 提取巨潮 A 股年报 PDF 中的「管理层讨论与分析」章节并生成带页码引用与数字核对的 AI 摘要。
// 只接收巨潮 CDN PDF 链接和配置名，不接受前端提交的正文或提示词。
func (s *desktopServer) handleAIAnnualReportSummary(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL     string `json:"url"`
		Profile string `json:"profile"`
	}
	if !s.readAIRequest(w, r, &in) {
		return
	}
	doc, err := cninfo.DocumentURL(in.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	client, model, _, ok := s.openAIModel(w, r, in.Profile)
	if !ok {
		return
	}
	cacheDir, err := llm.DefaultCacheDir("annual-reports")
	if err != nil {
		slog.WarnContext(r.Context(), "无法创建年报摘要缓存目录，本次不缓存", "error", err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()

	summarizer := llm.AnnualReportSummarizer{
		Client:   client,
		Model:    model,
		CacheDir: cacheDir,
		Read:     newDesktopAnnualService().ReadDocument,
	}
	result, err := summarizer.Summarize(ctx, doc.URL)
	if err != nil {
		writeSummaryError(w, r, ctx, err, "年报管理层讨论摘要", func(err error) (int, string, bool) {
			switch {
			case errors.Is(err, annualreport.ErrSection):
				return http.StatusUnprocessableEntity, err.Error(), true
			case errors.Is(err, cninfo.ErrDocument):
				return http.StatusBadGateway, "年报 PDF 无法读取：可能下载失败、损坏、加密、为扫描件或内嵌字体缺少 Unicode 映射；请查看原文", true
			case errors.Is(err, llm.ErrAnnualReportSummary):
				return http.StatusBadGateway, err.Error(), true
			}
			return 0, "", false
		})
		return
	}
	writeJSON(w, result)
}
