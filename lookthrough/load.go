package lookthrough

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
	"github.com/alwqx/sec/watchlist"
)

// DefaultConcurrency 是同时取数的持仓数，避免触发上游限流。
const DefaultConcurrency = 4

// Fetcher 读取一只股票的公司层面数据。
type Fetcher func(ctx context.Context, item watchlist.Item) (*valuation.Basics, error)

// Options 是 Load 的参数。Fetch、Quotes、FX 为 nil 时用默认实现（Fetch 的默认实现需要 Client）。
type Options struct {
	Period      string
	Currency    string // 为空时只按原币小计
	Tag         string
	Concurrency int
	Client      *edgar.Client // 美股 SEC 请求用，需要联系邮箱
	Fetch       Fetcher
	Quotes      func(ctx context.Context, exCodes []string) ([]*sina.SecurityQuote, error)
	FX          func(ctx context.Context) (*forex.Result, error)
}

// Positions 返回已填持仓股数的自选证券，tag 非空时只保留带该标签的。
func Positions(items []watchlist.Item, tag string) []watchlist.Item {
	tag = strings.TrimSpace(tag)
	out := []watchlist.Item{}
	for _, item := range items {
		if item.Shares == nil || (tag != "" && !item.HasTag(tag)) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// Load 并发读取各持仓的数据并计算看透盈余。positions 应来自 Positions。单只证券取数失败只写入该行的原因，不影响其他持仓。
func Load(ctx context.Context, positions []watchlist.Item, opts Options) (*Report, error) {
	period := opts.Period
	if period == "" {
		period = PeriodAnnual
	}
	if period != PeriodAnnual && period != PeriodTTM {
		return nil, fmt.Errorf("盈余口径须为 %s 或 %s", PeriodAnnual, PeriodTTM)
	}
	target := ""
	if opts.Currency != "" {
		var err error
		if target, err = ValidCurrency(opts.Currency); err != nil {
			return nil, err
		}
	}
	fetch := opts.Fetch
	if fetch == nil {
		fetch = DefaultFetcher(opts.Client)
	}
	limit := opts.Concurrency
	if limit <= 0 {
		limit = DefaultConcurrency
	}

	inputs := make([]Input, len(positions))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, item := range positions {
		inputs[i] = Input{Item: item}
		if reason := unsupported(item); reason != "" {
			inputs[i].Reason = reason
			continue
		}
		wg.Add(1)
		go func(i int, item watchlist.Item) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				inputs[i].Reason = "已取消：" + ctx.Err().Error()
				return
			}
			defer func() { <-sem }()
			var basics *valuation.Basics
			err := utils.Recover(ctx, "lookthrough.fetch", func() error {
				var err error
				basics, err = fetch(ctx, item)
				return err
			})
			if err != nil {
				slog.WarnContext(ctx, "看透盈余取数失败", "code", item.ExCode, "error", err)
				inputs[i].Reason = failureReason(err)
				return
			}
			inputs[i].Basics = basics
		}(i, item)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// 没有财报数据的持仓（基金、取数失败）用新浪行情计算市值，计入持仓总市值，不计入覆盖市值。
	fillQuotes(ctx, inputs, opts.Quotes)

	report := Compute(inputs, period)
	report.Tag = strings.TrimSpace(opts.Tag)
	if target == "" || len(report.Buckets) == 0 {
		return report, nil
	}
	currencies := make([]string, 0, len(report.Buckets))
	for _, b := range report.Buckets {
		currencies = append(currencies, b.Currency)
	}
	pairs := neededPairs(currencies, target)
	var table *RateTable
	if len(pairs) > 0 {
		load := opts.FX
		if load == nil {
			load = DefaultFX
		}
		res, err := load(ctx)
		if err != nil {
			return nil, fmt.Errorf("获取汇率失败: %w", err)
		}
		if table, err = RatesFromResult(res, pairs); err != nil {
			return nil, fmt.Errorf("获取汇率失败: %w", err)
		}
	}
	total, err := Convert(report, target, table)
	if err != nil {
		return nil, err
	}
	report.Total = total
	notes := report.Notes[:0]
	for _, note := range report.Notes {
		if note != multiCurrencyNote {
			notes = append(notes, note)
		}
	}
	report.Notes = append(notes, total.Note)
	return report, nil
}

// BoundedFetch 给每只持仓的取数加上时限：不超过 timeout，父 ctx 有截止时间时还要给汇总、行情兜底和编码留出 reserve。
// 超时的持仓只在该行写原因，其余持仓照常汇总，不会因为一只慢的持仓让整次计算超时。
func BoundedFetch(fetch Fetcher, timeout, reserve time.Duration) Fetcher {
	return func(ctx context.Context, item watchlist.Item) (*valuation.Basics, error) {
		budget := timeout
		if deadline, ok := ctx.Deadline(); ok {
			budget = min(budget, time.Until(deadline)-reserve)
		}
		if budget <= 0 {
			return nil, errors.New("剩余时间不够，未取数")
		}
		fctx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		b, err := fetch(fctx, item)
		if err != nil && fctx.Err() != nil && ctx.Err() == nil {
			return nil, fmt.Errorf("取数超过 %d 秒，未计算", int(budget.Round(time.Second).Seconds()))
		}
		return b, err
	}
}

// HasUS 判断持仓中是否有美股：美股数据来自 SEC，需要联系邮箱，只在有美股持仓时读取配置。
func HasUS(positions []watchlist.Item) bool {
	for _, item := range positions {
		if item.Exchange == types.ExChangeNyse || item.Exchange == types.ExChangeNasdaq {
			return true
		}
	}
	return false
}

// unsupported 返回不取数的原因：基金没有企业利润表。
func unsupported(item watchlist.Item) string {
	switch item.SecurityType {
	case types.SecurityTypeFund:
		return "基金没有企业利润表，不计算看透盈余（不穿透成分股）"
	case types.SecurityTypeIndex:
		return "指数不能持有"
	}
	if item.Exchange == "of" {
		return "场外基金没有企业利润表，不计算看透盈余"
	}
	if IsBShare(item.ExCode) {
		return "B 股暂不计算：股价是美元或港元、利润是人民币，总股本还包含 A 股"
	}
	if IsHKRMBCounter(item.ExCode) {
		return "港股人民币柜台暂不计算，请改用港币柜台代码（如 HK00700）"
	}
	return ""
}

func failureReason(err error) string {
	switch {
	case errors.Is(err, valuation.ErrForeign):
		return "外国公司或 ADS 暂不计算（ADS 与普通股比例、外币列报暂未处理）"
	case errors.Is(err, valuation.ErrNoData):
		return "没有估值或财报数据（可能是 ETF、新股或已退市）"
	}
	return "获取数据失败：" + err.Error()
}

func fillQuotes(ctx context.Context, inputs []Input, query func(context.Context, []string) ([]*sina.SecurityQuote, error)) {
	codes := []string{}
	for _, in := range inputs {
		if in.Basics == nil || in.Basics.Price <= 0 {
			codes = append(codes, in.Item.ExCode)
		}
	}
	if len(codes) == 0 {
		return
	}
	if query == nil {
		query = sina.QueryQuoteList
	}
	quotes, err := query(ctx, codes)
	if err != nil {
		slog.WarnContext(ctx, "获取行情失败，未覆盖持仓不计入市值", "error", err)
		return
	}
	byCode := map[string]*sina.SecurityQuote{}
	for _, q := range quotes {
		if q != nil {
			byCode[strings.ToUpper(q.ExCode)] = q
		}
	}
	for i := range inputs {
		q := byCode[inputs[i].Item.ExCode]
		if q == nil {
			continue
		}
		if price, _ := q.EffectivePrice(); price > 0 {
			inputs[i].Price, inputs[i].PriceDate = ptr(price), q.TradeDate
		}
	}
}

// DefaultFetcher 按市场读取：A 股走轻量取数，美股和港股复用估值（都不请求同行业估值）。
func DefaultFetcher(client *edgar.Client) Fetcher {
	return NewFetcher(client, &edgar.FactsCache{})
}

// NewFetcher 和 DefaultFetcher 相同，但美股复用调用方的 XBRL 缓存（Desktop、sec mcp 是长期运行的进程）。
func NewFetcher(client *edgar.Client, facts *edgar.FactsCache) Fetcher {
	if facts == nil {
		facts = &edgar.FactsCache{}
	}
	return func(ctx context.Context, item watchlist.Item) (*valuation.Basics, error) {
		switch item.Exchange {
		case types.ExChangeSse, types.ExChangeSzse, types.ExChangeBse:
			return valuation.AnalyzeBasics(ctx, item.ExCode)
		case types.ExChangeHKex:
			return valuation.AnalyzeBasicsHK(ctx, item.ExCode)
		case types.ExChangeNyse, types.ExChangeNasdaq:
			if client == nil {
				return nil, errors.New("缺少 SEC 客户端")
			}
			return valuation.AnalyzeBasicsUS(ctx, client, item.ExCode, facts.Loader(client))
		}
		return nil, valuation.ErrNoData
	}
}

// fxLookbackDays 是读取汇率的回看天数：FRED H.10 按周发布，覆盖长假。
const fxLookbackDays = 30

// DefaultFX 读取 FRED 转载的美联储 H.10 纽约中午买入汇率（USD/CNY、USD/HKD），两者同源同时点。
func DefaultFX(ctx context.Context) (*forex.Result, error) {
	dir, err := utils.SecDir("cache", "fx", "fred")
	if err != nil {
		dir = ""
	}
	now := time.Now().In(forex.Beijing)
	req := &forex.Request{Pairs: forex.FREDPairs, Begin: now.AddDate(0, 0, -fxLookbackDays).Format("20060102"), End: now.Format("20060102")}
	return fred.NewClient(dir).ForexHistory(ctx, req)
}
