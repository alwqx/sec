package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/valuation"
)

func parseValuationParams(r *http.Request) (valuation.DCFParams, error) {
	params := valuation.DefaultDCFParams()
	// 增长率留空时自动取值，0 表示零增长。
	if text := strings.TrimSpace(r.URL.Query().Get("growth")); text != "" {
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return params, fmt.Errorf("增长率须为数字")
		}
		params.Growth = &value
	}
	for _, item := range []struct {
		name, label string
		target      *float64
	}{{"terminal", "永续增长率", &params.TerminalGrowth}, {"wacc", "折现率", &params.WACC}, {"margin", "安全边际", &params.MarginOfSafety}} {
		text := strings.TrimSpace(r.URL.Query().Get(item.name))
		if text == "" {
			continue
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return params, fmt.Errorf("%s须为数字", item.label)
		}
		*item.target = value
		if item.name == "terminal" {
			params.TerminalGrowthExplicit = true
		}
	}
	// base 是现金基数口径，wacc_source=treasury 时按 10 年期国债收益率折现；留空时用默认值。
	if text := strings.TrimSpace(r.URL.Query().Get("base")); text != "" {
		params.Base = text
		params.BaseExplicit = true
	}
	if text := strings.TrimSpace(r.URL.Query().Get("wacc_source")); text != "" {
		params.WACCMode = text
	}
	return params, params.Validate()
}

// handleValuation 返回完整估值；只有 DCF 参数变化时也重新查询上游，保证数据和日期一致。
func (s *desktopServer) handleValuation(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("code"))
	upper := strings.ToUpper(raw)
	us := usTicker.MatchString(raw)
	hk := hkCode.MatchString(upper)
	if !us && !hk && companyCode(w, r) == "" {
		return
	}
	params, err := parseValuationParams(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if result := s.queryValuation(w, r, upper, params); result != nil {
		writeJSON(w, result)
	}
}

// queryValuation 为估值页面和 AI 解读查询同一套数据，失败时写入 HTTP 错误。
func (s *desktopServer) queryValuation(w http.ResponseWriter, r *http.Request, code string, params valuation.DCFParams) *valuation.Result {
	result, err := s.fetchValuation(r.Context(), code, params)
	if err != nil {
		if r.Context().Err() != nil {
			return nil
		}
		status, message := valuationFailure(err)
		slog.ErrorContext(r.Context(), "查询估值失败", "code", code, "error", err)
		writeError(w, status, message)
		return nil
	}
	return result
}

type valuationConfigError struct{ error }

func valuationFailure(err error) (int, string) {
	var configErr valuationConfigError
	switch {
	case errors.As(err, &configErr):
		return http.StatusInternalServerError, "读取 SEC 联系邮箱失败，请在设置中检查"
	case errors.Is(err, valuation.ErrNoData):
		return http.StatusNotFound, err.Error()
	case errors.Is(err, valuation.ErrForeign):
		return http.StatusUnprocessableEntity, err.Error()
	default:
		return http.StatusBadGateway, "估值数据获取失败，请稍后重试"
	}
}

// fetchValuation 不写 HTTP 响应，JSON 和已开始的 SSE 共用同一套取数与超时。
func (s *desktopServer) fetchValuation(ctx context.Context, code string, params valuation.DCFParams) (*valuation.Result, error) {
	us := usTicker.MatchString(code)
	hk := hkCode.MatchString(code)
	// 美股和港股要拉取多年日线、财报与汇率/公告，比 A 股慢。
	timeout := 20 * time.Second
	if us || hk {
		timeout = 40 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var result *valuation.Result
	var err error
	switch {
	case us:
		var client *edgar.Client
		if client, err = s.edgarClient(ctx); err != nil {
			return nil, valuationConfigError{err}
		}
		result, err = valuation.AnalyzeUS(ctx, client, code, params, usFactsCache.Loader(client))
	case hk:
		result, err = valuation.AnalyzeHK(ctx, code, params)
	default:
		result, err = valuation.Analyze(ctx, code, params)
	}
	return result, err
}
