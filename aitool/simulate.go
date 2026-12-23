package aitool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/holding"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
)

// simulateMaxYears 是 simulate_holding 返回的最多年份，更早的年份只计入 summary。
const simulateMaxYears = 20

const simulateSchema = `{
  "type": "object",
  "properties": {
    "code": {
      "type": "string",
      "description": "一只证券的代码或名称，最好用 search_security 返回的 ex_code，如 SH600036、SH510300、$AAPL、HK00700。支持沪深 A 股个股、沪深 ETF/LOF、美股个股和港股，不支持指数、北交所和场外基金",
      "minLength": 1
    },
    "date": {
      "type": "string",
      "description": "买入日 YYYY-MM-DD；不是交易日或停牌时顺延到下一个能成交的交易日"
    },
    "end": {
      "type": "string",
      "description": "结束日 YYYY-MM-DD，默认今天（最新交易日）"
    },
    "shares": {
      "type": "integer",
      "minimum": 0,
      "description": "买入股数（份数），须为整手：沪深 100 股/份，美股 1 股，港股按每手股数。shares 和 cash 至少给一个"
    },
    "cash": {
      "type": "number",
      "minimum": 0,
      "description": "投入现金（证券计价币种）。只给 cash 时按整手买到最多，零头留作现金；和 shares 一起给时买 shares 股，cash 是总投入，差额留作现金"
    },
    "price": {
      "type": "number",
      "minimum": 0,
      "description": "实际成交价，默认买入日收盘价"
    },
    "reinvest": {
      "type": "boolean",
      "description": "现金分红到账当天按收盘价整手再投入，默认 false（分红留作现金）"
    },
    "tax": {
      "type": "string",
      "description": "红利税：none（默认，税前）、cn（A 股差别化红利税，只用于沪深 A 股个股，假设在结束日卖出）或 0 到 1 之间的固定税率，如 0.1（美股 10%）、0.2（港股通 20%）"
    }
  },
  "required": ["code", "date"],
  "additionalProperties": false
}`

// SimulateHoldingTool 返回 simulate_holding：某天买入一只证券后一直持有到结束日的总资产、分红和股数变化。
func SimulateHoldingTool() Tool {
	return Tool{
		Name: "simulate_holding",
		Description: "模拟投资（持有模拟）：在 date 买入一只沪深 A 股个股、沪深 ETF/LOF、美股个股或港股（给股数 shares 或投入现金 cash），之后什么都不做，一直持有到 end，" +
			"按不复权日线加逐笔权益事件（现金分红、送股、转增、拆合股）记账，返回汇总（总投入、期末资产、总收益、年化、最大回撤、累计分红、持仓市值变化、期初到期末的股数、成本股息率、期末卖出净额）、" +
			"逐年明细（年初年末资产、年收益率、当年分红、送转股数、年末股数和收盘价）和数据核对提示。不返回每日曲线和逐笔流水。" +
			"用于回答「某年买了 x 股/投入 z 元，现在值多少、分红拿了多少、股数变成多少」；金额是证券本身的计价币种，不换算汇率。回答时保留 notes 里的口径和 warnings，不能说成买卖建议。",
		InputSchema: json.RawMessage(simulateSchema),
		Call:        callSimulateHolding,
	}
}

type simulateInput struct {
	Code     string  `json:"code"`
	Date     string  `json:"date"`
	End      string  `json:"end"`
	Shares   int64   `json:"shares"`
	Cash     float64 `json:"cash"`
	Price    float64 `json:"price"`
	Reinvest bool    `json:"reinvest"`
	Tax      string  `json:"tax"`
}

// simulateData 是 simulate_holding 的输出：只有汇总、逐年明细和提示，不含每日曲线和流水，控制 token。
type simulateData struct {
	ExCode   string               `json:"ex_code"`
	Name     string               `json:"name"`
	Currency string               `json:"currency"` // CNY、USD 或 HKD，不换算汇率
	Order    backtest.Order       `json:"order"`
	Lot      int64                `json:"lot"` // 一手的股数（份数）
	Reinvest bool                 `json:"reinvest"`
	Summary  backtest.HoldSummary `json:"summary"`
	// Years 按年份升序，最多 20 年；更早的年份见 notes。
	Years []backtest.HoldYear `json:"years"`
	// Reference 是同区间等比前复权的买入持有收益（收盘买入、相当于分红再投入、无费用和取整），取不到时为 null。
	Reference *backtest.Performance `json:"reference"`
	Warnings  []string              `json:"warnings"`
}

// 测试替换上游。
var (
	simulateHolding = holding.Simulate
	resolveSimulate = sina.Resolve
)

func callSimulateHolding(ctx context.Context, input json.RawMessage) (*Result, error) {
	var in simulateInput
	if err := Decode(input, &in); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, Inputf("code 不能为空，请给出一只证券的代码或名称")
	}
	order, end, tax, err := simulateOrder(in)
	if err != nil {
		return nil, err
	}
	// 能在本地判断的错误（整手先按 1 股检查）在联网之前报。
	if err := backtest.ValidateHold(order, backtest.HoldOptions{Fees: backtest.DefaultConfig(), Tax: tax, Lot: 1}); err != nil {
		return nil, Inputf("%v", err)
	}

	secs, err := resolveSimulate(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("搜索证券失败：%w", err)
	}
	raw := strings.ToUpper(code)
	var sec *sina.BasicSecurity
	switch {
	case len(secs) > 0 && secs[0] != nil:
		sec = holding.PickSecurity(code, secs)
	case holding.IsCNFund(raw):
		// 新浪搜索不索引 SH510300 这类带交易所前缀的场内基金代码。
		sec = &sina.BasicSecurity{Code: raw[2:], ExCode: raw, SecurityType: types.SecurityTypeFund}
	default:
		return nil, Inputf("没有找到证券 %s，请检查代码，或先用 search_security 搜索", code)
	}
	if sec.SecurityType == types.SecurityTypeIndex {
		return nil, Inputf("模拟投资不支持指数 %s", strings.ToUpper(sec.ExCode))
	}
	exCode := strings.ToUpper(sec.ExCode)
	kind, err := holding.Classify(exCode)
	if err != nil {
		return nil, Inputf("%v", err)
	}
	fees := backtest.DefaultConfig()
	opts := backtest.HoldOptions{
		Fees:     backtest.Config{Commission: fees.Commission, MinCommission: fees.MinCommission, StampTax: holding.DefaultStampTax(kind)},
		Reinvest: in.Reinvest,
		Tax:      tax,
	}
	r, err := simulateHolding(ctx, exCode, order, end, opts)
	if err != nil {
		var loadErr *holding.LoadError
		if errors.As(err, &loadErr) {
			return nil, fmt.Errorf("模拟投资取数失败：%w", err)
		}
		// 其余是区间、整手、现金不足等参数问题，错误文字本身就是说明。
		return nil, Inputf("%v", err)
	}

	data := &simulateData{
		ExCode: exCode, Name: sec.Name, Currency: holding.Currency(exCode), Order: r.Order, Lot: r.Options.Lot, Reinvest: r.Options.Reinvest,
		Summary: r.Summary, Years: r.Years, Reference: r.Reference, Warnings: r.Warnings,
	}
	if data.Warnings == nil {
		data.Warnings = []string{}
	}
	roundSimulate(data)
	result := NewResult("simulate_holding", simulateSource(kind), data)
	result.AsOf = r.Summary.End
	result.Disclaimer = "模拟按公开的分红送转记录机械计算，不构成投资建议"
	if len(data.Years) > simulateMaxYears {
		dropped := len(data.Years) - simulateMaxYears
		result.Notes = append(result.Notes, fmt.Sprintf("持有 %d 个自然年，years 只列最近 %d 年（从 %s 年起），summary 按全部区间计算", len(data.Years), simulateMaxYears, data.Years[dropped].Year))
		data.Years = data.Years[dropped:]
	}
	result.Notes = append(result.Notes, simulateNotes(kind, data)...)
	return result, nil
}

// roundSimulate 把收益率、回撤和成本股息率保留 2 位小数，和其他工具的比率一致；不改动引擎的结果。
func roundSimulate(data *simulateData) {
	roundPerf := func(p *backtest.Performance) {
		p.TotalReturn = round(p.TotalReturn, 2)
		p.MaxDrawdown = round(p.MaxDrawdown, 2)
		if p.Annualized != nil {
			v := round(*p.Annualized, 2)
			p.Annualized = &v
		}
	}
	roundPerf(&data.Summary.Performance)
	data.Summary.YieldOnCost = round(data.Summary.YieldOnCost, 2)
	if data.Reference != nil {
		ref := *data.Reference
		roundPerf(&ref)
		data.Reference = &ref
	}
	years := make([]backtest.HoldYear, len(data.Years))
	for i, y := range data.Years {
		y.Return = round(y.Return, 2)
		years[i] = y
	}
	data.Years = years
}

// simulateOrder 检查日期、数量和税制，返回买入、结束日（可能为空）和规范化的税制。
func simulateOrder(in simulateInput) (backtest.Order, string, string, error) {
	order := backtest.Order{Shares: in.Shares, Cash: in.Cash, Price: in.Price}
	date := strings.TrimSpace(in.Date)
	if date == "" {
		return order, "", "", Inputf("date 不能为空，请给出买入日 YYYY-MM-DD")
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return order, "", "", Inputf("date 的格式应为 YYYY-MM-DD，如 2015-06-01")
	}
	order.Date = date
	end := strings.TrimSpace(in.End)
	if end != "" {
		if _, err := time.Parse(time.DateOnly, end); err != nil {
			return order, "", "", Inputf("end 的格式应为 YYYY-MM-DD，如 2025-12-31")
		}
		if end < date {
			return order, "", "", Inputf("end（%s）不能早于 date（%s）", end, date)
		}
	}
	if math.IsInf(in.Cash, 0) || math.IsInf(in.Price, 0) {
		return order, "", "", Inputf("cash 和 price 须为有限的数字")
	}
	if in.Shares == 0 && in.Cash == 0 {
		return order, "", "", Inputf("shares 和 cash 至少给一个")
	}
	tax, _, err := backtest.ParseTax(in.Tax)
	if err != nil {
		return order, "", "", Inputf("%v", err)
	}
	return order, end, tax, nil
}

func simulateSource(kind holding.MarketKind) string {
	switch kind {
	case holding.MarketCNStock:
		return "东方财富不复权日线与分红送转、新浪分红与复权因子"
	case holding.MarketHKStock:
		return "东方财富不复权日线与港股分红派息、新浪港股复权因子与每手股数"
	}
	return "东方财富不复权日线、新浪差价复权因子"
}

// simulateNotes 是口径说明：记账方式、分红处理、税制、币种和费用。
func simulateNotes(kind holding.MarketKind, data *simulateData) []string {
	s := data.Summary
	events := "逐笔分红送转（东方财富为主、新浪补充，新浪复权因子核对）"
	switch kind {
	case holding.MarketHKStock:
		events = "东方财富港股分红派息（按折合港币计入，以股代息按现金计算，实物分派和红利认股权证不计入），送股和拆合股按新浪复权因子补上"
	case holding.MarketCNFund, holding.MarketUSStock:
		events = "新浪差价复权因子反推的现金分红和拆合股（份额折算），同日按先分红后拆股处理"
	}
	dividend := "现金分红留作现金"
	if data.Reinvest {
		dividend = "现金分红到账当天按收盘价整手再投入"
	}
	notes := []string{
		fmt.Sprintf("口径：%s 买入后一直持有到 %s，按不复权日线加%s记账；%s；总资产 = 现金 + 持股数 × 不复权收盘价，停牌日沿用上一个收盘价", s.Begin, s.End, events, dividend),
		"总收益 = 累计现金分红（税前，dividends） + 持仓市值变化（price_gain） − 费用（fees） − 红利税（tax_paid）；收益率、年化、回撤、成本股息率的单位是 %，回撤是非负数；annualized 在区间不足 30 天时为 null",
	}
	if s.TaxNote != "" {
		notes = append(notes, "税制："+s.TaxNote)
	} else {
		notes = append(notes, "税制：税前，没有扣红利税")
	}
	currency := map[string]string{"CNY": "人民币元", "USD": "美元", "HKD": "港币"}[data.Currency]
	notes = append(notes, fmt.Sprintf("币种：金额单位是%s（%s），不换算汇率；一手 %d 股（份）", currency, data.Currency, data.Lot))
	fee := fmt.Sprintf("费用：买入和再投入按佣金 0.025%%（最低 5）计，期末卖出净额（liquidation_value）另扣印花税 %s%%，期末资产不扣卖出成本", trimPercent(holding.DefaultStampTax(kind)*100))
	if kind == holding.MarketHKStock {
		fee += "；港股买卖双方各付 0.1% 印花税，买入和分红再投入的印花税以及交易征费没有计入"
	}
	notes = append(notes, fee)
	if data.Reference != nil {
		notes = append(notes, "reference 是同区间等比前复权的买入持有收益（相当于分红再投入、无费用和整手取整），无费用、再投入时持有模拟应和它接近，差距大通常是配股、实物分派等没有计入的除权，见 warnings")
	}
	return notes
}

func trimPercent(value float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", value), "0"), ".")
}
