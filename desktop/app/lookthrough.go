package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alwqx/sec/lookthrough"
)

// loadLookThrough 计算看透盈余，测试时替换。
var loadLookThrough = lookthrough.Load

// 一次看透盈余的时限：港股仍走完整估值取数，5 只持仓冷缓存约 12 秒。每只持仓取数不超过 lookThroughFetchTimeout，
// 并给汇总和行情兜底留出 lookThroughFetchReserve：慢的持仓只在该行写原因，不会让整个摘要超时。测试时调小。
var (
	lookThroughTimeout      = 60 * time.Second
	lookThroughFetchTimeout = 45 * time.Second
	lookThroughFetchReserve = 8 * time.Second
)

// maxLookThroughTag 是 tag 参数的长度上限（字符数），防止异常输入。
const maxLookThroughTag = 64

// handleWatchlistLookThrough 返回共享自选中已填持仓股数证券的看透盈余（lookthrough.Report），与 sec watch earnings --json 相同。
// 参数：period=annual|ttm（默认 annual）、currency=CNY|USD|HKD（可选，同源汇率折算总计）、tag（可选，只算带该标签的持仓）。
// 没有持仓时返回空报告（rows 为空数组），不访问上游。
func (s *desktopServer) handleWatchlistLookThrough(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	period := strings.ToLower(strings.TrimSpace(query.Get("period")))
	if period == "" {
		period = lookthrough.PeriodAnnual
	}
	if period != lookthrough.PeriodAnnual && period != lookthrough.PeriodTTM {
		writeError(w, http.StatusBadRequest, "period 须为 annual 或 ttm")
		return
	}
	currency := strings.TrimSpace(query.Get("currency"))
	if currency != "" {
		var err error
		if currency, err = lookthrough.ValidCurrency(currency); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	tag := strings.TrimSpace(query.Get("tag"))
	if utf8.RuneCountInString(tag) > maxLookThroughTag {
		writeError(w, http.StatusBadRequest, "标签过长")
		return
	}

	store, err := s.sharedWatchlist()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取共享自选失败")
		return
	}
	items, err := store.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取共享自选失败："+err.Error())
		return
	}
	positions := lookthrough.Positions(items, tag)
	if len(positions) == 0 {
		report := lookthrough.Compute(nil, period)
		report.Tag = tag
		writeJSON(w, report)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), lookThroughTimeout)
	defer cancel()
	opts := lookthrough.Options{Period: period, Currency: currency, Tag: tag}
	if lookthrough.HasUS(positions) {
		client, err := s.edgarClient(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "读取配置失败："+err.Error())
			return
		}
		opts.Client = client
	}
	opts.Fetch = lookthrough.BoundedFetch(lookthrough.NewFetcher(opts.Client, usFactsCache), lookThroughFetchTimeout, lookThroughFetchReserve)
	report, err := loadLookThrough(ctx, positions, opts)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "计算看透盈余超时，请稍后重试")
			return
		}
		writeError(w, http.StatusBadGateway, "计算看透盈余失败："+err.Error())
		return
	}
	writeJSON(w, report)
}
