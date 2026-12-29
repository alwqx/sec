// Package klineservice 是计算技术指标时取 K 线的服务层：从预热起点取数、去掉空记录，
// 并找出结果区间第一根 K 线的位置。预热数据只用于计算指标，不进入结果。
//
// CLI（cmd/strategy）和 Desktop/`sec web`（desktop/app 的技术分析与历史行情接口）共用这里的函数；
// 预热长度、复权方式和区间由调用方决定，cobra 和 HTTP handler 只负责解析参数和渲染。
package klineservice

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
)

// getFrom 和 getPreferRatio 是取数函数，测试时替换。
var (
	getFrom        = history.GetFrom
	getPreferRatio = history.GetPreferRatio
)

// Query 是一次带预热的 K 线查询。
type Query struct {
	// Req 的 Begin 是预热起点（YYYYMMDD），End、代码、市场、周期和复权方式按调用方的需要填写。
	Req *eastmoney.GetQuoteHistoryReq
	// Begin 是结果区间的第一天，只看它所在时区的日期，备用数据必须覆盖到这一天。
	Begin time.Time
	// PreferRatio 为 true 时优先等比前复权，新浪复权因子不可用时改用前复权，并在 Fallback 里说明。
	PreferRatio bool
}

// Series 是取到的 K 线：Quotes 含预热数据且没有空记录，Quotes[First:] 是结果区间。
type Series struct {
	Result *history.Result
	Quotes []*eastmoney.Quote
	// First 是第一根不早于 Begin 的 K 线下标，没有这样的 K 线时等于 len(Quotes)。
	First int
	// Fallback 是 PreferRatio 改用前复权时的说明，没有改用时为空。
	Fallback string
}

// InRange 返回结果区间内的 K 线。
func (s *Series) InRange() []*eastmoney.Quote { return s.Quotes[s.First:] }

// Fetch 从 Req.Begin 取到 Req.End，去掉空记录，并定位 Begin 在结果中的下标。
func Fetch(ctx context.Context, query Query) (*Series, error) {
	if query.Req == nil {
		return nil, errors.New("K 线请求为空")
	}
	// K 线日期是 UTC 零点，按 Begin 的日期归一化，请求的日期和区间定位用同一口径。
	begin := time.Date(query.Begin.Year(), query.Begin.Month(), query.Begin.Day(), 0, 0, 0, 0, time.UTC)
	required := begin.Format("20060102")
	var (
		result   *history.Result
		fallback string
		err      error
	)
	if query.PreferRatio {
		result, fallback, err = getPreferRatio(ctx, query.Req, required)
	} else {
		result, err = getFrom(ctx, query.Req, required)
	}
	if err != nil {
		return nil, err
	}
	quotes := make([]*eastmoney.Quote, 0, len(result.Quotes))
	for _, quote := range result.Quotes {
		if quote != nil {
			quotes = append(quotes, quote)
		}
	}
	first := sort.Search(len(quotes), func(i int) bool { return !quotes[i].Date.Before(begin) })
	return &Series{Result: result, Quotes: quotes, First: first, Fallback: fallback}, nil
}
