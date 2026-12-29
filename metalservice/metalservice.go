// Package metalservice 是上海黄金交易所贵金属日行情的服务层：查询品种日行情、取最新交易日，
// 把日行情整理成统一的输出行，以及组装最新行情加历史区间的概览。
//
// CLI（cmd/metal）和 Desktop/`sec web`（desktop/app）共用这里的函数；cobra 和 HTTP handler
// 只负责解析参数和渲染。
package metalservice

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/alwqx/sec/provider/metal"
)

// Day 是一天的行情，也是 sec metal --json 和 Desktop 贵金属接口的一行。
// 没有前一日收盘价（或昨收不是正数）时昨收、涨跌额与涨跌幅为 null，避免误报为 0。
type Day struct {
	Date       string   `json:"date"`
	Open       float64  `json:"open"`
	Close      float64  `json:"close"`
	High       float64  `json:"high"`
	Low        float64  `json:"low"`
	YClose     *float64 `json:"yclose"`
	Change     *float64 `json:"change"`
	ChangeRate *float64 `json:"change_rate"` // 单位 %，例如 1.5 表示 1.5%
}

// NewDay 把 provider 的日行情转为输出行。provider 的涨跌幅是比例，这里统一为 %。
func NewDay(item *metal.DailyHQItem) Day {
	day := Day{Date: item.Date, Open: item.Open, Close: item.Close, High: item.High, Low: item.Low}
	if item.YClose > 0 && !math.IsInf(item.YClose, 0) {
		yclose := item.YClose
		change := item.Close - yclose
		rate := change / yclose * 100
		day.YClose, day.Change, day.ChangeRate = &yclose, &change, &rate
	}
	return day
}

// Query 是一个品种在一段时间内的日行情查询。
type Query struct {
	// Inst 是品种代码或别名，不区分大小写，空值为 Au99.99。
	Inst string
	// Start、End 为 YYYY-MM-DD（含两端）。
	Start, End string
	// LatestOnly 为 true 时只返回区间内最后一个交易日，休市时也能取到最近一天。
	LatestOnly bool
	// Fresh 跳过缓存重新采集。
	Fresh bool
}

// Daily 返回品种和区间内的日行情（按日期升序）。昨收在区间筛选前计算，区间第一天也有涨跌。
func Daily(ctx context.Context, query Query) (metal.Instrument, []*metal.DailyHQItem, error) {
	resp, err := metal.Query(ctx, &metal.QueryReq{Inst: query.Inst, Start: query.Start, End: query.End, Fresh: query.Fresh})
	if err != nil {
		return metal.Instrument{}, nil, err
	}
	if resp == nil {
		return metal.Instrument{}, nil, errors.New("贵金属日行情响应为空")
	}
	items := resp.Data
	if query.LatestOnly && len(items) > 0 {
		items = items[len(items)-1:]
	}
	return resp.Instrument, items, nil
}

// Overview 是 Desktop 贵金属页面的数据：品种信息、可选品种、截至今天的最新一天，以及历史区间。
type Overview struct {
	Inst        string             `json:"inst"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Unit        string             `json:"unit"`
	Instruments []metal.Instrument `json:"instruments"`
	Begin       string             `json:"begin"`
	End         string             `json:"end"`
	Latest      *Day               `json:"latest"`
	Results     []Day              `json:"results"`
}

// OverviewQuery 是概览查询；Begin、End、Today 为 YYYY-MM-DD，由调用方补全默认值并校验。
type OverviewQuery struct {
	// Inst 是品种代码或别名，不区分大小写，空值为 Au99.99；返回结果使用 provider 解析出的品种信息。
	Inst       string
	Begin, End string
	Today      string
	Fresh      bool
}

// earliest 是概览拉取全部历史的起点，早于上海黄金交易所的任何数据。
const earliest = "1900-01-01"

// GetOverview 一次获取截至今天的全部日行情，同时返回最新一天与历史区间，避免重复抓取同一上游全量接口。
// 最新记录独立于历史区间。
func GetOverview(ctx context.Context, query OverviewQuery) (*Overview, error) {
	inst, items, err := Daily(ctx, Query{Inst: query.Inst, Start: earliest, End: query.Today, Fresh: query.Fresh})
	if err != nil {
		return nil, err
	}
	result := &Overview{Inst: inst.ID, Name: inst.ID, Description: inst.Name, Unit: inst.Unit, Instruments: slices.Clone(metal.Instruments),
		Begin: query.Begin, End: query.End, Results: []Day{}}
	for _, item := range items {
		if item == nil {
			continue
		}
		day := NewDay(item)
		result.Latest = &day
		if item.Date >= query.Begin && item.Date <= query.End {
			result.Results = append(result.Results, day)
		}
	}
	return result, nil
}
