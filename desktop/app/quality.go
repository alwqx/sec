package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/alwqx/sec/cmd/industry"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/quality"
)

// analyzeQuality 与 loadQualityPeers 计算质量面板和同行业分位，测试时替换。
var (
	analyzeQuality   = quality.Analyze
	loadQualityPeers = quality.LoadPeers
)

// handleQuality 返回质量面板（quality.Result）。只接受沪深北 A 股和美股代码；港股、外国公司返回 422，没有年报 404。
func (s *desktopServer) handleQuality(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("code"))
	code := strings.ToUpper(raw)
	us := usTicker.MatchString(raw)
	if !us && !aShareCode.MatchString(code) {
		writeError(w, http.StatusBadRequest, "质量面板暂只支持沪深北 A 股（带交易所的六位代码）和美股（如 $AAPL）")
		return
	}
	date, err := industry.ParseDate(r.URL.Query().Get("date"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	peersParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("peers")))
	withPeers := peersParam != "false" && peersParam != "0"

	// 同行分位首次冷缓存时需要拉取同行业公司年报指标（美股还要受 SEC 10 次/秒限流下载 XBRL）。
	timeout := 45 * time.Second
	if us {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	var (
		configErr    error
		cachedClient *edgar.Client
	)
	usClient := func(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
		if cachedClient == nil {
			client, err := s.edgarClient(ctx)
			if err != nil {
				configErr = err
				return nil, nil, err
			}
			cachedClient = client
		}
		return cachedClient, usFactsCache.Loader(cachedClient), nil
	}
	result, err := analyzeQuality(ctx, code, usClient)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(r.Context(), "查询质量面板失败", "code", code, "error", err)
		switch {
		case configErr != nil:
			writeError(w, http.StatusInternalServerError, "读取 SEC 联系邮箱失败，请在设置中检查")
		case errors.Is(err, quality.ErrNoData):
			writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, quality.ErrUnsupported):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeError(w, http.StatusBadGateway, "质量数据获取失败，请稍后重试")
		}
		return
	}
	if withPeers {
		loadQualityPeers(ctx, result, quality.PeerOptions{Date: date, US: usClient})
	}
	writeJSON(w, result)
}
