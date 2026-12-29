package app

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/alwqx/sec/bondservice"
)

// handleBond 返回美债收益率曲线页面数据，查询、校验和曲线整理都在 bondservice.Curve。
func (s *desktopServer) handleBond(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	q := r.URL.Query()
	result, err := bondservice.Curve(ctx, bondservice.CurveQuery{
		Common: bondservice.Common{Refresh: q.Get("refresh") == "true"},
		Begin:  q.Get("begin"),
		End:    q.Get("end"),
	})
	if err != nil {
		if errors.Is(err, bondservice.ErrInvalidQuery) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, bondservice.ErrTimezone) {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, "美债收益率获取失败，请稍后重试")
		return
	}
	writeJSON(w, result)
}
