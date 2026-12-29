// Package commodityservice 是大宗商品行情的服务层：按品种代码查找品种、查询最新行情，
// 以及按日期区间查询日行情（全部历史在进程内缓存 10 分钟）。
//
// CLI（cmd/commodity）和 Desktop/`sec web`（desktop/app）共用这里的函数；cobra 和 HTTP handler
// 只负责解析参数和渲染。
package commodityservice

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/provider/sina"
)

// Items 返回要查询的品种：inst 为空时是全部品种（副本，调用方可以修改），否则按代码查找（不区分大小写），找不到时返回 provider 的错误。
func Items(inst string) ([]sina.Commodity, error) {
	if inst == "" {
		return slices.Clone(sina.Commodities), nil
	}
	item, err := sina.FindCommodity(inst)
	if err != nil {
		return nil, err
	}
	return []sina.Commodity{item}, nil
}

// queryCommodities 和 queryHistoryAll 是取数函数，测试时替换。
var (
	queryCommodities = sina.QueryCommodities
	queryHistoryAll  = sina.QueryCommodityHistoryAll
)

// Quotes 一次请求查询 items 的最新行情，按传入顺序返回；failed 说明个别没有行情的品种，其余照常返回。
// 全部品种都没有行情时返回错误「查询失败：<原因>」。
func Quotes(ctx context.Context, items []sina.Commodity) ([]*sina.CommodityQuote, []string, error) {
	quotes, failed, err := queryCommodities(ctx, items)
	if err != nil {
		return nil, nil, err
	}
	if len(quotes) == 0 && len(failed) > 0 {
		return nil, failed, FailedError(failed)
	}
	return quotes, failed, nil
}

// FailedError 是品种没有行情时的错误文案。
func FailedError(failed []string) error {
	return fmt.Errorf("查询失败：%s", strings.Join(failed, "；"))
}

// historyCacheTTL 是全部日行情的进程内缓存时间。WTI 从 1996 年起有上万条，
// Desktop 切换品种和区间时不用重新下载。
const historyCacheTTL = 10 * time.Minute

type historyEntry struct {
	at   time.Time
	bars []sina.CommodityBar
}

var historyCache = struct {
	sync.Mutex
	entries map[string]historyEntry
}{entries: map[string]historyEntry{}}

// ResetCache 清空进程内缓存，供调用方的测试隔离使用。
func ResetCache() {
	historyCache.Lock()
	historyCache.entries = map[string]historyEntry{}
	historyCache.Unlock()
}

// historyAll 返回一个品种的全部日行情（日期升序），10 分钟内复用进程内缓存。
func historyAll(ctx context.Context, item sina.Commodity) ([]sina.CommodityBar, error) {
	historyCache.Lock()
	entry, ok := historyCache.entries[item.ID]
	historyCache.Unlock()
	if ok && time.Since(entry.at) < historyCacheTTL {
		return entry.bars, nil
	}
	bars, err := queryHistoryAll(ctx, item)
	if err != nil {
		return nil, err
	}
	historyCache.Lock()
	historyCache.entries[item.ID] = historyEntry{time.Now(), bars}
	historyCache.Unlock()
	return bars, nil
}

// History 返回一个品种在 start 到 end（YYYY-MM-DD，含两端）之间的日行情。
func History(ctx context.Context, item sina.Commodity, start, end string) ([]sina.CommodityBar, error) {
	all, err := historyAll(ctx, item)
	if err != nil {
		return nil, err
	}
	return sina.FilterCommodityBars(all, start, end), nil
}
