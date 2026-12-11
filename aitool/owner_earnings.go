package aitool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alwqx/sec/valuation"
)

const ownerEarningsSchema = `{
  "type": "object",
  "properties": {
    "code": {
      "type": "string",
      "description": "一只沪深北 A 股或美国本土上市美股的代码或名称，最好用 search_security 返回的 ex_code，如 SH600519、$AAPL。不支持港股、基金、指数和外国公司的美股 ADS",
      "minLength": 1
    },
    "dcf_base": {
      "type": "string",
      "enum": ["owner", "fcf"],
      "description": "反向 DCF 的现金基数：owner 所有者收益（默认），fcf 自由现金流；都用近 3 个年报平均"
    },
    "wacc_source": {
      "type": "string",
      "enum": ["fixed", "treasury"],
      "description": "反向 DCF 的折现率来源：fixed 用 wacc（默认 8%），treasury 用当前 10 年期国债收益率（A 股中债，美股美国财政部）"
    },
    "wacc": {
      "type": "number",
      "description": "固定折现率，单位 %，1 到 50，默认 8。wacc_source 为 treasury 时只在取不到国债收益率时作为回退值，但传了仍须在 1 到 50 之间（否则是参数错误），不需要回退值时不要传"
    },
    "terminal_growth": {
      "type": "number",
      "description": "永续增长率，单位 %，-5 到 20，默认 3；须比折现率至少低 1 个百分点"
    }
  },
  "required": ["code"],
  "additionalProperties": false
}`

// OwnerEarningsTool 返回 get_owner_earnings：所有者收益逐年明细、收益率与 10 年期国债收益率对照、反向 DCF 隐含增长率。
func OwnerEarningsTool() Tool {
	return Tool{
		Name: "get_owner_earnings",
		Description: "查询一只 A 股或美国本土美股的所有者收益（巴菲特 1986 年致股东信：归母净利润 + 折旧摊销 − 维持性资本支出，维持性资本支出以折旧摊销近似、不超过实际资本支出）" +
			"和自由现金流（经营活动现金流 − 资本支出）近 3 个年报的逐年科目与平均值；盈利收益率（1 ÷ PE TTM）、所有者收益率、FCF 收益率与 10 年期国债收益率的对照和利差；" +
			"以及反向 DCF：按当前收盘价倒推的未来 5 年增长率（市场隐含增长率）。" +
			"问“所有者收益是多少”“收益率比国债高多少”“现在的价格隐含多少增长”时用它，比 get_valuation 输出短。所有数值由 sec 按固定规则计算，" +
			"隐含增长率只说明价格里包含的假设，不是预测；回答时保留 notes 里的口径说明，不能说成买卖建议。港股、外国公司暂不支持。",
		InputSchema: json.RawMessage(ownerEarningsSchema),
		Call:        callOwnerEarnings,
	}
}

type ownerEarningsInput struct {
	Code           string   `json:"code"`
	DCFBase        string   `json:"dcf_base"`
	WACCSource     string   `json:"wacc_source"`
	WACC           *float64 `json:"wacc"`
	TerminalGrowth *float64 `json:"terminal_growth"`
}

// cashYearSummary 是一个财年的现金科目，金额单位亿。
type cashYearSummary struct {
	Year        string   `json:"year"`
	NetProfit   *float64 `json:"net_profit"` // 归母净利润
	DA          *float64 `json:"da"`         // 折旧摊销
	Capex       *float64 `json:"capex"`
	Maintenance *float64 `json:"maintenance_capex"`
	Owner       *float64 `json:"owner_earnings"`
	OCF         *float64 `json:"ocf"`
	FCF         *float64 `json:"fcf"`
	Note        string   `json:"note,omitempty"`
}

// reverseDCFSummary 是反向 DCF 的结果和所用假设。
type reverseDCFSummary struct {
	Base                 string   `json:"base"`
	BasePeriod           string   `json:"base_period"`
	BaseCash             *float64 `json:"base_cash"` // 现金基数，单位亿
	WACC                 float64  `json:"wacc"`
	WACCSource           string   `json:"wacc_source"`
	TreasuryDate         string   `json:"treasury_date,omitempty"`
	TerminalGrowth       float64  `json:"terminal_growth"`
	TerminalGrowthSource string   `json:"terminal_growth_source,omitempty"`
	ImpliedGrowth        *float64 `json:"implied_growth"` // 单位 %；无解或不适用时为 null，原因见 note
	Note                 string   `json:"note,omitempty"`
}

type ownerEarningsData struct {
	ExCode    string            `json:"ex_code"`
	Name      string            `json:"name"`
	Currency  string            `json:"currency"`
	TradeDate string            `json:"trade_date"`
	Price     float64           `json:"price"`
	MarketCap float64           `json:"market_cap"` // 单位亿
	Formula   string            `json:"formula"`
	Years     []cashYearSummary `json:"years"` // 近 3 个年报，从新到旧
	// OwnerAverage、FCFAverage 是近 3 个年报的平均，不足 3 年或有缺失时为 null。
	OwnerAverage *float64          `json:"owner_average"`
	FCFAverage   *float64          `json:"fcf_average"`
	Yields       *yieldsSummary    `json:"yields"`
	ReverseDCF   reverseDCFSummary `json:"reverse_dcf"`
}

func callOwnerEarnings(ctx context.Context, input json.RawMessage) (*Result, error) {
	var in ownerEarningsInput
	if err := Decode(input, &in); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, Inputf("code 不能为空，请给出一只 A 股或美股的代码或名称")
	}
	base := in.DCFBase
	if base == "" {
		base = valuation.BaseOwner
	}
	if base != valuation.BaseOwner && base != valuation.BaseFCF {
		return nil, Inputf("dcf_base 须为 owner 或 fcf")
	}
	params, err := dcfParams(nil, in.WACC, in.WACCSource, base, in.TerminalGrowth, nil)
	if err != nil {
		return nil, err
	}
	sec, r, err := analyzeValuation(ctx, code, params, false)
	if err != nil {
		return nil, err
	}
	name := sec.Name
	if name == "" {
		name = r.Name
	}
	return OwnerEarningsResult(sec.ExCode, name, r), nil
}

// OwnerEarningsResult 从估值结果中取出所有者收益、收益率对照和反向 DCF。
func OwnerEarningsResult(exCode, name string, r *valuation.Result) *Result {
	d := r.DCF
	data := &ownerEarningsData{
		ExCode: exCode, Name: name, Currency: r.Currency, TradeDate: r.TradeDate, Price: r.Price, MarketCap: round(r.MarketCap/1e8, 2),
		Formula: valuation.BaseLabel(valuation.BaseOwner) + "；" + valuation.BaseLabel(valuation.BaseFCF),
		Years:   make([]cashYearSummary, 0, ownerEarningsYears),
		Yields:  summarizeYields(r.Yields),
		ReverseDCF: reverseDCFSummary{
			Base: d.Params.CashBase(), BasePeriod: d.BasePeriod, BaseCash: yi(d.BaseCash),
			WACC: round(d.Params.WACC, 4), WACCSource: d.WACCSource, TerminalGrowth: d.Params.TerminalGrowth, TerminalGrowthSource: d.TerminalGrowthSource,
			ImpliedGrowth: rounded(d.ImpliedGrowth, 2), Note: d.ImpliedGrowthNote,
		},
	}
	if d.Treasury != nil {
		data.ReverseDCF.TreasuryDate = d.Treasury.Date
	}
	if !d.Applicable && data.ReverseDCF.Note == "" {
		data.ReverseDCF.Note = d.Note
	}
	var owner, fcf []*float64
	years := d.BaseYears
	if len(years) > ownerEarningsYears {
		years = years[:ownerEarningsYears]
	}
	for _, y := range years {
		data.Years = append(data.Years, cashYearSummary{
			Year: y.Year, NetProfit: yi(y.NetProfit), DA: yi(y.DA), Capex: yi(y.Capex), Maintenance: yi(y.Maintenance),
			Owner: yi(y.Owner), OCF: yi(y.OCF), FCF: yi(y.FCF), Note: y.Note,
		})
		owner, fcf = append(owner, y.Owner), append(fcf, y.FCF)
	}
	data.OwnerAverage, data.FCFAverage = yi(average3(owner)), yi(average3(fcf))

	source := "东方财富年报现金流量表与估值"
	if r.Currency == "USD" {
		source = "SEC EDGAR XBRL 与新浪美股日线"
	}
	result := NewResult("get_owner_earnings", source, data)
	result.AsOf = r.TradeDate
	result.Disclaimer = r.Disclaimer
	result.Notes = append(result.Notes,
		fmt.Sprintf("金额单位是亿%s，收益率和增长率单位是 %%，利差单位是百分点；收益率用最近一个年报的现金和 trade_date 的市值，反向 DCF 用近 3 个年报平均", currencyLabel(r.Currency)),
		"维持性资本支出不公开披露，以折旧摊销近似（不超过实际资本支出），所有者收益是估计值")
	for _, note := range []string{d.Warning, yieldsNote(r.Yields)} {
		if note != "" {
			result.Notes = append(result.Notes, note)
		}
	}
	result.Notes = append(result.Notes, "反向 DCF 是让每股价值等于收盘价时的未来 5 年增长率，对折现率和永续增长率高度敏感，只说明价格里隐含的假设，不是增长预测")
	return result
}

// ownerEarningsYears 是返回的年报个数，和 DCF 现金基数取平均的年数一致。
const ownerEarningsYears = 3

// average3 是近 3 年的平均，不足 3 年或有缺失时为 nil，和 DCF 的现金基数一致。
func average3(values []*float64) *float64 {
	if len(values) < 3 {
		return nil
	}
	sum := 0.0
	for _, v := range values[:3] {
		if v == nil {
			return nil
		}
		sum += *v
	}
	return ptrTo(sum / 3)
}

// yieldsSummary 是盈利收益率、所有者收益率、FCF 收益率与 10 年期国债收益率的对照，收益率单位 %，利差单位百分点，金额单位亿。
type yieldsSummary struct {
	Supported         bool     `json:"supported"`
	CashYear          string   `json:"cash_year"`
	PE                *float64 `json:"pe"`
	EarningsYield     *float64 `json:"earnings_yield"`
	EarningsYieldNote string   `json:"earnings_yield_note,omitempty"`
	OwnerEarnings     *float64 `json:"owner_earnings"`
	OwnerYield        *float64 `json:"owner_yield"`
	OwnerYieldNote    string   `json:"owner_yield_note,omitempty"`
	FCF               *float64 `json:"fcf"`
	FCFYield          *float64 `json:"fcf_yield"`
	FCFYieldNote      string   `json:"fcf_yield_note,omitempty"`
	TreasuryRate      *float64 `json:"treasury_rate"`
	TreasuryDate      string   `json:"treasury_date,omitempty"`
	TreasurySource    string   `json:"treasury_source,omitempty"`
	TreasuryNote      string   `json:"treasury_note,omitempty"`
	EarningsSpread    *float64 `json:"earnings_spread"`
	OwnerSpread       *float64 `json:"owner_spread"`
	FCFSpread         *float64 `json:"fcf_spread"`
}

func summarizeYields(y *valuation.Yields) *yieldsSummary {
	if y == nil || !y.Supported {
		return nil
	}
	s := &yieldsSummary{
		Supported: true, CashYear: y.CashYear, PE: rounded(y.PE, 2),
		EarningsYield: rounded(y.EarningsYield, 2), EarningsYieldNote: y.EarningsYieldNote,
		OwnerEarnings: yi(y.OwnerEarnings), OwnerYield: rounded(y.OwnerYield, 2), OwnerYieldNote: y.OwnerYieldNote,
		FCF: yi(y.FCF), FCFYield: rounded(y.FCFYield, 2), FCFYieldNote: y.FCFYieldNote, TreasuryNote: y.TreasuryNote,
		EarningsSpread: rounded(y.EarningsSpread, 2), OwnerSpread: rounded(y.OwnerSpread, 2), FCFSpread: rounded(y.FCFSpread, 2),
	}
	if t := y.Treasury; t != nil {
		s.TreasuryRate, s.TreasuryDate, s.TreasurySource = rounded(&t.Rate, 4), t.Date, t.Source
	}
	return s
}

// yieldsNote 是收益率对照的整体说明：不支持的市场（港股）的原因，或金融行业的口径提示。
func yieldsNote(y *valuation.Yields) string {
	if y == nil {
		return ""
	}
	if !y.Supported {
		return y.Note
	}
	return y.Warning
}
