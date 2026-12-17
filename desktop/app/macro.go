package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/alwqx/sec/macroservice"
)

// handleMacroCatalog 返回宏观菜单：主题分类和各指标的日期格式、可选参数。
func (s *desktopServer) handleMacroCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"categories": macroservice.Categories(), "indicators": macroservice.Indicators()})
}

// handleMacroData 返回与 CLI --standard-json --summary 相同的数据（经 macroservice 取数），所有指标共用同一份统一格式和前值／近期变化摘要。
func (s *desktopServer) handleMacroData(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := macroservice.ExportQuery{Region: q.Get("region"), Command: q.Get("command"), Begin: q.Get("begin"), End: q.Get("end"), Refresh: q.Get("refresh") == "true", Summary: true, Options: map[string]string{}}
	// Export 只使用清单内的选项，其余参数不会传给命令。
	for key := range q {
		query.Options[key] = q.Get(key)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	raw, err := macroservice.Export(ctx, query)
	if err != nil {
		if errors.Is(err, macroservice.ErrInvalidQuery) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// 切换指标会取消上一个请求，这不是错误。
		if r.Context().Err() != nil {
			return
		}
		// 错误信息已说明上游失败等原因，直接展示给用户；参数和覆盖范围错误在上面按 400 返回。
		slog.ErrorContext(ctx, "查询宏观数据失败", "region", query.Region, "command", query.Command, "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	var dataset map[string]json.RawMessage
	if err := json.Unmarshal(raw, &dataset); err != nil {
		slog.ErrorContext(ctx, "解析宏观数据失败", "region", query.Region, "command", query.Command, "error", err)
		writeError(w, http.StatusInternalServerError, "宏观数据格式无效")
		return
	}
	// original 是 provider 原始结果，页面不展示，长区间下体积很大。
	delete(dataset, "original")
	writeJSON(w, dataset)
}

// handleMacroCompare 复用 sec macro compare：中美配对的最新值、近期变化、口径说明和后端计算的中美差值。
// 逐个指标查询，耗时较长；单个指标失败只体现在对应序列的 error 里。
func (s *desktopServer) handleMacroCompare(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	items, err := macroservice.Compare(ctx, q.Get("pair"), q.Get("refresh") == "true")
	if err != nil {
		if errors.Is(err, macroservice.ErrInvalidQuery) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "查询中美宏观对照失败", "pair", q.Get("pair"), "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"items": items})
}

// handleMacroCrossAsset 复用 sec macro cross-asset：宏观按公布时点对齐到锚资产交易日，资产按各自市场观测时刻取当时已知的最新值。
// asset、macro 可重复；参数错误返回 400，上游失败返回 502。
func (s *desktopServer) handleMacroCrossAsset(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	result, err := macroservice.CrossAsset(ctx, macroservice.CrossAssetQuery{Assets: q["asset"], Macros: q["macro"], Begin: q.Get("begin"), End: q.Get("end"), Refresh: q.Get("refresh") == "true"})
	if err != nil {
		if errors.Is(err, macroservice.ErrInvalidQuery) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "跨资产对齐失败", "asset", q["asset"], "macro", q["macro"], "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, result)
}
