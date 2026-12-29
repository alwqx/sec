package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/alwqx/sec/metalservice"
	"github.com/alwqx/sec/provider/metal"
	"github.com/alwqx/sec/utils"
)

// dailyRange 读取 begin、end（YYYY-MM-DD），默认结束于今天（上海时区）、往前 30 天。
func dailyRange(w http.ResponseWriter, r *http.Request) (begin, end, today string, ok bool) {
	const layout = utils.LayoutYYMMDD
	today = time.Now().In(time.FixedZone("CST", 8*3600)).Format(layout)
	end = strings.TrimSpace(r.URL.Query().Get("end"))
	if end == "" {
		end = today
	}
	endTime, err := time.Parse(layout, end)
	if err != nil {
		writeError(w, http.StatusBadRequest, "结束日期格式无效，请使用 YYYY-MM-DD")
		return
	}
	begin = strings.TrimSpace(r.URL.Query().Get("begin"))
	if begin == "" {
		begin = endTime.AddDate(0, 0, -30).Format(layout)
	}
	beginTime, err := time.Parse(layout, begin)
	if err != nil {
		writeError(w, http.StatusBadRequest, "开始日期格式无效，请使用 YYYY-MM-DD")
		return
	}
	if beginTime.After(endTime) {
		writeError(w, http.StatusBadRequest, "开始日期不能晚于结束日期")
		return
	}
	return begin, end, today, true
}

// handleMetal 一次获取数据，同时返回最新日行情与指定区间历史，避免重复抓取同一上游全量接口。inst 为空时查询 Au99.99。
func (s *desktopServer) handleMetal(w http.ResponseWriter, r *http.Request) {
	inst, err := metal.FindInstrument(r.URL.Query().Get("inst"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	begin, end, today, ok := dailyRange(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	result, err := metalservice.GetOverview(ctx, metalservice.OverviewQuery{Inst: inst.ID, Begin: begin, End: end, Today: today, Fresh: r.URL.Query().Get("refresh") == "1"})
	if err != nil {
		slog.ErrorContext(ctx, "查询贵金属日行情失败", "inst", inst.ID, "error", err)
		writeError(w, http.StatusBadGateway, metalErrorMessage(err, inst.ID+" "+inst.Name+"行情获取失败，请稍后重试"))
		return
	}
	writeJSON(w, result)
}

// metalErrorMessage 被上海黄金交易所拦截时说明原因，其他错误用 fallback。
func metalErrorMessage(err error, fallback string) string {
	if errors.Is(err, metal.ErrBlocked) {
		return err.Error()
	}
	return fallback
}
