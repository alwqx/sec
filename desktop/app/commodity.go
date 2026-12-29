package app

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/alwqx/sec/commodityservice"
	"github.com/alwqx/sec/provider/sina"
)

// handleCommodities 返回全部大宗商品的最新行情，一次请求新浪。个别品种失败时其余照常返回，failed 说明原因。
func (s *desktopServer) handleCommodities(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	quotes, failed, err := commodityservice.Quotes(ctx, sina.Commodities)
	if err == nil && len(quotes) == 0 {
		err = commodityservice.FailedError(failed)
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "查询大宗商品行情失败", "error", err)
		writeError(w, http.StatusBadGateway, "大宗商品行情获取失败，请稍后重试")
		return
	}
	writeJSON(w, map[string]any{"results": quotes, "failed": failed})
}

// handleCommodityHistory 返回一个品种的日行情，区间参数和贵金属相同。
func (s *desktopServer) handleCommodityHistory(w http.ResponseWriter, r *http.Request) {
	item, err := sina.FindCommodity(r.URL.Query().Get("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	begin, end, _, ok := dailyRange(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	bars, err := commodityservice.History(ctx, item, begin, end)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "查询大宗商品历史行情失败", "id", item.ID, "error", err)
		writeError(w, http.StatusBadGateway, item.Name+"历史行情获取失败，请稍后重试")
		return
	}
	writeJSON(w, map[string]any{"commodity": item, "begin": begin, "end": end, "results": bars})
}
