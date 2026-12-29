package bond

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
	"golang.org/x/sync/errgroup"
)

const (
	defaultCacheTTL    = 6 * time.Hour
	historicalCacheTTL = 30 * 24 * time.Hour
	maxFeedBytes       = 32 << 20
)

var (
	treasuryYieldCurveURL = "https://home.treasury.gov/resource-center/data-chart-center/interest-rates/pages/xml?data=daily_treasury_yield_curve&field_tdr_date_value=%d"
)

type cachedYearFeed struct {
	Year      int       `json:"year"`
	SourceURL string    `json:"source_url"`
	FetchedAt time.Time `json:"fetched_at"`
	Body      string    `json:"body"`
}

// YieldCurveYearURL 返回财政部收益率曲线单个年度的 XML 地址。
func YieldCurveYearURL(year int) string {
	return fmt.Sprintf(treasuryYieldCurveURL, year)
}

// BondYieldItem 单日国债收益率数据
type BondYieldItem struct {
	Date          string
	DateTime      time.Time
	MissingTenors map[string]bool   // 缺失的期限键，区分真实 0% 与上游空值
	RawTenors     map[string]string // 原始 XML 收益率文本
	SourceURL     string
	FetchedAt     time.Time

	BC1Month float64 // 1个月
	BC3Month float64 // 3个月
	BC6Month float64 // 6个月
	BC1Year  float64 // 1年
	BC2Year  float64 // 2年
	BC3Year  float64 // 3年
	BC5Year  float64 // 5年
	BC7Year  float64 // 7年
	BC10Year float64 // 10年
	BC20Year float64 // 20年
	BC30Year float64 // 30年

	// 前一日收益率（10年期），接口中默认没有，排序后人工计算填充
	YClose     float64
	Change     float64
	ChangeRate float64
}

// atomFeed Atom feed 外层结构
type atomFeed struct {
	XMLName xml.Name    `xml:"feed"`
	Entry   []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Content atomContent `xml:"content"`
}

type atomContent struct {
	InnerXML string `xml:",innerxml"`
}

// treasuryProperties 内层 m:properties 结构，包含全部期限收益率
type treasuryProperties struct {
	XMLName         xml.Name      `xml:"properties"`
	NewDate         string        `xml:"NEW_DATE"`
	BC1Month        nullableYield `xml:"BC_1MONTH"`
	BC1_5Month      float64       `xml:"BC_1_5MONTH"`
	BC2Month        float64       `xml:"BC_2MONTH"`
	BC3Month        nullableYield `xml:"BC_3MONTH"`
	BC4Month        float64       `xml:"BC_4MONTH"`
	BC6Month        nullableYield `xml:"BC_6MONTH"`
	BC1Year         nullableYield `xml:"BC_1YEAR"`
	BC2Year         nullableYield `xml:"BC_2YEAR"`
	BC3Year         nullableYield `xml:"BC_3YEAR"`
	BC5Year         nullableYield `xml:"BC_5YEAR"`
	BC7Year         nullableYield `xml:"BC_7YEAR"`
	BC10Year        nullableYield `xml:"BC_10YEAR"`
	BC20Year        nullableYield `xml:"BC_20YEAR"`
	BC30Year        nullableYield `xml:"BC_30YEAR"`
	BC30YearDisplay float64       `xml:"BC_30YEARDISPLAY"`
}

// nullableYield 保留空值状态，避免把未公布的期限收益率误报为 0%。
type nullableYield struct {
	Null string `xml:"null,attr"`
	Text string `xml:",chardata"`
}

func (v nullableYield) number() (float64, bool) {
	if v.Null == "true" || strings.TrimSpace(v.Text) == "" {
		return 0, false
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(v.Text), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

func (v nullableYield) rawText() string {
	if v.Null == "true" || strings.TrimSpace(v.Text) == "" {
		return ""
	}
	return v.Text
}

// invalidTenor 返回第一个既不是空值、也不是数值的期限，全部合法时返回空字符串。
func (p treasuryProperties) invalidTenor() string {
	for _, tenor := range []struct {
		id    string
		value nullableYield
	}{
		{"1m", p.BC1Month}, {"3m", p.BC3Month}, {"6m", p.BC6Month}, {"1y", p.BC1Year}, {"2y", p.BC2Year}, {"3y", p.BC3Year},
		{"5y", p.BC5Year}, {"7y", p.BC7Year}, {"10y", p.BC10Year}, {"20y", p.BC20Year}, {"30y", p.BC30Year},
	} {
		if tenor.value.Null == "true" || strings.TrimSpace(tenor.value.Text) == "" {
			continue
		}
		if _, ok := tenor.value.number(); !ok {
			return tenor.id
		}
	}
	return ""
}

// QueryBondReq 请求结构体
type QueryBondReq struct {
	Start, End string
	// Strict 为 true 时不输出部分结果：已过去的年度没有记录、记录或数值无法解析、重复日期都返回错误。
	// 年度抓取失败在严格与非严格模式下都直接返回错误，不静默跳过失败年份。
	// 当前年度可以没有记录，此时返回空列表。
	Strict   bool
	CacheDir string
	Refresh  bool
	Now      func() time.Time
}

// QueryBondResp 返回数据结构体
type QueryBondResp struct {
	Data      []*BondYieldItem
	FetchedAt time.Time
	YearRaw   map[int]string
	YearFetch map[int]time.Time
}

// yearFetchConcurrency 是 QueryBond 同时抓取的年份数，跨多年查询时不用逐年串行等待。
const yearFetchConcurrency = 4

type yearResult struct {
	year    int
	items   []*BondYieldItem
	raw     string
	fetched time.Time
}

// fetchYears 并发抓取 [first, last] 每一年的数据，结果按年份升序返回。
// 任一年份失败即取消其余年份，报告年份最早的真实失败，而不是其他年份因此被取消的错误。
func fetchYears(ctx context.Context, req *QueryBondReq, first, last int, now time.Time) ([]yearResult, error) {
	if first == last {
		// 单年查询（如 Desktop 按年份调用）不必启动 goroutine。
		items, raw, fetched, err := fetchYearData(ctx, req, first, now)
		if err != nil {
			return nil, fmt.Errorf("fetch treasury data %d: %w", first, err)
		}
		return []yearResult{{year: first, items: items, raw: raw, fetched: fetched}}, nil
	}
	results := make([]yearResult, last-first+1)
	errs := make([]error, len(results))
	group, gctx := errgroup.WithContext(ctx)
	group.SetLimit(yearFetchConcurrency)
	for i := range results {
		y := first + i
		group.Go(func() error {
			items, raw, fetched, err := fetchYearData(gctx, req, y, now)
			if err != nil {
				errs[i] = fmt.Errorf("fetch treasury data %d: %w", y, err)
				return errs[i]
			}
			results[i] = yearResult{year: y, items: items, raw: raw, fetched: fetched}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		for _, e := range errs {
			if e != nil && (ctx.Err() != nil || !errors.Is(e, context.Canceled)) {
				return nil, e
			}
		}
		return nil, err
	}
	return results, nil
}

// QueryBond 查询美国国债收益率曲线
func QueryBond(ctx context.Context, req *QueryBondReq) (*QueryBondResp, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("req is nil")
	}

	var (
		start, end time.Time
		err        error
	)
	start, err = time.Parse(utils.LayoutYYMMDD, req.Start)
	if err != nil {
		return nil, err
	}
	end, err = time.Parse(utils.LayoutYYMMDD, req.End)
	if err != nil {
		return nil, err
	}
	if start.After(end) {
		return nil, fmt.Errorf("start date %s is after end date %s", req.Start, req.End)
	}

	now := time.Now()
	if req.Now != nil {
		now = req.Now()
	}

	var (
		allItems      []*BondYieldItem
		latestFetched time.Time
		yearRaw       = make(map[int]string)
		yearFetch     = make(map[int]time.Time)
	)
	years, err := fetchYears(ctx, req, start.Year(), end.Year(), now)
	if err != nil {
		return nil, err
	}
	for _, y := range years {
		yearRaw[y.year] = y.raw
		yearFetch[y.year] = y.fetched
		if y.fetched.After(latestFetched) {
			latestFetched = y.fetched
		}
		allItems = append(allItems, y.items...)
	}

	// 按时间升序排列，填充 YClose
	sort.Slice(allItems, func(i, j int) bool {
		return allItems[i].DateTime.Before(allItems[j].DateTime)
	})
	for i := range allItems {
		if i == 0 {
			allItems[i].YClose = -1
			allItems[i].ChangeRate = 0
		} else {
			allItems[i].YClose = allItems[i-1].BC10Year
			allItems[i].Change = allItems[i].BC10Year - allItems[i].YClose
			if allItems[i].YClose == 0.0 {
				allItems[i].ChangeRate = -1
			} else {
				allItems[i].ChangeRate = allItems[i].Change / allItems[i].YClose
			}
		}
	}

	// 按时间范围过滤
	data := make([]*BondYieldItem, 0)
	for i := range allItems {
		item := allItems[i]
		if start.After(item.DateTime) || end.Before(item.DateTime) {
			continue
		}
		data = append(data, item)
	}

	return &QueryBondResp{Data: data, FetchedAt: latestFetched, YearRaw: yearRaw, YearFetch: yearFetch}, nil
}

// CurveDay 是一天的收益率曲线，未公布的期限为 null。
type CurveDay struct {
	Date   string   `json:"date"`
	Month1 *float64 `json:"1m"`
	Month3 *float64 `json:"3m"`
	Month6 *float64 `json:"6m"`
	Year1  *float64 `json:"1y"`
	Year2  *float64 `json:"2y"`
	Year3  *float64 `json:"3y"`
	Year5  *float64 `json:"5y"`
	Year7  *float64 `json:"7y"`
	Year10 *float64 `json:"10y"`
	Year20 *float64 `json:"20y"`
	Year30 *float64 `json:"30y"`
}

// CurveDays 转为官方期限的输出结构，不含 YClose、Change 等依赖查询范围的计算字段。
func CurveDays(items []*BondYieldItem) []CurveDay {
	days := make([]CurveDay, 0, len(items))
	for _, item := range items {
		yield := func(id string, value float64) *float64 {
			if item.MissingTenors[id] {
				return nil
			}
			return &value
		}
		days = append(days, CurveDay{
			Date:   item.Date,
			Month1: yield("1m", item.BC1Month), Month3: yield("3m", item.BC3Month), Month6: yield("6m", item.BC6Month),
			Year1: yield("1y", item.BC1Year), Year2: yield("2y", item.BC2Year), Year3: yield("3y", item.BC3Year),
			Year5: yield("5y", item.BC5Year), Year7: yield("7y", item.BC7Year), Year10: yield("10y", item.BC10Year),
			Year20: yield("20y", item.BC20Year), Year30: yield("30y", item.BC30Year),
		})
	}
	return days
}

// fetchYearData 获取指定年份的国债收益率数据，支持按年度原子缓存原始 XML（历史已封账年份使用长 TTL，当年使用常规 TTL）。
func fetchYearData(ctx context.Context, req *QueryBondReq, year int, now time.Time) ([]*BondYieldItem, string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", time.Time{}, err
	}
	url := YieldCurveYearURL(year)
	stamp := func(items []*BondYieldItem, fetched time.Time) []*BondYieldItem {
		for _, item := range items {
			item.SourceURL = url
			item.FetchedAt = fetched
		}
		return items
	}
	validatePastYear := func(items []*BondYieldItem) error {
		if req.Strict && len(items) == 0 && year < now.UTC().Year() {
			return errors.New("no records for a past year")
		}
		return nil
	}
	var cacheFile string
	if req.CacheDir != "" {
		cacheFile = yearCachePath(req.CacheDir, year, url)
		if !req.Refresh {
			if data, err := os.ReadFile(cacheFile); err == nil {
				var cached cachedYearFeed
				if json.Unmarshal(data, &cached) == nil && cached.Year == year && cached.SourceURL == url {
					ttl := yearCacheTTL(year, cached.FetchedAt, now)
					if age := now.Sub(cached.FetchedAt); age >= 0 && age < ttl {
						if items, err := parseFeed([]byte(cached.Body), req.Strict); err == nil && validatePastYear(items) == nil {
							return stamp(items, cached.FetchedAt), cached.Body, cached.FetchedAt, nil
						}
					}
				}
			}
		}
	}

	slog.DebugContext(ctx, "fetchYearData", "reqURL", url)
	resp, err := utils.MakeRequest(ctx, http.MethodGet, url, nil, nil, 0)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", time.Time{}, fmt.Errorf("treasury yield curve returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes+1))
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if len(body) > maxFeedBytes {
		return nil, "", time.Time{}, errors.New("treasury yield curve response exceeds size limit")
	}

	items, err := parseFeed(body, req.Strict)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if err := validatePastYear(items); err != nil {
		return nil, "", time.Time{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", time.Time{}, err
	}
	fetched := now.UTC()
	if cacheFile != "" && !(len(items) == 0 && year < now.UTC().Year()) {
		if err := writeYearCache(req.CacheDir, cacheFile, cachedYearFeed{
			Year:      year,
			SourceURL: url,
			FetchedAt: fetched,
			Body:      string(body),
		}); err != nil {
			slog.WarnContext(ctx, "写入美债收益率年度缓存失败，跳过缓存继续返回数据", "path", cacheFile, "error", err)
		}
	}
	return stamp(items, fetched), string(body), fetched, nil
}

func yearCachePath(dir string, year int, source string) string {
	sum := sha256.Sum256([]byte(source))
	return filepath.Join(dir, fmt.Sprintf("year-%d-%s.json", year, hex.EncodeToString(sum[:])[:16]))
}

// yearCacheTTL 对已封账的历史年份（且缓存抓取发生在次年1月8日及以后）使用30天长TTL，其余使用6小时常规TTL。
func yearCacheTTL(year int, fetchedAt, now time.Time) time.Duration {
	if year < now.UTC().Year() && !fetchedAt.Before(time.Date(year+1, 1, 8, 0, 0, 0, 0, time.UTC)) {
		return historicalCacheTTL
	}
	return defaultCacheTTL
}

func writeYearCache(dir, path string, entry cachedYearFeed) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return utils.AtomicWrite(path, data)
}

// parseAtomFeed 解析 Atom feed XML 返回 BondYieldItem 列表
func parseAtomFeed(data []byte) ([]*BondYieldItem, error) {
	return parseFeed(data, false)
}

// parseFeed 解析 Atom feed；strict 为 true 时无法解析的记录和重复日期返回错误，否则跳过。
func parseFeed(data []byte, strict bool) ([]*BondYieldItem, error) {
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, err
	}

	items := make([]*BondYieldItem, 0, len(feed.Entry))
	for _, entry := range feed.Entry {
		innerXML := strings.TrimSpace(entry.Content.InnerXML)
		if innerXML == "" {
			if strict {
				return nil, errors.New("treasury entry has no content")
			}
			continue
		}
		var props treasuryProperties
		if err := xml.Unmarshal([]byte(innerXML), &props); err != nil {
			if strict {
				return nil, fmt.Errorf("parse treasury entry: %w", err)
			}
			slog.Warn("failed parse inner properties", "error", err)
			continue
		}

		// NEW_DATE 格式: "2026-01-02T00:00:00"
		dateStr := strings.TrimSpace(props.NewDate)
		if len(dateStr) >= 10 {
			dateStr = dateStr[:10]
		}
		dateTime, err := time.Parse(utils.LayoutYYMMDD, dateStr)
		if err != nil {
			if strict {
				return nil, fmt.Errorf("parse treasury date %q: %w", props.NewDate, err)
			}
			slog.Warn("failed parse date", "date", props.NewDate, "error", err)
			continue
		}
		if strict {
			if tenor := props.invalidTenor(); tenor != "" {
				return nil, fmt.Errorf("treasury %s %s is not a number", dateStr, tenor)
			}
		}

		item := &BondYieldItem{Date: dateStr, DateTime: dateTime, MissingTenors: map[string]bool{}, RawTenors: map[string]string{}}
		setTenor := func(id string, ny nullableYield, dst *float64) {
			if raw := ny.rawText(); raw != "" {
				item.RawTenors[id] = raw
			}
			if value, ok := ny.number(); ok {
				*dst = value
			} else {
				item.MissingTenors[id] = true
			}
		}
		setTenor("1m", props.BC1Month, &item.BC1Month)
		setTenor("3m", props.BC3Month, &item.BC3Month)
		setTenor("6m", props.BC6Month, &item.BC6Month)
		setTenor("1y", props.BC1Year, &item.BC1Year)
		setTenor("2y", props.BC2Year, &item.BC2Year)
		setTenor("3y", props.BC3Year, &item.BC3Year)
		setTenor("5y", props.BC5Year, &item.BC5Year)
		setTenor("7y", props.BC7Year, &item.BC7Year)
		setTenor("10y", props.BC10Year, &item.BC10Year)
		setTenor("20y", props.BC20Year, &item.BC20Year)
		setTenor("30y", props.BC30Year, &item.BC30Year)
		items = append(items, item)
	}

	// 去重（按日期）
	sort.Slice(items, func(i, j int) bool {
		return items[i].DateTime.Before(items[j].DateTime)
	})
	deduped := make([]*BondYieldItem, 0, len(items))
	for i, item := range items {
		if i > 0 && items[i-1].Date == item.Date {
			if strict {
				return nil, fmt.Errorf("duplicate treasury date %s", item.Date)
			}
			continue
		}
		deduped = append(deduped, item)
	}

	return deduped, nil
}
