package bondservice

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/types"
	"golang.org/x/sync/errgroup"
)

// Day 是一天的收益率曲线和 10 年期日变动。
type Day struct {
	Date        string              `json:"date"`
	Yields      map[string]*float64 `json:"yields"` // 百分比，例如 4.25 表示 4.25%
	Previous10Y *float64            `json:"previous_10y"`
	ChangeBP    *float64            `json:"change_bp"`
}

// CurveQuery 是收益率曲线页面的查询；Begin、End 为 YYYY-MM-DD，可为空。
type CurveQuery struct {
	Common
	Begin, End string
}

// CurveResult 是历史区间内的曲线，以及与区间无关的最新一天。
type CurveResult struct {
	Begin   string  `json:"begin"`
	End     string  `json:"end"`
	Latest  *Day    `json:"latest"`
	Results []Day   `json:"results"`
	Tenors  []Tenor `json:"tenors"`
}

const (
	dateLayout = "2006-01-02"
	// earliestYear 是财政部收益率曲线的起始年份。
	earliestYear = 1990
	// previousLookback 额外读取区间前 35 天所在年份，确保跨年首日的日变动仍有前一交易日基准；
	// 相邻两条记录间隔超过它时不计算日变动。
	previousLookback = 35
	// curveYearConcurrency 是同时抓取的年份数。
	curveYearConcurrency = 4
)

// ErrTimezone 表示无法加载美东时区，属于运行环境问题而不是参数或上游错误。
var ErrTimezone = errors.New("无法读取美东时区")

// Curve 按美东日期补全默认区间（截至今天、开始为截至日前 30 天）并校验，
// 按所需年份的并集抓取数据，最新行情与历史范围独立；每个年份只请求一次。
// 参数错误满足 errors.Is(err, ErrInvalidQuery)，任一年份抓取失败即返回错误，不返回跨年部分数据。
func Curve(ctx context.Context, query CurveQuery) (*CurveResult, error) {
	location, err := time.LoadLocation(types.TimezoneNewYork)
	if err != nil {
		return nil, ErrTimezone
	}
	today, _ := time.Parse(dateLayout, query.now().In(location).Format(dateLayout))
	endText := strings.TrimSpace(query.End)
	if endText == "" {
		endText = today.Format(dateLayout)
	}
	end, err := time.Parse(dateLayout, endText)
	if err != nil {
		return nil, invalid("结束日期格式无效，请使用 YYYY-MM-DD")
	}
	beginText := strings.TrimSpace(query.Begin)
	if beginText == "" {
		beginText = end.AddDate(0, 0, -30).Format(dateLayout)
	}
	begin, err := time.Parse(dateLayout, beginText)
	if err != nil {
		return nil, invalid("开始日期格式无效，请使用 YYYY-MM-DD")
	}
	if begin.After(end) {
		return nil, invalid("开始日期不能晚于结束日期")
	}
	if begin.Year() < earliestYear || end.After(today) {
		return nil, invalid("请选择 1990 年至美东今日之间的日期")
	}
	if end.After(begin.AddDate(5, 0, 0)) {
		return nil, invalid("单次历史查询范围不能超过 5 年")
	}

	years := curveYears(begin, end, today)
	items, err := fetchYears(ctx, years, query.CacheDir(ctx), query.Refresh, query.clock())
	if err != nil {
		return nil, err
	}
	latest, results := buildDays(items, beginText, endText, today)
	return &CurveResult{Begin: beginText, End: endText, Latest: latest, Results: results, Tenors: slices.Clone(Tenors)}, nil
}

// curveYears 返回历史区间和最新行情需要的年份并集，升序。
func curveYears(begin, end, today time.Time) []int {
	years := map[int]bool{}
	add := func(start, stop time.Time) {
		for year := start.Year(); year <= stop.Year(); year++ {
			if year >= earliestYear {
				years[year] = true
			}
		}
	}
	add(begin.AddDate(0, 0, -previousLookback), end)
	add(today.AddDate(0, 0, -previousLookback), today)
	ordered := make([]int, 0, len(years))
	for year := range years {
		ordered = append(ordered, year)
	}
	sort.Ints(ordered)
	return ordered
}

// fetchYears 按年份并发查询并复用本地缓存，结果按日期升序合并；年份可以不连续。
func fetchYears(ctx context.Context, years []int, cacheDir string, refresh bool, now func() time.Time) ([]*bond.BondYieldItem, error) {
	perYear := make([][]*bond.BondYieldItem, len(years))
	group, gctx := errgroup.WithContext(ctx)
	group.SetLimit(curveYearConcurrency)
	for i, year := range years {
		group.Go(func() error {
			response, err := bond.QueryBond(gctx, &bond.QueryBondReq{
				Start:    time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Format(dateLayout),
				End:      time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC).Format(dateLayout),
				CacheDir: cacheDir,
				Refresh:  refresh,
				Now:      now,
			})
			if err == nil && response == nil {
				err = errors.New("美债收益率响应为空")
			}
			if err != nil {
				// 其他年份失败后被取消的请求不重复记日志。
				if gctx.Err() == nil || ctx.Err() != nil || !errors.Is(err, context.Canceled) {
					slog.ErrorContext(ctx, "查询美债收益率失败", "year", year, "error", err)
				}
				return err
			}
			perYear[i] = response.Data
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	items := []*bond.BondYieldItem{}
	for _, data := range perYear {
		items = append(items, data...)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Date < items[j].Date })
	return items, nil
}

// buildDays 计算每天的曲线和 10 年期日变动，返回最新一天与 [beginText, endText] 内的结果。
func buildDays(items []*bond.BondYieldItem, beginText, endText string, today time.Time) (*Day, []Day) {
	todayText := today.Format(dateLayout)
	recent := today.AddDate(0, 0, -previousLookback).Format(dateLayout)
	results := []Day{}
	var latest, previous *Day
	for _, item := range items {
		if item == nil || item.Date > todayText {
			continue
		}
		day := Day{Date: item.Date, Yields: Yields(item)}
		// 年份不连续时不能将多年前的值当作前一交易日收益率。
		if previous != nil && previous.Yields["10y"] != nil && day.Yields["10y"] != nil {
			previousDate, _ := time.Parse(dateLayout, previous.Date)
			if item.DateTime.Sub(previousDate) <= previousLookback*24*time.Hour {
				day.Previous10Y = previous.Yields["10y"]
				change := (*day.Yields["10y"] - *day.Previous10Y) * 100
				day.ChangeBP = &change
			}
		}
		previous = &day
		if item.DateTime.Year() == today.Year() || item.Date >= recent {
			latest = &day
		}
		if item.Date >= beginText && item.Date <= endText {
			results = append(results, day)
		}
	}
	return latest, results
}
