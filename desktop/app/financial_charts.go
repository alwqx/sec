package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/internal/memcache"
)

// 报表一季度才更新一次，上游又限流，短时间内切换年度和单季不必重新请求。
const (
	financialChartsTTL        = 10 * time.Minute
	financialChartsMaxEntries = 64
)

// financialChartsCache 按代码和频率缓存图表数据，最多 financialChartsMaxEntries 份；同一只股票同时只请求一次上游。
var financialChartsCache = memcache.New[string, *financials.Analysis](memcache.Options{TTL: financialChartsTTL, MaxEntries: financialChartsMaxEntries})

// handleFinancialCharts 返回多期报表整理出的图表数据。freq 为 quarter 时是最近 12 个单季，否则是最近 10 个年度。
func (s *desktopServer) handleFinancialCharts(w http.ResponseWriter, r *http.Request) {
	code := companyExCode(w, r)
	if code == "" {
		return
	}
	freq := r.URL.Query().Get("freq")
	if freq != "" && freq != "annual" && freq != "quarter" {
		writeError(w, http.StatusBadRequest, "freq 只能是 annual 或 quarter")
		return
	}
	quarterly := freq == "quarter"
	key := code + "|" + freq
	// 一次要请求十几次上游，接口限流时还会重试。
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	result, err := financialChartsCache.Do(ctx, key, func(ctx context.Context) (*financials.Analysis, error) {
		return financials.Analyze(ctx, code, quarterly)
	})
	if errors.Is(err, financials.ErrNoData) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "查询财报图表数据失败", "code", code, "error", err)
		writeError(w, http.StatusBadGateway, "财报数据获取失败，请稍后重试")
		return
	}
	writeJSON(w, result)
}
