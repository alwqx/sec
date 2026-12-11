package aitool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alwqx/sec/lookthrough"
	"github.com/alwqx/sec/watchlist"
)

const portfolioSchema = `{
  "type": "object",
  "properties": {
    "period": {
      "type": "string",
      "enum": ["annual", "ttm"],
      "description": "净利润口径：annual 最近一个年报（默认，能拆成应占分红和应占留存），ttm 最近四个季度（不拆分红）"
    },
    "currency": {
      "type": "string",
      "enum": ["CNY", "USD", "HKD"],
      "description": "可选。把各币种小计按 FRED H.10 同一观测日的汇率折算成这个币种的总计；不传时只按原币分别小计，不做跨币种加总"
    },
    "tag": {
      "type": "string",
      "description": "可选。只算带这个能力圈标签的持仓（自选标签，大小写不敏感），如“能力圈内”",
      "maxLength": 64
    }
  },
  "additionalProperties": false
}`

// PortfolioLookThroughTool 返回 get_portfolio_lookthrough：用户自选持仓的看透盈余（巴菲特 1990、1991 年致股东信）。
func PortfolioLookThroughTool() Tool {
	return Tool{
		Name: "get_portfolio_lookthrough",
		Description: "查询用户自选持仓（sec watch position 或 Desktop 自选页填了持仓股数的证券）的看透盈余：把持仓当作按比例拥有的一家企业，" +
			"所有权比例 = 持仓股数 ÷ 公司当前总股本，乘以公司归母净利润和所有者收益，年报口径再拆成应占现金分红（税前）和应占留存；" +
			"按 CNY、USD、HKD 原币分别小计，给出持仓市值、覆盖率、组合 PE、盈利收益率、所有者收益率和分红比例。" +
			"问“我的持仓一年替我赚多少”“组合的看透盈余是多少”“留存了多少”时用它。只读当前持仓快照，不记录交易、成本和个人税；" +
			"基金、外国公司 ADS、B 股等未覆盖的持仓只计入持仓市值，比率只用覆盖市值作分母。没有持仓时 rows 为空，应提示用户先设置持仓股数。" +
			"所有数值由 sec 按固定规则计算，回答时保留 notes 里的口径说明，只陈述事实，不给调仓、加减仓或买卖建议。",
		InputSchema: json.RawMessage(portfolioSchema),
		Call:        callPortfolioLookThrough,
	}
}

type portfolioInput struct {
	Period   string `json:"period"`
	Currency string `json:"currency"`
	Tag      string `json:"tag"`
}

// portfolioRow 是一只持仓，金额单位是该行币种的元（不是亿），公司净利润单位亿。
type portfolioRow struct {
	ExCode          string   `json:"ex_code"`
	Name            string   `json:"name"`
	Currency        string   `json:"currency"`
	Shares          float64  `json:"shares"`
	MarketValue     *float64 `json:"market_value"`
	TradeDate       string   `json:"trade_date,omitempty"`
	FiscalYear      string   `json:"fiscal_year,omitempty"`
	ReportEnd       string   `json:"report_end,omitempty"`
	CompanyProfit   *float64 `json:"company_net_profit_yi"` // 公司归母净利润，单位亿
	LookProfit      *float64 `json:"look_profit"`
	LookDividend    *float64 `json:"look_dividend"`
	DividendPending bool     `json:"dividend_pending,omitempty"`
	LookRetained    *float64 `json:"look_retained"`
	OwnerYear       string   `json:"owner_year,omitempty"`
	LookOwner       *float64 `json:"look_owner"`
	LookOwnerAvg    *float64 `json:"look_owner_average"`
	OwnerAverageFor string   `json:"owner_average_for,omitempty"`
	Notes           []string `json:"notes,omitempty"`
}

// portfolioBucket 是一个币种（或折算后总计）的汇总，金额单位元，比率单位 %。
type portfolioBucket struct {
	Currency          string   `json:"currency"`
	Holdings          int      `json:"holdings"`
	MarketValue       float64  `json:"market_value"`
	NoPrice           int      `json:"no_price,omitempty"`
	ProfitCoverage    *float64 `json:"profit_coverage"`
	LookProfit        *float64 `json:"look_profit"`
	PE                *float64 `json:"pe"`
	EarningsYield     *float64 `json:"earnings_yield"`
	LookDividend      *float64 `json:"look_dividend"`
	LookRetained      *float64 `json:"look_retained"`
	PayoutRatio       *float64 `json:"payout_ratio"`
	OwnerCoverage     *float64 `json:"owner_coverage"`
	LookOwner         *float64 `json:"look_owner"`
	OwnerYield        *float64 `json:"owner_yield"`
	LookOwnerAvg      *float64 `json:"look_owner_average"`
	OwnerAverageYield *float64 `json:"owner_average_yield"`
}

type portfolioTotal struct {
	portfolioBucket
	Rates  []lookthrough.FXRate `json:"rates"`
	FXDate string               `json:"fx_date,omitempty"`
}

type portfolioData struct {
	Period      string                `json:"period"`
	Tag         string                `json:"tag,omitempty"`
	Holdings    int                   `json:"holdings"`
	Rows        []portfolioRow        `json:"rows"`
	Buckets     []portfolioBucket     `json:"buckets"`
	Total       *portfolioTotal       `json:"total,omitempty"`
	FiscalYears []lookthrough.YearMix `json:"fiscal_years"`
}

// portfolioMaxRows 是返回明细的上限，汇总仍包含全部持仓。
const portfolioMaxRows = 30

// 单只持仓的取数时限：sec ask 和 sec mcp 单次工具调用只有 30 秒，港股取数较慢，
// 超时的持仓只记原因，其余持仓照常汇总，并给行情兜底和编码留出 portfolioFetchReserve。
var (
	portfolioFetchTimeout = 25 * time.Second
	portfolioFetchReserve = 4 * time.Second
)

// portfolioStore 与 loadPortfolio 读取共享自选并计算看透盈余，测试时替换。
var (
	portfolioStore = watchlist.Default
	loadPortfolio  = lookthrough.Load
)

func callPortfolioLookThrough(ctx context.Context, input json.RawMessage) (*Result, error) {
	var in portfolioInput
	if err := Decode(input, &in); err != nil {
		return nil, err
	}
	period := strings.ToLower(strings.TrimSpace(in.Period))
	if period == "" {
		period = lookthrough.PeriodAnnual
	}
	if period != lookthrough.PeriodAnnual && period != lookthrough.PeriodTTM {
		return nil, Inputf("period 须为 annual 或 ttm")
	}
	currency := ""
	if strings.TrimSpace(in.Currency) != "" {
		var err error
		if currency, err = lookthrough.ValidCurrency(in.Currency); err != nil {
			return nil, Inputf("currency 须为 CNY、USD 或 HKD")
		}
	}
	tag := strings.TrimSpace(in.Tag)
	if utf8.RuneCountInString(tag) > 64 {
		return nil, Inputf("tag 不能超过 64 个字")
	}

	store, err := portfolioStore()
	if err != nil {
		return nil, fmt.Errorf("读取自选失败：%w", err)
	}
	items, err := store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取自选失败：%w", err)
	}
	positions := lookthrough.Positions(items, tag)
	var report *lookthrough.Report
	if len(positions) == 0 {
		report = lookthrough.Compute(nil, period)
		report.Tag = tag
	} else {
		opts := lookthrough.Options{Period: period, Currency: currency, Tag: tag}
		if lookthrough.HasUS(positions) {
			opts.Client = secClient(ctx)
		}
		opts.Fetch = lookthrough.BoundedFetch(lookthrough.NewFetcher(opts.Client, secFacts), portfolioFetchTimeout, portfolioFetchReserve)
		if report, err = loadPortfolio(ctx, positions, opts); err != nil {
			return nil, err
		}
	}
	return PortfolioResult(report), nil
}

// PortfolioResult 把看透盈余报告精简成工具结果：金额保留 2 位小数，比率保留 2 位。
func PortfolioResult(r *lookthrough.Report) *Result {
	data := &portfolioData{Period: r.Period, Tag: r.Tag, Holdings: len(r.Rows), Rows: []portfolioRow{}, Buckets: []portfolioBucket{}, FiscalYears: r.FiscalYears}
	for i, row := range r.Rows {
		if i >= portfolioMaxRows {
			break
		}
		data.Rows = append(data.Rows, portfolioRow{
			ExCode: row.ExCode, Name: row.Name, Currency: row.Currency, Shares: row.Shares,
			MarketValue: rounded(row.MarketValue, 2), TradeDate: row.TradeDate, FiscalYear: row.FiscalYear, ReportEnd: row.ReportEnd,
			CompanyProfit: yi(row.NetProfit), LookProfit: rounded(row.LookProfit, 2),
			LookDividend: rounded(row.LookDividend, 2), DividendPending: row.DividendPending, LookRetained: rounded(row.LookRetained, 2),
			OwnerYear: row.OwnerYear, LookOwner: rounded(row.LookOwner, 2), LookOwnerAvg: rounded(row.LookOwnerAvg, 2), OwnerAverageFor: row.OwnerAverageFor,
			Notes: row.Notes,
		})
	}
	for _, b := range r.Buckets {
		data.Buckets = append(data.Buckets, summarizeBucket(b))
	}
	if t := r.Total; t != nil {
		data.Total = &portfolioTotal{portfolioBucket: summarizeBucket(t.Bucket), Rates: t.Rates}
		data.Total.Currency = t.Currency
		if t.FX != nil {
			data.Total.FXDate = t.FX.Date
		}
	}

	result := NewResult("get_portfolio_lookthrough", "共享自选持仓股数（~/.sec/watchlist.json）与各持仓最新已披露财报", data)
	result.Disclaimer = r.Disclaimer
	result.Notes = append(result.Notes,
		"金额单位是各行或各小计币种的元（company_net_profit_yi 单位亿），比率单位 %",
		"回答只陈述看透盈余的事实，不给调仓、加减仓或买卖建议")
	if len(r.Rows) > portfolioMaxRows {
		result.Notes = append(result.Notes, fmt.Sprintf("共 %d 只持仓，明细只列前 %d 只，小计包含全部持仓", len(r.Rows), portfolioMaxRows))
	}
	if len(r.Rows) == 0 {
		result.Notes = append(result.Notes, "还没有设置持仓股数（或没有带该标签的持仓），可用 sec watch position <代码> <股数> 或在 Desktop 自选页填写")
	}
	result.Notes = append(result.Notes, r.Notes...)
	return result
}

func summarizeBucket(b lookthrough.Bucket) portfolioBucket {
	return portfolioBucket{
		Currency: b.Currency, Holdings: b.Holdings, MarketValue: round(b.MarketValue, 2), NoPrice: b.NoPrice,
		ProfitCoverage: rounded(b.ProfitCoverage, 2), LookProfit: rounded(b.LookProfit, 2), PE: rounded(b.PE, 2), EarningsYield: rounded(b.EarningsYield, 2),
		LookDividend: rounded(b.LookDividend, 2), LookRetained: rounded(b.LookRetained, 2), PayoutRatio: rounded(b.PayoutRatio, 2),
		OwnerCoverage: rounded(b.OwnerCoverage, 2), LookOwner: rounded(b.LookOwner, 2), OwnerYield: rounded(b.OwnerYield, 2),
		LookOwnerAvg: rounded(b.LookOwnerAvg, 2), OwnerAverageYield: rounded(b.OwnerAvgYield, 2),
	}
}
