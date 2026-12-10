package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/quality"
)

// analyzeQuality 计算质量面板，测试时替换。
var analyzeQuality = quality.Analyze

// handleQuality 返回质量面板（quality.Result）。只接受沪深北 A 股和美股代码；港股、外国公司返回 422，没有年报 404。
func (s *desktopServer) handleQuality(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("code"))
	code := strings.ToUpper(raw)
	us := usTicker.MatchString(raw)
	if !us && !aShareCode.MatchString(code) {
		writeError(w, http.StatusBadRequest, "质量面板暂只支持沪深北 A 股（带交易所的六位代码）和美股（如 $AAPL）")
		return
	}
	// 美股要下载 XBRL 和全部日线，比 A 股慢。
	timeout := 30 * time.Second
	if us {
		timeout = 40 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	var configErr error
	result, err := analyzeQuality(ctx, code, func(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
		client, err := s.edgarClient(ctx)
		if err != nil {
			configErr = err
			return nil, nil, err
		}
		return client, usFactsCache.Loader(client), nil
	})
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
	writeJSON(w, result)
}
