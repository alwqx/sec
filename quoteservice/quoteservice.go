// Package quoteservice 是实时行情查询的服务层：按证券取新浪行情并回填代码、把行情和证券一一对应、
// 计算行情快照的价格与涨跌，以及按新浪 key 数分批查询大量代码。
//
// CLI（cmd/quote）、AI/MCP 工具（aitool 的 get_quote）和 Desktop/`sec web`（desktop/app）共用这里的函数；
// 关键字搜索与合并说明在 provider/sina（ResolveAll、MergeNote），cobra、MCP 和 HTTP handler 只负责解析参数和渲染。
package quoteservice

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
)

// queryQuoteList 是取行情的函数，测试时替换。
var queryQuoteList = sina.QueryQuoteList

// Fetch 查询 secs 的行情，并用证券的代码回填行情的 ExCode、Code。A 股和 H 股可能同名，只能按交易所代码（不区分大小写）匹配。
// 停牌、退市等没有行情的证券不在结果里，用 Match 找出。secs 为空时不发请求，返回空列表。
func Fetch(ctx context.Context, secs []*sina.BasicSecurity) ([]*sina.SecurityQuote, error) {
	if len(secs) == 0 {
		return []*sina.SecurityQuote{}, nil
	}
	codes := make([]string, 0, len(secs))
	secMap := make(map[string]*sina.BasicSecurity, len(secs))
	for _, sec := range secs {
		codes = append(codes, sec.ExCode)
		secMap[strings.ToUpper(sec.ExCode)] = sec
	}
	quotes, err := queryQuoteList(ctx, codes)
	if err != nil {
		return nil, err
	}
	for _, quote := range quotes {
		if sec, ok := secMap[strings.ToUpper(quote.ExCode)]; ok {
			quote.ExCode, quote.Code = sec.ExCode, sec.Code
		}
	}
	return quotes, nil
}

// Match 按 secs 的顺序返回每只证券的行情（没有行情时为 nil），以及没有行情的证券。代码不区分大小写。
func Match(secs []*sina.BasicSecurity, quotes []*sina.SecurityQuote) ([]*sina.SecurityQuote, []*sina.BasicSecurity) {
	byCode := make(map[string]*sina.SecurityQuote, len(quotes))
	for _, quote := range quotes {
		byCode[strings.ToUpper(quote.ExCode)] = quote
	}
	matched := make([]*sina.SecurityQuote, len(secs))
	missing := []*sina.BasicSecurity{}
	for i, sec := range secs {
		if quote, ok := byCode[strings.ToUpper(sec.ExCode)]; ok {
			matched[i] = quote
			continue
		}
		missing = append(missing, sec)
	}
	return matched, missing
}

// Snapshot 是一只证券的行情快照，也是 sec quote --json 的一行。不可用的值是 null，不用 0 表示。
type Snapshot struct {
	ExCode        string   `json:"ex_code"`
	Code          string   `json:"code"`
	Name          string   `json:"name"`
	TradeDate     string   `json:"trade_date"`
	Time          string   `json:"time"`
	Timezone      string   `json:"timezone"` // trade_date 和 time 所在的交易所时区
	Price         *float64 `json:"price"`
	PriceIsYClose bool     `json:"price_is_yclose"` // 当前没有成交价（如开盘前），Price 是昨收
	YClose        *float64 `json:"yclose"`
	Open          *float64 `json:"open"`
	High          *float64 `json:"high"`
	Low           *float64 `json:"low"`
	Change        *float64 `json:"change"`     // 价格 - 昨收；没有成交价时为 null
	ChangePct     *float64 `json:"change_pct"` // 涨跌幅，单位 %
	Volume        *int64   `json:"volume"`     // 成交量，单位：股或份；基金净值没有成交，为 null
	Amount        *float64 `json:"amount"`     // 成交额；基金净值没有成交，为 null
	NAV           bool     `json:"nav"`        // 价格是基金单位净值，trade_date 是净值日期，没有时间、开高低和成交
}

// NewSnapshot 计算行情快照：没有成交价时价格取昨收且不计算涨跌，非正的价格为 null。
func NewSnapshot(quote *sina.SecurityQuote) Snapshot {
	price, isYClose := quote.EffectivePrice()
	snapshot := Snapshot{
		ExCode: quote.ExCode, Code: quote.Code, Name: quote.Name, TradeDate: quote.TradeDate, Time: quote.Time, Timezone: quote.Timezone,
		Price: utils.PositiveOrNil(price), PriceIsYClose: isYClose, YClose: utils.PositiveOrNil(quote.YClose), Open: utils.PositiveOrNil(quote.Open),
		High: utils.PositiveOrNil(quote.High), Low: utils.PositiveOrNil(quote.Low), NAV: quote.NAV,
	}
	snapshot.Volume, snapshot.Amount = quote.Trade()
	if change, pct, ok := quote.Change(); ok {
		snapshot.Change, snapshot.ChangePct = &change, &pct
	}
	return snapshot
}

const (
	// BatchKeys 是每批请求新浪的 key 数。可能上市的基金占两个 key（交易所行情和净值）。
	BatchKeys = 100
	// batchConcurrency 是同时请求的批次数。
	batchConcurrency = 4
)

// Batches 按新浪 key 数分批，每批不超过 BatchKeys 个 key，保持代码顺序。
func Batches(codes []string) [][]string {
	var (
		batches [][]string
		batch   []string
		keys    int
	)
	for _, code := range codes {
		n := sina.QuoteKeyCount(code)
		if len(batch) > 0 && keys+n > BatchKeys {
			batches = append(batches, batch)
			batch, keys = nil, 0
		}
		batch = append(batch, code)
		keys += n
	}
	if len(batch) > 0 {
		batches = append(batches, batch)
	}
	return batches
}

// Batch 分批并发查询交易所代码的行情，结果以大写代码为键；failed 表示有批次请求失败，其他批次的结果照常返回。
// ctx 取消或超时后，还没发出的批次不再请求，记为失败。
func Batch(ctx context.Context, codes []string) (map[string]*sina.SecurityQuote, bool) {
	found := map[string]*sina.SecurityQuote{}
	failed := false
	var (
		mu    sync.Mutex
		group sync.WaitGroup
	)
	limit := make(chan struct{}, batchConcurrency)
	for _, batch := range Batches(codes) {
		group.Add(1)
		go func() {
			defer group.Done()
			// 排队等待时 ctx 已取消的批次不再请求，记为失败但不逐批告警。
			select {
			case limit <- struct{}{}:
			case <-ctx.Done():
				mu.Lock()
				failed = true
				mu.Unlock()
				return
			}
			defer func() { <-limit }()
			if ctx.Err() != nil {
				mu.Lock()
				failed = true
				mu.Unlock()
				return
			}
			items, err := queryQuoteList(ctx, batch)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				// 取消或超时引起的失败不告警，调用方按 ctx 处理。
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "批量查询行情失败", "error", err)
				}
				failed = true
				return
			}
			for _, item := range items {
				found[strings.ToUpper(item.ExCode)] = item
			}
		}()
	}
	group.Wait()
	return found, failed
}
