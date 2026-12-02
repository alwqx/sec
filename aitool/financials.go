package aitool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
)

// 返回的期数：年度 5 期，单季 8 期。financials 包多给的几期只用来算同比。
const (
	annualFinancials  = 5
	quarterFinancials = 8
	halfFinancials    = 6
)

const financialsSchema = `{
  "type": "object",
  "properties": {
    "code": {
      "type": "string",
      "description": "一只 A 股、港股或美股的代码或名称，最好用 search_security 返回的 ex_code，如 SH600519、HK00700、$AAPL。不支持基金和指数",
      "minLength": 1
    },
    "period": {
      "type": "string",
      "enum": ["annual", "quarter", "halfyear"],
      "description": "annual 是最近 5 个年度（默认），quarter 是最近 8 个单季（港股不支持），halfyear 是最近 6 个半年（H1、H2，只用于按 IFRS 申报、在 6-K 里提交中报的美股外国公司，比如汇丰、联合利华）"
    }
  },
  "required": ["code"],
  "additionalProperties": false
}`

// FinancialsTool 返回 get_financials：A 股、港股和美股最近 5 年（A 股和美股还有 8 个单季）的关键财务项及同比。
func FinancialsTool() Tool {
	return Tool{
		Name: "get_financials",
		Description: "查询一只 A 股、港股或美股最近 5 个年度或 8 个单季（港股只有年度）的关键财务项：营业收入、归母净利润、扣非归母净利润（仅 A 股）、" +
			"毛利率、净利率、经营活动现金流、现金流与净利润之比、资产负债率，以及收入和利润的同比、毛利率的同比变化；港股另给最近十二个月（ttm）。" +
			"A 股来自东方财富，港股来自东方财富港股 F10 原币报表，美股来自 SEC EDGAR XBRL，结构相同。金额单位是亿（报表币种见 currency）。不支持基金和指数。",
		InputSchema: json.RawMessage(financialsSchema),
		Call:        callFinancials,
	}
}

type financialsInput struct {
	Code   string `json:"code"`
	Period string `json:"period"`
}

// financialPeriod 是一期的关键项。金额单位是亿，比率单位是 %；缺失或算不出时是 null，不是 0。
type financialPeriod struct {
	Date  string `json:"date"`            // 报告期末
	Label string `json:"label,omitempty"` // 美股的财年标注，如 2026、FY2026Q1；A 股按日期
	// 单季时利润表和现金流量表是单季值，资产负债表是期末值。
	Revenue            *float64 `json:"revenue"`
	RevenueYoY         *float64 `json:"revenue_yoy"`
	NetProfit          *float64 `json:"net_profit"` // 归属于母公司股东的净利润
	NetProfitYoY       *float64 `json:"net_profit_yoy"`
	DeductNetProfit    *float64 `json:"deduct_net_profit"` // 扣除非经常性损益后的归母净利润，只有 A 股
	DeductNetProfitYoY *float64 `json:"deduct_net_profit_yoy"`
	GrossMargin        *float64 `json:"gross_margin"`        // 银行、证券、保险没有
	GrossMarginChange  *float64 `json:"gross_margin_change"` // 毛利率比上年同期增减的百分点
	NetMargin          *float64 `json:"net_margin"`
	CostIncomeRatio    *float64 `json:"cost_income_ratio"` // 只有 A 股金融企业：业务及管理费 ÷ 营业收入
	OperatingCash      *float64 `json:"operating_cash"`
	CashToProfit       *float64 `json:"cash_to_profit"` // 经营活动现金流 ÷ 净利润，单位是倍；净利润 ≤ 0 时为 null
	DebtRatio          *float64 `json:"debt_ratio"`
	// Standard 是这一期的会计准则，只有拼接了转用 IFRS 之前 US GAAP 年报的美股才标注；和上年同期准则不同时同比为 null。
	Standard string `json:"standard,omitempty"`
}

type financialsData struct {
	ExCode      string            `json:"ex_code"`
	Name        string            `json:"name"`
	Period      string            `json:"period"`
	Currency    string            `json:"currency"`      // 报表币种代码，如 CNY、USD
	Unit        string            `json:"unit"`          // 金额单位，固定为「亿」
	CompanyType string            `json:"company_type"`  // general、bank、securities、insurance
	Standard    string            `json:"standard"`      // 会计准则：中国企业会计准则、US GAAP、IFRS，港股如 国际会计准则、香港会计准则
	Periods     []financialPeriod `json:"periods"`       // 从新到旧
	TTM         *financialPeriod  `json:"ttm,omitempty"` // 只有港股：最新一期不是年报时的最近十二个月，没有同比
}

// secFacts 缓存 SEC XBRL 数据：sec mcp 是长期运行的进程，模型常常先查年度再查季度，不用每次重新下载几 MB。
var secFacts = &edgar.FactsCache{}

// secClient 返回访问 SEC EDGAR 的客户端，联系邮箱来自 sec config。读取有问题时 Load 返回能读到的部分，其余用默认值。
// MCP 由 agent 启动，环境不一定完整（比如没有 HOME），用默认邮箱继续，不让配置挡住查询。
func secClient(ctx context.Context) *edgar.Client {
	cfg, err := config.Load(ctx)
	if err != nil {
		// 不一定用了默认邮箱：只有 ai 段无效时邮箱照常读取。
		slog.WarnContext(ctx, "读取配置有问题，继续查询", "error", err)
	}
	return &edgar.Client{Email: cfg.SECEmail}
}

// loadSECFacts 读取美股的 SEC XBRL 数据，测试时替换。
var loadSECFacts = func(ctx context.Context, ticker string) (edgar.Company, *edgar.Facts, error) {
	client := secClient(ctx)
	company, err := client.Lookup(ctx, ticker)
	if err != nil {
		return company, nil, err
	}
	facts, err := secFacts.Facts(ctx, client, company.CIK)
	return company, facts, err
}

func callFinancials(ctx context.Context, input json.RawMessage) (*Result, error) {
	var in financialsInput
	if err := Decode(input, &in); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, Inputf("code 不能为空，请给出一只 A 股、港股或美股的代码或名称")
	}
	var quarterly, half bool
	switch strings.ToLower(strings.TrimSpace(in.Period)) {
	case "", "annual":
	case "quarter":
		quarterly = true
	case "halfyear":
		half = true
	default:
		return nil, Inputf("period 只能是 annual、quarter 或 halfyear")
	}

	secs, err := sina.Resolve(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("搜索证券失败：%w", err)
	}
	if len(secs) == 0 {
		return nil, Inputf("没有找到证券 %s，请检查代码，或先用 search_security 搜索", code)
	}
	sec := secs[0]
	hk := types.IsHCode(sec.ExCode)
	if sec.SecurityType != types.SecurityTypeStock || !(types.IsACode(sec.ExCode) || hk || strings.HasPrefix(sec.ExCode, "$")) {
		return nil, Inputf("%s 暂不支持财报，只支持 A 股、港股和美股的公司", securityLabel(sec.ExCode, sec.Name))
	}
	if hk && quarterly {
		return nil, Inputf("港股按财年内累计披露，多数公司只有中报和年报，不提供单季数据，请用 period=annual")
	}
	if half && !strings.HasPrefix(sec.ExCode, "$") {
		return nil, Inputf("period=halfyear 只用于按 IFRS 申报、在 6-K 里提交中报的美股外国公司，%s 请用 period=annual 或 quarter", securityLabel(sec.ExCode, sec.Name))
	}

	data := &financialsData{ExCode: sec.ExCode, Name: sec.Name, Period: "annual", Unit: "亿", Periods: []financialPeriod{}}
	if quarterly {
		data.Period = "quarter"
	}
	if half {
		data.Period = "halfyear"
	}
	var analysis *financials.Analysis
	var source string
	var hkTTM *eastmoney.HKTTM
	if hk {
		source = "东方财富港股 F10"
		analysis, data.TTM, hkTTM, err = hkFinancials(ctx, strings.ToUpper(sec.ExCode)[2:], data)
		if err != nil {
			return nil, err
		}
	} else if strings.HasPrefix(sec.ExCode, "$") {
		source = "SEC EDGAR XBRL"
		company, facts, err := loadSECFacts(ctx, strings.TrimPrefix(sec.ExCode, "$"))
		switch {
		case errors.Is(err, edgar.ErrNotFound) || errors.Is(err, edgar.ErrNoXBRL):
			return nil, Inputf("SEC EDGAR 没有 %s 的财报数据，可能不向 SEC 申报", securityLabel(sec.ExCode, sec.Name))
		case err != nil:
			return nil, fmt.Errorf("SEC 财报获取失败：%w", err)
		}
		if half {
			analysis, err = financials.FromSECHalfYear(company.Ticker, facts)
		} else {
			analysis, err = financials.FromSEC(company.Ticker, facts, quarterly)
		}
		if errors.Is(err, financials.ErrNoSECData) || errors.Is(err, financials.ErrIFRSQuarterly) || errors.Is(err, financials.ErrHalfYearGAAP) || errors.Is(err, financials.ErrNoHalfYear) {
			return nil, Inputf("%s：%v", sec.ExCode, err)
		}
		if err != nil {
			return nil, fmt.Errorf("SEC 财报整理失败：%w", err)
		}
		data.Currency, data.Standard = facts.Currency, string(facts.Standard)
		// 新浪搜索失败时 Resolve 按代码返回，没有名称，用 SEC 的公司名。
		if data.Name == "" {
			data.Name = facts.Name
		}
	} else {
		source = "东方财富财务报表"
		analysis, err = financials.Analyze(ctx, sec.ExCode, quarterly)
		if errors.Is(err, financials.ErrNoData) {
			return nil, Inputf("%s 没有财务报表数据", securityLabel(sec.ExCode, sec.Name))
		}
		if err != nil {
			return nil, fmt.Errorf("财报获取失败：%w", err)
		}
		data.Currency, data.Standard = "CNY", "中国企业会计准则"
	}
	data.CompanyType = analysis.CompanyType

	limit := annualFinancials
	if quarterly {
		limit = quarterFinancials
	}
	if half {
		limit = halfFinancials
	}
	var suspect []string
	data.Periods, suspect = financialPeriods(analysis.Periods, limit)

	result := NewResult("get_financials", source, data)
	result.AsOf = data.Periods[0].Date
	if data.TTM != nil {
		result.AsOf = data.TTM.Date
	}
	result.Notes = append(result.Notes, fmt.Sprintf("金额单位是亿%s，比率单位是 %%，cash_to_profit 单位是倍", currencyLabel(data.Currency)))
	if quarterly {
		result.Notes = append(result.Notes, "单季数据：利润和现金流是该季度单季值，资产负债率是季末值；同比和上年同一季度比较")
	}
	if half {
		result.Notes = append(result.Notes, "半年数据：H1 是 6-K 中报里的上半年值，H2 是下半年值（公司没有直接申报时用全年减上半年推算），资产负债率是期末值；同比和上年同一半年比较")
	}
	result.Notes = append(result.Notes, "同比在工具里计算：上年同期缺失、为 0 或为负时同比是 null，盈亏变化请直接比较两期金额")
	if hk {
		result.Notes = append(result.Notes, hkNotes(data, hkTTM)...)
	}
	if strings.HasPrefix(sec.ExCode, "$") {
		result.Notes = append(result.Notes, "美股按公司的财年标注（label），财年不一定和自然年一致；SEC 数据没有扣非净利润")
	}
	if analysis.Transition != "" && data.Periods[len(data.Periods)-1].Standard != data.Periods[0].Standard {
		result.Notes = append(result.Notes, analysis.Transition+"：各期的 standard 是该期的会计准则，跨准则的同比为 null")
	}
	if len(suspect) > 0 {
		result.Notes = append(result.Notes, fmt.Sprintf("%s 的毛利率超过 100%%，营业收入或营业成本数据有误，这些期的营收、毛利率、净利率和以它们为基数的同比已置为 null", strings.Join(suspect, "、")))
	}
	if len(data.Periods) < limit {
		result.Notes = append(result.Notes, fmt.Sprintf("只有 %d 期数据", len(data.Periods)))
	}
	return result, nil
}

// financialPeriods 返回最近 limit 期，从新到旧，并和上年同期比较。periods 按日期升序。
// suspect 是营收数据有误（见 badRevenue）、影响了返回结果的报告期，从新到旧。
func financialPeriods(periods []financials.Period, limit int) (out []financialPeriod, suspect []string) {
	out = make([]financialPeriod, 0, limit)
	bad := map[string]bool{}
	for i := len(periods) - 1; i >= 0 && len(out) < limit; i-- {
		m := periods[i].Metrics
		item := financialPeriod{
			Date: periods[i].Date, Label: periods[i].Label,
			Revenue: yi(m.Revenue), NetProfit: yi(m.ParentNetProfit), DeductNetProfit: yi(m.DeductNetProfit),
			GrossMargin: rounded(m.GrossMargin, 2), NetMargin: rounded(m.NetMargin, 2), CostIncomeRatio: rounded(m.CostIncomeRatio, 2),
			OperatingCash: yi(m.OperatingCash), CashToProfit: rounded(m.CashToProfit, 2), DebtRatio: rounded(m.DebtRatio, 2),
			Standard: periods[i].Standard,
		}
		// 跨会计准则（比如丰田 FY2020 由 US GAAP 转为 IFRS）的同比口径不同，不计算。
		if previous := yearAgo(periods[:i], periods[i].Date); previous != nil && previous.Standard == periods[i].Standard {
			p := previous.Metrics
			item.RevenueYoY = growth(m.Revenue, p.Revenue)
			item.NetProfitYoY = growth(m.ParentNetProfit, p.ParentNetProfit)
			item.DeductNetProfitYoY = growth(m.DeductNetProfit, p.DeductNetProfit)
			if m.GrossMargin != nil && p.GrossMargin != nil {
				item.GrossMarginChange = rounded(ptrTo(*m.GrossMargin-*p.GrossMargin), 2)
			}
			if badRevenue(p) {
				item.RevenueYoY, item.GrossMarginChange = nil, nil
				bad[previous.Date] = true
			}
		}
		if badRevenue(m) {
			item.Revenue, item.RevenueYoY, item.GrossMargin, item.GrossMarginChange, item.NetMargin = nil, nil, nil, nil, nil
			bad[item.Date] = true
		}
		out = append(out, item)
	}
	for date := range bad {
		suspect = append(suspect, date)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(suspect)))
	return out, suspect
}

// badRevenue 判断营收数据是否有误：毛利率超过 100% 意味着毛利大于营收，营收或营业成本取错了科目（比如蔚来 FY2023 的营收）。
// 不按同比大小判断，营收确实可能成倍增长。
func badRevenue(m financials.Metrics) bool {
	return m.GrossMargin != nil && *m.GrossMargin > 100
}

// yearAgo 在 earlier 里找上年同期：报告期末相隔 350 到 380 天，和 edgar 判断全年的范围一致，美股财年末不固定在月底也能匹配。
// 年度和单季都是和一年前比较，单季不和上一季度比较。
func yearAgo(earlier []financials.Period, date string) *financials.Period {
	end, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return nil
	}
	for i := len(earlier) - 1; i >= 0; i-- {
		start, err := time.Parse(time.DateOnly, earlier[i].Date)
		if err != nil {
			continue
		}
		if days := end.Sub(start).Hours() / 24; days >= 350 && days <= 380 {
			return &earlier[i]
		}
	}
	return nil
}

// growth 是同比，单位 %。上年同期缺失或 ≤ 0 时百分比没有意义，返回 nil。
func growth(current, previous *float64) *float64 {
	if current == nil || previous == nil || *previous <= 0 {
		return nil
	}
	return rounded(ptrTo((*current-*previous) / *previous * 100), 2)
}

// yi 把金额换成亿，保留 4 位小数（精确到万）。
func yi(value *float64) *float64 {
	if value == nil {
		return nil
	}
	return rounded(ptrTo(*value/1e8), 4)
}

func rounded(value *float64, digits int) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	return ptrTo(round(*value, digits))
}

func ptrTo(value float64) *float64 { return &value }

// securityLabel 是报错里的证券，没有名称时（新浪搜索失败、按代码返回）只写代码。
func securityLabel(exCode, name string) string {
	if name == "" {
		return exCode
	}
	return exCode + "（" + name + "）"
}

func currencyLabel(code string) string {
	if code == "CNY" {
		return "元（人民币）"
	}
	return edgar.CurrencyName(code)
}
