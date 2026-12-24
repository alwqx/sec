package valuation

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/provider/chinabond"
	"github.com/alwqx/sec/utils"
)

// yieldAlignDays 是历史序列对齐时，交易日最多沿用几天前的国债收益率（覆盖周末和长假，比如春节、国庆）。
const yieldAlignDays = 10

// Yields 是盈利收益率、所有者收益率、FCF 收益率与 10 年期国债收益率的事实对照，单位都是 %，利差单位是百分点。
// 只做并列，不判断高估低估；无法计算的项为 nil，原因见对应的 Note。
type Yields struct {
	Supported bool    `json:"supported"`
	Note      string  `json:"note,omitempty"`    // 不支持的市场或整体说明
	Warning   string  `json:"warning,omitempty"` // 行业等口径提示（如金融行业）
	TradeDate string  `json:"trade_date"`        // 价格和市值的日期
	MarketCap float64 `json:"market_cap"`

	// EarningsYield = 1 / PE(TTM) × 100；亏损或 PE 不可用时为 nil。
	EarningsYield     *float64 `json:"earnings_yield"`
	EarningsYieldNote string   `json:"earnings_yield_note,omitempty"`
	PE                *float64 `json:"pe"` // 计算所用的 PE(TTM)，等于 pe.current

	// OwnerYield = 所有者收益 ÷ 市值 × 100，FCFYield = 自由现金流 ÷ 市值 × 100，都用最近一个财年的年报（CashYear），口径与 DCF 的逐年科目相同。
	// 现金为负时收益率也为负，并在 Note 中说明。
	CashYear       string   `json:"cash_year"`
	OwnerEarnings  *float64 `json:"owner_earnings"`
	OwnerYield     *float64 `json:"owner_yield"`
	OwnerYieldNote string   `json:"owner_yield_note,omitempty"`
	FCF            *float64 `json:"fcf"`
	FCFYield       *float64 `json:"fcf_yield"`
	FCFYieldNote   string   `json:"fcf_yield_note,omitempty"`

	// Treasury 是最近一个交易日的 10 年期国债收益率（A 股中债，美股美国财政部），取不到时为 nil，原因见 TreasuryNote。
	Treasury     *TreasuryYield `json:"treasury"`
	TreasuryNote string         `json:"treasury_note,omitempty"`
	// 各收益率减 10 年期国债收益率，单位百分点；任一项缺失时为 nil。
	EarningsSpread *float64 `json:"earnings_spread"`
	OwnerSpread    *float64 `json:"owner_spread"`
	FCFSpread      *float64 `json:"fcf_spread"`

	// History 是盈利收益率减国债收益率的历史序列，只在调用 LoadYieldHistory 后有值。
	History     *YieldHistory `json:"history,omitempty"`
	HistoryNote string        `json:"history_note,omitempty"`
}

// YieldHistory 是按交易日对齐的盈利收益率减 10 年期国债收益率（百分点）。
// 每个交易日用当天或之前最近一个有数值的国债收益率，最多往前找 yieldAlignDays 天；PE 无效或找不到国债收益率的交易日为 null。
type YieldHistory struct {
	Series        []*float64 `json:"series"` // 与 Result.Dates 对齐
	Stats         *History   `json:"stats"`  // 非空样本的分布；样本不足时 Short 为 true，不算分位
	TreasuryStart string     `json:"treasury_start"`
	TreasuryEnd   string     `json:"treasury_end"`
	Rule          string     `json:"rule"`
}

// DatedRate 是某一天的 10 年期国债收益率，单位 %。
type DatedRate struct {
	Date string  `json:"date"`
	Rate float64 `json:"rate"`
}

// 测试时替换。
var (
	getTreasury10YHistory = fetchTreasury10YHistory
	queryChinaBondHistory = func(ctx context.Context, cacheDir string, req *chinabond.GetChinaBondReq) (*chinabond.GetChinaBondResp, error) {
		return chinabond.NewClient(cacheDir).GetChinaBond(ctx, req)
	}
	queryUSBondHistory = bond.QueryBond
)

// YieldsSubject 是收益率对照用到的个股数据，与 Result 中的同名字段一致：PECurrent、PERaw 对应 Result.PE.Current（只在大于 0 时有值）和 Result.PE.Raw（上游原值）。
type YieldsSubject struct {
	TradeDate string
	Industry  string
	MarketCap float64
	PECurrent *float64
	PERaw     *float64
}

// computeYields 用 Result 中的个股数据计算收益率对照，见 ComputeYields。
func computeYields(r *Result, in DCFInputs) *Yields {
	return ComputeYields(YieldsSubject{TradeDate: r.TradeDate, Industry: r.Industry, MarketCap: r.MarketCap, PECurrent: r.PE.Current, PERaw: r.PE.Raw}, in)
}

// ComputeYields 根据已算好的估值和年报现金流、国债收益率计算对照，HK 等不支持的市场由调用方另行设置。
// 纯计算，没有 I/O；in.CashFlows 只读最近一年，按值复制后计算，不修改调用方的数据。
func ComputeYields(r YieldsSubject, in DCFInputs) *Yields {
	y := &Yields{Supported: true, TradeDate: r.TradeDate, MarketCap: r.MarketCap}
	if isFinancialIndustry(r.Industry) {
		y.Warning = "金融行业的经营现金流受存贷款等资金往来主导，所有者收益率与 FCF 收益率参考价值很低；盈利收益率不受影响。"
	}

	switch {
	case r.PECurrent != nil:
		y.PE = r.PECurrent
		y.EarningsYield = ptr(100 / *r.PECurrent)
	case r.PERaw != nil && *r.PERaw < 0:
		y.EarningsYieldNote = fmt.Sprintf("PE(TTM) 为 %.2f，最近四个季度亏损，盈利收益率没有意义", *r.PERaw)
	default:
		y.EarningsYieldNote = "PE(TTM) 不可用，无法计算盈利收益率"
	}

	if r.MarketCap <= 0 {
		y.OwnerYieldNote, y.FCFYieldNote = "市值不可用", "市值不可用"
	} else if len(in.CashFlows) == 0 {
		reason := in.CashFlowsNote
		if reason == "" {
			reason = "没有年报现金流量表"
		}
		y.OwnerYieldNote, y.FCFYieldNote = reason, reason
	} else {
		latest := in.CashFlows[0]
		latest.Fill()
		y.CashYear = latest.Year
		y.OwnerEarnings, y.FCF = latest.Owner, latest.FCF
		y.OwnerYield, y.OwnerYieldNote = cashYield(latest.Owner, r.MarketCap, latest, "所有者收益")
		y.FCFYield, y.FCFYieldNote = cashYield(latest.FCF, r.MarketCap, latest, "自由现金流")
	}

	if in.Treasury != nil {
		y.Treasury = in.Treasury
		y.EarningsSpread = spread(y.EarningsYield, in.Treasury.Rate)
		y.OwnerSpread = spread(y.OwnerYield, in.Treasury.Rate)
		y.FCFSpread = spread(y.FCFYield, in.Treasury.Rate)
	} else {
		y.TreasuryNote = in.TreasuryNote
		if y.TreasuryNote == "" {
			y.TreasuryNote = "10 年期国债收益率不可用"
		}
		y.TreasuryNote += "，不计算利差"
	}
	return y
}

func cashYield(cash *float64, marketCap float64, year CashFlowYear, name string) (*float64, string) {
	if cash == nil {
		return nil, fmt.Sprintf("%s 年报%s，无法计算%s", year.Year, year.Note, name)
	}
	value := *cash / marketCap * 100
	if *cash < 0 {
		return &value, fmt.Sprintf("%s 年%s为负", year.Year, name)
	}
	return &value, ""
}

func spread(yield *float64, rate float64) *float64 {
	if yield == nil {
		return nil
	}
	return ptr(*yield - rate)
}

// unsupportedYields 是港股等暂不支持的市场的说明。
func unsupportedYields(r *Result, note string) *Yields {
	return &Yields{Note: note, TradeDate: r.TradeDate, MarketCap: r.MarketCap}
}

// yieldMarket 按币种判断国债市场：A 股中债，美股美债。
func yieldMarket(r *Result) string {
	switch r.Currency {
	case "CNY":
		return marketCN
	case "USD":
		return marketUS
	}
	return ""
}

// LoadYieldHistory 读取估值历史期间的 10 年期国债收益率，计算盈利收益率减国债收益率的历史序列，写入 r.Yields.History。
// 历史需要逐年读取国债收益率（有磁盘缓存），所以不在 Analyze 里默认计算。失败时只写入 HistoryNote。
func LoadYieldHistory(ctx context.Context, r *Result) {
	if r == nil || r.Yields == nil || !r.Yields.Supported {
		return
	}
	market := yieldMarket(r)
	if market == "" || len(r.Dates) == 0 {
		r.Yields.HistoryNote = "没有估值历史，无法计算利差历史"
		return
	}
	start, end := r.Dates[0], r.Dates[len(r.Dates)-1]
	// 往前多取几天，第一个交易日也能沿用之前的收益率。
	from, err := time.Parse(time.DateOnly, start)
	if err != nil {
		r.Yields.HistoryNote = "估值日期无效，无法计算利差历史"
		return
	}
	var rates []DatedRate
	err = utils.Recover(ctx, "valuation.getTreasury10YHistory", func() error {
		var err error
		rates, err = getTreasury10YHistory(ctx, market, from.AddDate(0, 0, -yieldAlignDays).Format(time.DateOnly), end)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "获取 10 年期国债收益率历史失败", "market", market, "error", err)
		r.Yields.HistoryNote = "10 年期国债收益率历史获取失败"
		return
	}
	history, note := buildYieldHistory(r.Dates, r.PE.Series, r.PE.Current, rates)
	r.Yields.History, r.Yields.HistoryNote = history, note
}

// buildYieldHistory 按交易日对齐 PE 序列和国债收益率。peSeries 与 dates 对齐，只含大于 0 的 PE；rates 可以无序。
func buildYieldHistory(dates []string, peSeries []*float64, currentPE *float64, rates []DatedRate) (*YieldHistory, string) {
	if len(rates) == 0 {
		return nil, "估值历史期间没有 10 年期国债收益率"
	}
	sorted := append([]DatedRate{}, rates...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Date < sorted[j].Date })
	h := &YieldHistory{Series: make([]*float64, len(dates)), TreasuryStart: sorted[0].Date, TreasuryEnd: sorted[len(sorted)-1].Date,
		Rule: fmt.Sprintf("盈利收益率（100 ÷ PE TTM）减当天或之前最近一个交易日的 10 年期国债收益率，最多沿用 %d 天前的收益率；PE 无效或没有收益率的交易日为空", yieldAlignDays)}
	values, since := []float64{}, ""
	j := -1 // sorted[j] 是不晚于当前交易日的最后一个收益率
	for i, date := range dates {
		for j+1 < len(sorted) && sorted[j+1].Date <= date {
			j++
		}
		if i >= len(peSeries) || peSeries[i] == nil || *peSeries[i] <= 0 || j < 0 || daysBetween(sorted[j].Date, date) > yieldAlignDays {
			continue
		}
		v := 100 / *peSeries[i] - sorted[j].Rate
		h.Series[i] = &v
		values = append(values, v)
		if since == "" {
			since = date
		}
	}
	if len(values) == 0 {
		return nil, "PE 有效的交易日都没有对应的 10 年期国债收益率"
	}
	var current *float64
	if last := h.Series[len(h.Series)-1]; last != nil && currentPE != nil {
		current = last
	}
	h.Stats = buildHistory(values, since, current)
	note := ""
	if h.Stats.Short {
		note = fmt.Sprintf("有效样本 %d 个交易日，少于 %d，不计算分位", h.Stats.Samples, minPercentileSamples)
	}
	return h, note
}

// fetchTreasury10YHistory 返回 [start, end] 内每个交易日的 10 年期国债收益率（日期 YYYY-MM-DD）。
// 中债单次查询须小于一年，按自然年分段读取，已过去的年份走长期缓存。
func fetchTreasury10YHistory(ctx context.Context, market, start, end string) ([]DatedRate, error) {
	from, err := time.Parse(time.DateOnly, start)
	if err != nil {
		return nil, err
	}
	to, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return nil, err
	}
	rates := []DatedRate{}
	switch market {
	case marketCN:
		cacheDir, err := utils.SecDir("cache", "chinabond")
		if err != nil {
			cacheDir = ""
		}
		coverage, _ := time.Parse("20060102", chinabond.CoverageStart)
		for year := max(from.Year(), coverage.Year()); year <= to.Year(); year++ {
			first := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
			last := time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC)
			if first.Before(coverage) {
				first = coverage
			}
			if last.After(to) {
				last = to
			}
			if first.After(last) {
				continue
			}
			resp, err := queryChinaBondHistory(ctx, cacheDir, &chinabond.GetChinaBondReq{Start: first.Format(time.DateOnly), End: last.Format(time.DateOnly)})
			if err != nil {
				return nil, fmt.Errorf("中债 %d 年: %w", year, err)
			}
			for _, item := range resp.HeList {
				if item == nil {
					continue
				}
				rate, err := strconv.ParseFloat(strings.TrimSpace(item.TenYear), 64)
				if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || item.Date < start || item.Date > end {
					continue
				}
				rates = append(rates, DatedRate{item.Date, rate})
			}
		}
	case marketUS:
		cacheDir, err := utils.SecDir("cache", "bond")
		if err != nil {
			cacheDir = ""
		}
		resp, err := queryUSBondHistory(ctx, &bond.QueryBondReq{Start: from.Format(utils.LayoutYYMMDD), End: to.Format(utils.LayoutYYMMDD), CacheDir: cacheDir})
		if err != nil {
			return nil, err
		}
		for _, item := range resp.Data {
			if item == nil || item.MissingTenors["10y"] || math.IsNaN(item.BC10Year) || math.IsInf(item.BC10Year, 0) {
				continue
			}
			rates = append(rates, DatedRate{item.Date, item.BC10Year})
		}
	default:
		return nil, fmt.Errorf("不支持的市场 %s", market)
	}
	return rates, nil
}
