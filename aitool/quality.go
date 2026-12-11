package aitool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
)

const qualitySchema = `{
  "type": "object",
  "properties": {
    "code": {
      "type": "string",
      "description": "一只沪深北 A 股或美国本土上市美股的代码或名称，最好用 search_security 返回的 ex_code，如 SH600519、$AAPL。不支持港股、基金、指数和外国公司的美股 ADS",
      "minLength": 1
    },
    "peers": {
      "type": "boolean",
      "description": "是否同时给出同行业质量分位（A 股按申万 2021 二级行业，美股按 GICS 一级板块；ROE、毛利率、净利率、经营现金流 ÷ 净利润在最近财年的行业中位数、排名和分位），默认 false。首次查询一个行业要拉取全部同行年报，可能较慢；最多用 20 秒且不超过本次调用剩余的时间，来不及时只返回本公司面板并在 peers_note 说明"
    }
  },
  "required": ["code"],
  "additionalProperties": false
}`

// QualityTool 返回 get_quality：一家公司近 10 年的生意质量面板。
func QualityTool() Tool {
	return Tool{
		Name: "get_quality",
		Description: "查询一只 A 股或美国本土美股近 10 个财年的生意质量：逐年 ROE、ROA、权益乘数和资产负债率（看 ROE 是否靠杠杆），" +
			"毛利率、净利率的均值和波动（金融企业改用成本收入比），经营现金流 ÷ 净利润和扣非 ÷ 归母净利润的多年累计值，" +
			"资本支出 ÷ 净利润、有息负债 ÷ 净利润，“留存 1 元是否创造 1 元市值”的检验和增量 ROE，" +
			"以及按拆股、送转调整后的股本变化（稀释或缩股）、逐年回购金额与均价和当年 PE、PB 在近 10 年中的分位。" +
			"问“ROE 稳定吗”“利润是不是现金”“在行业里排第几”（传 peers=true）时用它；“现在贵不贵”用 get_valuation，“所有者收益是多少”用 get_owner_earnings。所有数值由 sec 按固定规则计算，只陈述事实，" +
			"回答时保留 notes 里的口径说明，不能把结果说成评分或买卖建议。",
		InputSchema: json.RawMessage(qualitySchema),
		Call:        callQuality,
	}
}

// qualityUS 给质量面板和同行业比较提供 SEC 客户端，复用工具共享的 XBRL 缓存。
func qualityUS(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
	client := secClient(ctx)
	return client, secFacts.Loader(client), nil
}

// 同行业比较的时限：sec ask 和 sec mcp 单次工具调用只有 30 秒，本公司面板（冷缓存的美股可能要十几秒）算完后
// 只用剩下的时间比较同行，并给编码和返回结果留出 qualityPeersReserve；剩下的时间不到 qualityPeersMinimum 时不比较。
// 首次拉取一个行业的同行年报超时时放弃比较，仍然返回本公司面板。
var (
	qualityPeersTimeout = 20 * time.Second
	qualityPeersReserve = 2 * time.Second
	qualityPeersMinimum = time.Second
)

// peersBudget 返回这次同行比较可以用的时间：不超过 qualityPeersTimeout，父 ctx 有截止时间时不超过剩余时间减去 qualityPeersReserve。
// 返回 false 时剩下的时间不够，不比较。
func peersBudget(ctx context.Context) (time.Duration, bool) {
	budget := qualityPeersTimeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)-qualityPeersReserve)
	}
	return budget, budget >= qualityPeersMinimum
}

// analyzeQuality 与 loadQualityPeers 计算质量面板和同行业分位，测试时替换。
var (
	analyzeQuality = func(ctx context.Context, exCode string) (*quality.Result, error) {
		return quality.Analyze(ctx, exCode, qualityUS)
	}
	loadQualityPeers = func(ctx context.Context, r *quality.Result) {
		quality.LoadPeers(ctx, r, quality.PeerOptions{US: qualityUS})
	}
)

func callQuality(ctx context.Context, input json.RawMessage) (*Result, error) {
	var in struct {
		Code  string `json:"code"`
		Peers bool   `json:"peers"`
	}
	if err := Decode(input, &in); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, Inputf("code 不能为空，请给出一只 A 股或美股的代码或名称")
	}
	secs, err := sina.Resolve(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("搜索证券失败：%w", err)
	}
	if len(secs) == 0 {
		return nil, Inputf("没有找到证券 %s，请检查代码，或先用 search_security 搜索", code)
	}
	var noData error
	for _, sec := range valuation.Candidates(secs, code) {
		r, err := analyzeQuality(ctx, sec.ExCode)
		switch {
		case errors.Is(err, utils.ErrPanic):
			return nil, fmt.Errorf("质量面板计算失败：%w", err)
		case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
			return nil, fmt.Errorf("质量面板计算超时或被取消：%w", err)
		case errors.Is(err, quality.ErrNoData):
			if noData == nil {
				noData = Inputf("%s：%v", securityLabel(sec.ExCode, sec.Name), err)
			}
			continue
		case errors.Is(err, quality.ErrUnsupported):
			return nil, Inputf("%s：%v", securityLabel(sec.ExCode, sec.Name), err)
		case err != nil:
			return nil, fmt.Errorf("质量面板计算失败：%w", err)
		}
		if r.Name == "" {
			r.Name = sec.Name
		}
		if in.Peers {
			if budget, ok := peersBudget(ctx); !ok {
				r.PeersNote = "本公司面板用掉了这次调用的大部分时间，来不及比较同行，本次不提供行业分位，可稍后重试"
			} else {
				peersCtx, cancel := context.WithTimeout(ctx, budget)
				loadQualityPeers(peersCtx, r)
				cancel()
				if r.Peers == nil && r.PeersNote == "" {
					r.PeersNote = "同行业比较没有在限定时间内完成，本次不提供行业分位，可稍后重试"
				}
			}
		}
		return QualityResult(r), nil
	}
	return nil, noData
}

// QualityResult 把质量面板精简成给模型的结果：比率保留 2 位小数、倍数 3 位，金额换成亿，
// 去掉逐年的资产、权益、股数统计日等明细、回购方案逐条记录和同行业逐家数据，说明并入 notes。
func QualityResult(r *quality.Result) *Result {
	data := &qualityData{
		ExCode: r.Code, Name: r.Name, Industry: r.Industry, Market: r.Market, Currency: r.Currency, CompanyType: r.CompanyType,
		Financial: r.Financial, FromYear: r.FromYear, ToYear: r.ToYear, Expected: r.Expected, Short: r.Short, Missing: nonNil(r.Missing),
		Years: make([]qualityYear, 0, len(r.Years)), Summaries: make([]qualitySummary, 0, len(r.Summaries)),
		Retention: summarizeRetention(r.Retention), Shares: summarizeShares(r.Shares), PeersNote: r.PeersNote,
	}
	for _, y := range r.Years {
		data.Years = append(data.Years, qualityYear{
			Year: y.Year, Revenue: yi(y.Revenue), ParentNetProfit: yi(y.ParentNetProfit), OperatingCash: yi(y.OperatingCash), Dividends: yi(y.Dividends),
			ROE: rounded(y.ROE, 2), ROA: rounded(y.ROA, 2), DebtRatio: rounded(y.DebtRatio, 2), EquityMultiplier: rounded(y.EquityMultiplier, 3),
			GrossMargin: rounded(y.GrossMargin, 2), NetMargin: rounded(y.NetMargin, 2), CostIncomeRatio: rounded(y.CostIncomeRatio, 2),
			CashToProfit: rounded(y.CashToProfit, 3), DeductRatio: rounded(y.DeductRatio, 3),
			CapexToProfit: rounded(y.CapexToProfit, 3), DebtToProfit: rounded(y.DebtToProfit, 3),
		})
	}
	for _, s := range r.Summaries {
		digits := ratioDigits(s.Unit)
		data.Summaries = append(data.Summaries, qualitySummary{
			Key: s.Key, Name: s.Name, Unit: s.Unit, Samples: s.Samples,
			Mean: rounded(s.Mean, digits), Min: rounded(s.Min, digits), MinYear: s.MinYear, Max: rounded(s.Max, digits),
			StdDev: rounded(s.StdDev, digits), Latest: rounded(s.Latest, digits), LatestYear: s.LatestYear, Cumulative: rounded(s.Cumulative, digits),
			Above: s.Above, Threshold: s.Threshold, Rule: s.Rule, Note: s.Note,
		})
	}
	if p := r.Peers; p != nil {
		peers := &qualityPeers{Scheme: p.SchemeLabel, Industry: p.Industry, Date: p.Date, Year: p.Year, Total: p.Total, Available: p.Available,
			Metrics: make([]qualityPeerMetric, 0, len(p.Metrics))}
		for _, m := range p.Metrics {
			digits := ratioDigits(m.Unit)
			peers.Metrics = append(peers.Metrics, qualityPeerMetric{
				Key: m.Key, Name: m.Name, Unit: m.Unit, Value: rounded(m.Value, digits), Samples: m.Samples, Short: m.Short,
				Median: rounded(m.Median, digits), Rank: m.Rank, Percentile: rounded(m.Percentile, 2), Rule: m.Rule, Note: m.Note,
			})
		}
		data.Peers = peers
	}

	result := NewResult("get_quality", r.Source, data)
	result.AsOf = r.ToYear
	result.Disclaimer = r.Disclaimer
	result.Notes = append(result.Notes, fmt.Sprintf("金额单位是亿%s，股数单位是亿股，比率单位是 %%，倍数没有单位；null 表示缺失或不适用，原因见 note", currencyUnit(r.Currency)))
	if r.Short {
		result.Notes = append(result.Notes, fmt.Sprintf("只有 %d 个财年的年报，少于 %d 年，样本不足", len(r.Years), r.Expected))
	}
	result.Notes = append(result.Notes, r.Notes...)
	result.Notes = append(result.Notes, r.Shares.Notes...)
	if r.Peers != nil {
		result.Notes = append(result.Notes, r.Peers.Notes...)
	}
	return result
}

// ratioDigits 是比率保留的小数位：百分数 2 位，倍数 3 位（如 0.721 的现金含量）。
func ratioDigits(unit string) int {
	if unit == "%" {
		return 2
	}
	return 3
}

func summarizeRetention(t quality.Retention) qualityRetention {
	return qualityRetention{
		Applicable: t.Applicable, FromYear: t.FromYear, ToYear: t.ToYear, Years: t.Years, StartDate: t.StartDate, EndDate: t.EndDate,
		StartMarketCap: yi(t.StartMarketCap), EndMarketCap: yi(t.EndMarketCap), MarketCapChange: yi(t.MarketCapChange), Retained: yi(t.Retained),
		PerDollar: rounded(t.PerDollar, 3), BaseYear: t.BaseYear, BaseProfit: yi(t.BaseProfit), LatestProfit: yi(t.LatestProfit),
		IncrementalRetained: yi(t.IncrementalRetained), IncrementalROE: rounded(t.IncrementalROE, 2), Rule: t.Rule, Note: t.Note,
	}
}

func summarizeShares(s quality.ShareChange) qualityShares {
	out := qualityShares{
		FromYear: s.FromYear, ToYear: s.ToYear, CAGR: rounded(s.CAGR, 2), Change: rounded(s.Change, 2),
		Diluted: nonNil(s.Diluted), Shrunk: nonNil(s.Shrunk), BuybackTotal: yi(s.BuybackTotal), BuybackYears: nonNil(s.BuybackYears),
		Programs: len(s.Programs), Rule: s.Rule, BuybackRule: s.BuybackRule, Note: s.Note,
		Years: make([]qualityShareYear, 0, len(s.Years)), Events: make([]qualityShareEvent, 0, len(s.Events)),
	}
	for _, y := range s.Years {
		out.Years = append(out.Years, qualityShareYear{
			Year: y.Year, Adjusted: yi(y.Adjusted), Change: rounded(y.Change, 2), Direction: y.Direction,
			Buyback: yi(y.Buyback), BuybackPrice: rounded(y.BuybackPrice, 2),
			PE: rounded(y.PE, 2), PB: rounded(y.PB, 2), PEPercentile: rounded(y.PEPercentile, 2), PBPercentile: rounded(y.PBPercentile, 2),
		})
	}
	for _, e := range s.Events {
		out.Events = append(out.Events, qualityShareEvent{Date: e.Date, Kind: e.Kind, Ratio: e.Ratio})
	}
	return out
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func currencyUnit(currency string) string {
	if currency == "USD" {
		return "美元"
	}
	return "元"
}

// qualityData 是 get_quality 的精简输出，字段含义见 quality.Result。
type qualityData struct {
	ExCode      string           `json:"ex_code"`
	Name        string           `json:"name"`
	Industry    string           `json:"industry"`
	Market      string           `json:"market"`
	Currency    string           `json:"currency"`
	CompanyType string           `json:"company_type"`
	Financial   bool             `json:"financial"`
	FromYear    string           `json:"from_year"`
	ToYear      string           `json:"to_year"`
	Expected    int              `json:"expected"`
	Short       bool             `json:"short"`
	Missing     []string         `json:"missing"`
	Years       []qualityYear    `json:"years"`
	Summaries   []qualitySummary `json:"summaries"`
	Retention   qualityRetention `json:"retention"`
	Shares      qualityShares    `json:"shares"`
	Peers       *qualityPeers    `json:"peers,omitempty"` // 只在 peers=true 且比较成功时有值
	PeersNote   string           `json:"peers_note,omitempty"`
}

// qualityYear 是一个财年的主要数值：金额单位亿，比率单位 %，倍数没有单位。
type qualityYear struct {
	Year             string   `json:"year"`
	Revenue          *float64 `json:"revenue"`
	ParentNetProfit  *float64 `json:"parent_net_profit"`
	OperatingCash    *float64 `json:"operating_cash"`
	Dividends        *float64 `json:"dividends"`
	ROE              *float64 `json:"roe"`
	ROA              *float64 `json:"roa"`
	DebtRatio        *float64 `json:"debt_ratio"`
	EquityMultiplier *float64 `json:"equity_multiplier"`
	GrossMargin      *float64 `json:"gross_margin"`
	NetMargin        *float64 `json:"net_margin"`
	CostIncomeRatio  *float64 `json:"cost_income_ratio"`
	CashToProfit     *float64 `json:"cash_to_profit"`
	DeductRatio      *float64 `json:"deduct_ratio"`
	CapexToProfit    *float64 `json:"capex_to_profit"`
	DebtToProfit     *float64 `json:"debt_to_profit"`
}

type qualitySummary struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Unit       string   `json:"unit"`
	Samples    int      `json:"samples"`
	Mean       *float64 `json:"mean"`
	Min        *float64 `json:"min"`
	MinYear    string   `json:"min_year,omitempty"`
	Max        *float64 `json:"max"`
	StdDev     *float64 `json:"std_dev"`
	Latest     *float64 `json:"latest"`
	LatestYear string   `json:"latest_year,omitempty"`
	Cumulative *float64 `json:"cumulative"`
	Above      *int     `json:"above,omitempty"`
	Threshold  *float64 `json:"threshold,omitempty"`
	Rule       string   `json:"rule"`
	Note       string   `json:"note,omitempty"`
}

// qualityRetention 是 1 元留存检验和增量 ROE，金额单位亿。
type qualityRetention struct {
	Applicable          bool     `json:"applicable"`
	FromYear            string   `json:"from_year"`
	ToYear              string   `json:"to_year"`
	Years               int      `json:"years"`
	StartDate           string   `json:"start_date"`
	EndDate             string   `json:"end_date"`
	StartMarketCap      *float64 `json:"start_market_cap"`
	EndMarketCap        *float64 `json:"end_market_cap"`
	MarketCapChange     *float64 `json:"market_cap_change"`
	Retained            *float64 `json:"retained"`
	PerDollar           *float64 `json:"per_dollar"`
	BaseYear            string   `json:"base_year"`
	BaseProfit          *float64 `json:"base_profit"`
	LatestProfit        *float64 `json:"latest_profit"`
	IncrementalRetained *float64 `json:"incremental_retained"`
	IncrementalROE      *float64 `json:"incremental_roe"`
	Rule                string   `json:"rule"`
	Note                string   `json:"note,omitempty"`
}

// qualityShares 是股本变化与回购：可比股数单位亿股，回购金额单位亿。Programs 是 A 股回购方案的条数，明细不返回。
type qualityShares struct {
	FromYear     string              `json:"from_year"`
	ToYear       string              `json:"to_year"`
	Years        []qualityShareYear  `json:"years"`
	CAGR         *float64            `json:"cagr"`
	Change       *float64            `json:"change"`
	Diluted      []string            `json:"diluted"`
	Shrunk       []string            `json:"shrunk"`
	Events       []qualityShareEvent `json:"events"`
	BuybackTotal *float64            `json:"buyback_total"`
	BuybackYears []string            `json:"buyback_years"`
	Programs     int                 `json:"programs"`
	Rule         string              `json:"rule"`
	BuybackRule  string              `json:"buyback_rule"`
	Note         string              `json:"note,omitempty"`
}

type qualityShareYear struct {
	Year         string   `json:"year"`
	Adjusted     *float64 `json:"adjusted"` // 按之后的拆股、送转调整后的可比股数，亿股
	Change       *float64 `json:"change"`
	Direction    string   `json:"direction,omitempty"`
	Buyback      *float64 `json:"buyback"`
	BuybackPrice *float64 `json:"buyback_price"`
	PE           *float64 `json:"pe"`
	PB           *float64 `json:"pb"`
	PEPercentile *float64 `json:"pe_percentile"`
	PBPercentile *float64 `json:"pb_percentile"`
}

type qualityShareEvent struct {
	Date  string  `json:"date"`
	Kind  string  `json:"kind"`
	Ratio float64 `json:"ratio"`
}

// qualityPeers 是同行业质量分位，只保留各指标的汇总，不含逐家数据。
type qualityPeers struct {
	Scheme    string              `json:"scheme"`
	Industry  string              `json:"industry"`
	Date      string              `json:"date"`
	Year      string              `json:"year"`
	Total     int                 `json:"total"`
	Available int                 `json:"available"`
	Metrics   []qualityPeerMetric `json:"metrics"`
}

type qualityPeerMetric struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Unit       string   `json:"unit"`
	Value      *float64 `json:"value"`
	Samples    int      `json:"samples"`
	Short      bool     `json:"short"`
	Median     *float64 `json:"median"`
	Rank       *int     `json:"rank"`
	Percentile *float64 `json:"percentile"`
	Rule       string   `json:"rule"`
	Note       string   `json:"note,omitempty"`
}
