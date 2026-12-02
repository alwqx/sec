// Package hkma 采集香港金融管理局（HKMA）《金融数据月报》公布的港元汇率。
package hkma

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/types"
)

// ForexURL 是《金融数据月报》表6.1「汇率及港匯指數」的日度数据接口。
const ForexURL = "https://api.hkma.gov.hk/public/market-data-and-statistics/monthly-statistical-bulletin/er-ir/er-eeri-daily"

// Earliest 是该接口当前可见的最早记录日期。
const Earliest = "19810102"

// Pairs 只包含港币对美元。`cny` 字段自1981年起即有数值，早于离岸人民币市场，
// 来源也未说明其在岸／离岸口径，因此不将其作为 CNY 或 CNH 提供。
var Pairs = []string{"USD/HKD"}

const pageSize = 1000
const maxPages = 50

type Client struct{ forex.Cache }

func NewClient(cacheDir string) *Client { return &Client{Cache: forex.Cache{CacheDir: cacheDir}} }

type envelope struct {
	Header struct {
		Success bool   `json:"success"`
		Code    string `json:"err_code"`
		Message string `json:"err_msg"`
	} `json:"header"`
	Result struct {
		Size    int                          `json:"datasize"`
		Records []map[string]json.RawMessage `json:"records"`
	} `json:"result"`
}

func pageURL(from, to string, offset int) string {
	q := url.Values{}
	q.Set("choose", "end_of_day")
	q.Set("from", from)
	q.Set("to", to)
	q.Set("sortby", "end_of_day")
	q.Set("sortorder", "asc")
	q.Set("pagesize", strconv.Itoa(pageSize))
	q.Set("offset", strconv.Itoa(offset))
	return ForexURL + "?" + q.Encode()
}

// parsePage 校验一页记录：日期须在请求区间内、严格递增且晚于上一页最后一天。
// 上游无记录时返回 err_code 1001。
func parsePage(raw []byte, from, to, after string) ([]forex.Observation, error) {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("HKMA汇率响应不是有效 JSON：%w", err)
	}
	if !env.Header.Success {
		return nil, fmt.Errorf("HKMA汇率接口返回错误：%s %s", env.Header.Code, env.Header.Message)
	}
	switch {
	case env.Header.Code == "1001" && len(env.Result.Records) == 0 && env.Result.Size == 0:
		return []forex.Observation{}, nil
	case env.Header.Code != "0000" || env.Result.Size != len(env.Result.Records) || len(env.Result.Records) == 0 || len(env.Result.Records) > pageSize:
		return nil, fmt.Errorf("HKMA汇率响应元数据无效：%s %s", env.Header.Code, env.Header.Message)
	}
	items := make([]forex.Observation, 0, len(env.Result.Records))
	previous := after
	for _, row := range env.Result.Records {
		var date string
		if err := json.Unmarshal(row["end_of_day"], &date); err != nil {
			return nil, fmt.Errorf("HKMA汇率日期字段无效")
		}
		parsed, err := time.Parse("2006-01-02", date)
		if err != nil || date < from || date > to || date <= previous {
			return nil, fmt.Errorf("HKMA汇率日期越界、重复、无效或未按日期排序：%q", date)
		}
		previous = date
		rawUSD, ok := row["usd"]
		if !ok {
			return nil, fmt.Errorf("HKMA汇率缺少 usd 字段：%s", date)
		}
		text := string(bytes.TrimSpace(rawUSD))
		if text == "null" {
			text = ""
		} else if _, err := strconv.ParseFloat(text, 64); err != nil {
			return nil, fmt.Errorf("HKMA汇率 usd 字段不是数值：%s", date)
		}
		value, err := forex.Number(text)
		if err != nil {
			return nil, err
		}
		item := forex.NewObservation("USD/HKD", parsed.Format("2006-01-02"), "", time.Time{})
		item.Value = value
		item.RawValues["usd"] = string(rawUSD)
		if value == nil {
			item.Note = "来源当日无观测值"
		}
		items = append(items, item)
	}
	return items, nil
}

// ForexHistory 返回 HKMA 公布的港元日度汇率。来源注明其基于恒生银行提供的电汇或现钞
// 平均收市中间价，按香港日期记录，未公布具体收市时刻，因此不填写固定观测时点。
func (c *Client) ForexHistory(ctx context.Context, req *forex.Request) (*forex.Result, error) {
	if err := req.Validate(Pairs, Earliest); err != nil {
		return nil, err
	}
	begin, _ := time.Parse("20060102", req.Begin)
	end, _ := time.Parse("20060102", req.End)
	from, to := begin.Format("2006-01-02"), end.Format("2006-01-02")
	result := &forex.Result{Provider: "HKMA", PriceType: "closing-middle-rate", Frequency: "daily", Timezone: types.TimezoneHongKong, DateBasis: "hong-kong-date", Begin: req.Begin, End: req.End, DataVersion: "current-visible-revision", Observations: []forex.Observation{}, SnapshotCoverage: map[string][2]string{}, Notes: []string{
		"香港金融管理局《金融数据月报》表6.1日度数据：每1美元兑换的港元。来源注明汇率基于恒生银行提供的电汇或现钞平均收市中间价，按香港日期记录，未公布具体收市时刻。",
		"不是联系汇率制度的兑换保证，也不是银行间成交价；保留来源公布的周六记录，不补节假日。与 FRED 纽约中午价时点不同，不混用、不拼接，也不用于交叉汇率推导。",
		"HKMA 人民币字段 cny 自1981年起即有数值，早于离岸人民币市场，来源未说明在岸／离岸口径，因此不作为 CNY 或 CNH 提供。",
	}}
	items, mixed, err := c.pages(ctx, from, to)
	if mixed && !c.Refresh {
		// 各页缓存时间不同，期间上游增删记录会让分页整体错位：插入导致日期重叠（报错），
		// 删除导致漏掉一条（日期校验无法发现，HKMA 也不返回总数）。新旧页混用时全部重新抓取。
		items, _, err = c.refreshed().pages(ctx, from, to)
	}
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		result.Observations = append(result.Observations, item)
		if item.Value != nil {
			bounds := result.SnapshotCoverage[item.Pair]
			if bounds[0] == "" {
				bounds[0] = item.Date
			}
			bounds[1] = item.Date
			result.SnapshotCoverage[item.Pair] = bounds
		}
	}
	return result, nil
}

func (c *Client) refreshed() *Client {
	clone := *c
	clone.Refresh = true
	return &clone
}

// pages 按偏移分页读取全部记录。mixed 表示读取过程中既有命中缓存的页，也有本次新抓取的页；
// 只有一页时不存在混用问题。
func (c *Client) pages(ctx context.Context, from, to string) ([]forex.Observation, bool, error) {
	started := time.Now()
	var all []forex.Observation
	cached, fresh := false, false
	after := ""
	for page := 0; ; page++ {
		if page == maxPages {
			return nil, cached && fresh, fmt.Errorf("HKMA汇率分页超过上限")
		}
		address := pageURL(from, to, page*pageSize)
		var items []forex.Observation
		_, fetched, err := c.Snapshot(ctx, address, 6*time.Hour, nil, func(raw []byte) error {
			var err error
			items, err = parsePage(raw, from, to, after)
			return err
		})
		if err != nil {
			// 校验失败的页不会写入缓存；之前若有命中缓存的页，也视为可能混用。
			return nil, cached, err
		}
		if fetched.Before(started) {
			cached = true
		} else {
			fresh = true
		}
		for _, item := range items {
			item.Source, item.FetchedAt = address, fetched
			all = append(all, item)
		}
		if len(items) < pageSize {
			return all, cached && fresh, nil
		}
		after = items[len(items)-1].Date
	}
}
