package aitool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
)

const valuationSchema = `{
  "type": "object",
  "properties": {
    "code": {
      "type": "string",
      "description": "一只 A 股、港股或美股的代码或名称，最好用 search_security 返回的 ex_code，如 SH600519、HK00700、$AAPL。不支持基金、指数和外国公司的美股 ADS",
      "minLength": 1
    },
    "growth": {
      "type": "number",
      "description": "DCF 前 5 年的增长率，单位 %，-50 到 100。不传时用近 5 年归母净利润复合增长率"
    },
    "wacc": {
      "type": "number",
      "description": "DCF 固定折现率，单位 %，1 到 50，默认 8。wacc_source 为 treasury 时只在取不到国债收益率时作为回退值，但传了仍须在 1 到 50 之间（否则是参数错误），不需要回退值时不要传"
    },
    "wacc_source": {
      "type": "string",
      "enum": ["fixed", "treasury"],
      "description": "DCF 折现率来源：fixed 用 wacc（默认），treasury 用当前 10 年期国债收益率（A 股中债，美股美国财政部），港股不支持"
    },
    "dcf_base": {
      "type": "string",
      "enum": ["owner", "fcf", "profit"],
      "description": "DCF 现金基数：owner 所有者收益 = 归母净利润 + 折旧摊销 − 维持性资本支出（默认，维持性资本支出以折旧摊销近似、不超过实际资本支出）；fcf 自由现金流 = 经营活动现金流 − 资本支出；profit = TTM 归母净利润 × 70%。owner、fcf 用近 3 个年报平均，港股暂只支持 profit，未传时自动回退为 profit"
    },
    "terminal_growth": {
      "type": "number",
      "description": "DCF 永续增长率，单位 %，-5 到 20，默认 3；须比折现率至少低 1 个百分点。wacc_source 为 treasury 且未传时，若国债收益率低于 4%，会自动下调至不高于国债收益率 − 1 个百分点"
    },
    "margin_of_safety": {
      "type": "number",
      "description": "DCF 安全边际，单位 %，0 到 90，默认 20"
    }
  },
  "required": ["code"],
  "additionalProperties": false
}`

// ValuationTool 返回 get_valuation：A 股、港股和美股的估值倍数、历史分位、行业对比、股息率、DCF 和规则汇总。
func ValuationTool() Tool {
	return Tool{
		Name: "get_valuation",
		Description: "查询一只 A 股、港股或美股的估值：PE、PB、PS（港股不含 PS）的当前值和历史分位，股息率，PEG，格雷厄姆数，同行业对比（仅 A 股），" +
			"DCF 每股价值，以及按规则得出的 signals 和 assessment（偏低、中性、偏高区间）。港股金融机构（银行、保险）只给 PB 和股息率，不做 DCF；美元列报、US GAAP 和亏损港股暂不做 DCF。所有数值都由 sec 按固定规则机械计算，" +
			"回答时要保留 notes 里的口径说明和 disclaimer，不能把 assessment 或 DCF 结果说成买卖建议或目标价。" +
			"DCF 默认以所有者收益为现金基数，并给出反向 DCF 隐含的 5 年增长率。可以传 dcf_base、growth、wacc、wacc_source 等参数看 DCF 在不同假设下的结果。不支持基金、指数和外国公司的美股 ADS。",
		InputSchema: json.RawMessage(valuationSchema),
		Call:        callValuation,
	}
}

type valuationInput struct {
	Code           string   `json:"code"`
	Growth         *float64 `json:"growth"`
	WACC           *float64 `json:"wacc"`
	WACCSource     string   `json:"wacc_source"`
	DCFBase        string   `json:"dcf_base"`
	TerminalGrowth *float64 `json:"terminal_growth"`
	MarginOfSafety *float64 `json:"margin_of_safety"`
}

// multipleSummary 是一种估值倍数的当前值和历史分布，不含逐日序列。
type multipleSummary struct {
	Current    *float64 `json:"current"` // 倍数 ≤ 0（亏损、净资产为负）或缺失时为 null，原值见 raw
	Raw        *float64 `json:"raw"`
	Percentile *float64 `json:"percentile"` // 历史上不高于当前值的交易日占比，单位 %；样本不足或当前值为 null 时为 null
	Since      string   `json:"since,omitempty"`
	Samples    int      `json:"samples"`
	Min        *float64 `json:"min"` // 样本不足时 min、median、max 也是 null
	Median     *float64 `json:"median"`
	Max        *float64 `json:"max"`
}

type growthSummary struct {
	Rate     *float64 `json:"rate"` // 归母净利润复合增长率，单位 %
	FromYear string   `json:"from_year"`
	ToYear   string   `json:"to_year"`
}

type pendingDividend struct {
	Report   string   `json:"report"`
	Progress string   `json:"progress"`
	PerShare *float64 `json:"per_share"`
	ExDate   string   `json:"ex_date"`
}

type dividendSummary struct {
	Yield            *float64          `json:"yield"`     // 最近完整财年的税前每股现金分红 ÷ 收盘价，单位 %
	PerShare         float64           `json:"per_share"` // 最近完整财年的每股现金分红，按当前股本
	FiscalYear       string            `json:"fiscal_year"`
	Average5Y        *float64          `json:"average_5y"` // 近 5 个完整财年平均分红对应的股息率，单位 %
	ConsecutiveYears int               `json:"consecutive_years"`
	YieldPercentile  *float64          `json:"yield_percentile"` // 当前股息率在有分红的交易日里的分位，单位 %
	Pending          []pendingDividend `json:"pending"`          // 还没有除息、不计入股息率的分红
}

// peerSummary 是一个倍数在同行业的位置。Short 时样本不足，不计算中位数、排名和溢价。
type peerSummary struct {
	Median     *float64 `json:"median"`
	Rank       *int     `json:"rank"`     // 从低到高，1 是最低
	Samples    int      `json:"samples"`  // 参与比较的公司数，包含自身
	Excluded   int      `json:"excluded"` // 倍数 ≤ 0（亏损、净资产为负）或缺失、没有参与比较的公司数
	Short      bool     `json:"short"`
	Percentile *float64 `json:"percentile"`
	Premium    *float64 `json:"premium"` // 相对行业中位数，单位 %
}

type peersSummary struct {
	Board string      `json:"board"`
	Date  string      `json:"date"`
	PE    peerSummary `json:"pe"`
	PB    peerSummary `json:"pb"`
	PS    peerSummary `json:"ps"`
}

type dcfSummary struct {
	Applicable           bool     `json:"applicable"`
	Base                 string   `json:"base"`        // 现金基数口径：owner、fcf、profit
	BaseLabel            string   `json:"base_label"`  // 口径的计算方法
	BasePeriod           string   `json:"base_period"` // 现金基数所属期间
	BaseCash             *float64 `json:"base_cash"`   // 现金基数，单位亿
	Growth               *float64 `json:"growth"`      // 实际使用的增长率，单位 %
	GrowthSource         string   `json:"growth_source"`
	WACC                 float64  `json:"wacc"` // 实际使用的折现率，单位 %
	WACCSource           string   `json:"wacc_source"`
	TreasuryDate         string   `json:"treasury_date,omitempty"` // 按国债收益率折现时收益率的日期
	TerminalGrowth       float64  `json:"terminal_growth"`
	TerminalGrowthSource string   `json:"terminal_growth_source,omitempty"`
	MarginOfSafety       float64  `json:"margin_of_safety"`
	PerShare             *float64 `json:"per_share"`      // 每股价值
	FairPrice            *float64 `json:"fair_price"`     // 扣除安全边际后的每股价值
	Upside               *float64 `json:"upside"`         // fair_price 相对收盘价，单位 %
	TerminalShare        *float64 `json:"terminal_share"` // 终值现值占比，单位 %
	ImpliedGrowth        *float64 `json:"implied_growth"` // 反向 DCF：每股价值等于收盘价的 5 年增长率，单位 %；无解时为 null，原因见 implied_growth_note
	ImpliedNote          string   `json:"implied_growth_note,omitempty"`
}

type valuationData struct {
	ExCode       string             `json:"ex_code"`
	Name         string             `json:"name"`
	Industry     string             `json:"industry"`
	Currency     string             `json:"currency"`
	TradeDate    string             `json:"trade_date"`
	Price        float64            `json:"price"`      // 收盘价，不复权
	MarketCap    float64            `json:"market_cap"` // 单位：亿
	PE           multipleSummary    `json:"pe"`         // TTM
	PB           multipleSummary    `json:"pb"`         // 最近一期
	PS           multipleSummary    `json:"ps"`         // TTM
	EPS          *float64           `json:"eps"`
	BVPS         *float64           `json:"bvps"`
	ROE          *float64           `json:"roe"`
	ROEYear      string             `json:"roe_year"`
	ProfitTTM    *float64           `json:"profit_ttm"`  // 单位：亿
	RevenueTTM   *float64           `json:"revenue_ttm"` // 单位：亿
	Growth       growthSummary      `json:"growth"`
	PEG          *float64           `json:"peg"`
	Graham       *float64           `json:"graham"`
	GrahamMargin *float64           `json:"graham_margin"` // 格雷厄姆数相对收盘价，单位 %
	Dividends    *dividendSummary   `json:"dividends"`     // 不可用时为 null，原因见 notes
	Peers        *peersSummary      `json:"peers"`         // 不可用时为 null，原因见 notes
	DCF          dcfSummary         `json:"dcf"`
	Yields       *yieldsSummary     `json:"yields"` // 不可用时为 null
	Signals      []valuation.Signal `json:"signals"`
	Assessment   string             `json:"assessment"`
}

// analyzeA、analyzeHK 和 analyzeUS 计算估值，测试时替换。
var (
	analyzeA  = valuation.Analyze
	analyzeHK = valuation.AnalyzeHK
	analyzeUS = func(ctx context.Context, exCode string, params valuation.DCFParams) (*valuation.Result, error) {
		client := secClient(ctx)
		return valuation.AnalyzeUS(ctx, client, exCode, params, secFacts.Loader(client))
	}
)

func callValuation(ctx context.Context, input json.RawMessage) (*Result, error) {
	var in valuationInput
	if err := Decode(input, &in); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, Inputf("code 不能为空，请给出一只 A 股或美股的代码或名称")
	}
	params, err := dcfParams(in.Growth, in.WACC, in.WACCSource, in.DCFBase, in.TerminalGrowth, in.MarginOfSafety)
	if err != nil {
		return nil, err
	}
	sec, r, err := analyzeValuation(ctx, code, params, true)
	if err != nil {
		return nil, err
	}
	return ValuationResult(sec, r), nil
}

// dcfParams 按工具参数组装 DCF 参数并校验，没传的用默认值。
func dcfParams(growth, wacc *float64, waccSource, base string, terminalGrowth, marginOfSafety *float64) (valuation.DCFParams, error) {
	params := valuation.DefaultDCFParams()
	params.Growth = growth
	if wacc != nil {
		params.WACC = *wacc
	}
	if waccSource != "" {
		params.WACCMode = waccSource
	}
	if base != "" {
		params.Base = base
		params.BaseExplicit = true
	}
	if terminalGrowth != nil {
		params.TerminalGrowth = *terminalGrowth
		params.TerminalGrowthExplicit = true
	}
	if marginOfSafety != nil {
		params.MarginOfSafety = *marginOfSafety
	}
	if err := params.Validate(); err != nil {
		return params, Inputf("DCF 参数不合法：%v", err)
	}
	return params, nil
}

// analyzeValuation 解析代码并计算估值，get_valuation 和 get_owner_earnings 共用。allowHK 为 false 时港股返回参数错误。
func analyzeValuation(ctx context.Context, code string, params valuation.DCFParams, allowHK bool) (*sina.BasicSecurity, *valuation.Result, error) {
	secs, err := sina.Resolve(ctx, code)
	if err != nil {
		return nil, nil, fmt.Errorf("搜索证券失败：%w", err)
	}
	if len(secs) == 0 {
		return nil, nil, Inputf("没有找到证券 %s，请检查代码，或先用 search_security 搜索", code)
	}
	// 和 sec valuation 一样：纯数字代码依次试所有沪深北结果（000001 是上证指数也是平安银行），其他只试第一条。
	var noData error
	for _, sec := range valuation.Candidates(secs, code) {
		var r *valuation.Result
		if strings.HasPrefix(sec.ExCode, "$") {
			r, err = analyzeUS(ctx, sec.ExCode, params)
		} else if types.IsHCode(sec.ExCode) {
			if !allowHK {
				return nil, nil, Inputf("%s：港股暂不支持所有者收益和收益率对照（缺少折旧摊销和资本支出口径），可以用 get_valuation 查看估值", securityLabel(sec.ExCode, sec.Name))
			}
			r, err = analyzeHK(ctx, sec.ExCode, params)
		} else {
			r, err = analyzeA(ctx, sec.ExCode, params)
		}
		switch {
		case errors.Is(err, utils.ErrPanic):
			return nil, nil, fmt.Errorf("估值计算失败：%w", err)
		// 美股读取申报封面超时时，错误同时包着 ErrNoData（ErrStaleShares）和 ctx 的错误，要先当作超时，让模型重试而不是换代码。
		case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
			return nil, nil, fmt.Errorf("估值计算超时或被取消：%w", err)
		case errors.Is(err, valuation.ErrNoData):
			if noData == nil {
				noData = Inputf("%s：%v", securityLabel(sec.ExCode, sec.Name), err)
			}
			continue
		case errors.Is(err, valuation.ErrForeign):
			return nil, nil, Inputf("%s：%v", securityLabel(sec.ExCode, sec.Name), err)
		case err != nil:
			return nil, nil, fmt.Errorf("估值计算失败：%w", err)
		}
		return sec, r, nil
	}
	if noData == nil {
		noData = Inputf("没有找到可以估值的证券 %s，请检查代码，或先用 search_security 搜索", code)
	}
	return nil, nil, noData
}

// ValuationResult 把完整估值精简成给模型的结果：去掉逐日序列、历史情景价格、年报明细和同行业逐家数据。
// sec valuation --explain 用它复用已经算好的估值，不再请求一次。
func ValuationResult(sec *sina.BasicSecurity, r *valuation.Result) *Result {
	data := &valuationData{
		ExCode: sec.ExCode, Name: sec.Name, Industry: r.Industry, Currency: r.Currency, TradeDate: r.TradeDate,
		Price: r.Price, MarketCap: round(r.MarketCap/1e8, 2),
		PE: summarizeMultiple(r.PE), PB: summarizeMultiple(r.PB), PS: summarizeMultiple(r.PS),
		EPS: rounded(r.EPS, 4), BVPS: rounded(r.BVPS, 4), ROE: rounded(r.ROE, 2), ROEYear: r.ROEYear,
		ProfitTTM: yi(r.ProfitTTM), RevenueTTM: yi(r.RevenueTTM),
		Growth: growthSummary{Rate: rounded(r.Growth.Rate, 2), FromYear: r.Growth.FromYear, ToYear: r.Growth.ToYear},
		PEG:    rounded(r.PEG, 2), Graham: rounded(r.Graham, 2), GrahamMargin: rounded(r.GrahamMargin, 2),
		Dividends: summarizeDividends(r.Dividends), Peers: summarizePeers(r.Peers),
		DCF: dcfSummary{
			Applicable: r.DCF.Applicable, Base: r.DCF.Params.Base, BaseLabel: r.DCF.BaseLabel, BasePeriod: r.DCF.BasePeriod, BaseCash: yi(r.DCF.BaseCash),
			Growth: rounded(r.DCF.Params.Growth, 2), GrowthSource: r.DCF.GrowthSource,
			WACC: round(r.DCF.Params.WACC, 4), WACCSource: r.DCF.WACCSource, TerminalGrowth: r.DCF.Params.TerminalGrowth, TerminalGrowthSource: r.DCF.TerminalGrowthSource, MarginOfSafety: r.DCF.Params.MarginOfSafety,
			PerShare: rounded(r.DCF.PerShare, 2), FairPrice: rounded(r.DCF.FairPrice, 2), Upside: rounded(r.DCF.Upside, 2),
			TerminalShare: rounded(r.DCF.TerminalShare, 2), ImpliedGrowth: rounded(r.DCF.ImpliedGrowth, 2), ImpliedNote: r.DCF.ImpliedGrowthNote,
		},
		Signals: r.Signals, Assessment: r.Assessment, Yields: summarizeYields(r.Yields),
	}
	// 和其他工具一样用新浪的名称；新浪搜索失败、按代码返回时用估值数据里的名称。
	if data.Name == "" {
		data.Name = r.Name
	}
	if data.Signals == nil {
		data.Signals = []valuation.Signal{}
	}

	source := "东方财富估值与业绩报表"
	if r.Currency == "USD" {
		source = "SEC EDGAR XBRL 与新浪美股日线"
	} else if r.Currency == "HKD" {
		source = "东方财富港股 F10、不复权日线与公开汇率"
	}
	if r.DCF.Treasury != nil {
		data.DCF.TreasuryDate = r.DCF.Treasury.Date
	}
	result := NewResult("get_valuation", source, data)
	result.AsOf = r.TradeDate
	result.Disclaimer = r.Disclaimer
	result.Notes = append(result.Notes, fmt.Sprintf("金额单位是亿%s，比率和分位单位是 %%；PE、PS 用最近四个季度（TTM），PB 用最近一期净资产", currencyLabel(r.Currency)))
	for _, note := range []string{r.SharesNote, r.DividendsNote, r.PeersNote, r.Growth.Note, r.DCF.Note, r.DCF.Warning, yieldsNote(r.Yields)} {
		if note != "" {
			result.Notes = append(result.Notes, note)
		}
	}
	if r.DCF.TerminalGrowthSource != "" {
		result.Notes = append(result.Notes, "永续增长率："+r.DCF.TerminalGrowthSource)
	}
	for _, m := range []struct {
		name string
		m    valuation.Multiple
	}{{"PE", r.PE}, {"PB", r.PB}, {"PS", r.PS}} {
		if h := m.m.History; h != nil && h.Short {
			result.Notes = append(result.Notes, fmt.Sprintf("%s 历史样本只有 %d 个交易日，不计算分位和历史区间", m.name, h.Samples))
		}
	}
	// 美股分红来自 SEC，不和新浪核对。
	if r.Dividends != nil && r.Currency == "CNY" && !r.Dividends.MismatchChecked {
		result.Notes = append(result.Notes, "未能和新浪的分红记录核对，东方财富可能缺少特别分红，股息率可能偏低")
	}
	if r.Dividends != nil && len(r.Dividends.Mismatches) > 0 {
		result.Notes = append(result.Notes, fmt.Sprintf("近 5 年有 %d 次分红和新浪的记录不一致（东方财富缺记录或金额不同），股息率可能偏低", len(r.Dividends.Mismatches)))
	}
	if r.DCF.Applicable {
		result.Notes = append(result.Notes, "DCF 对增长率和折现率高度敏感，per_share 和 fair_price 是按所列参数机械计算的情景值，不是目标价")
	}
	return result
}

func summarizeMultiple(m valuation.Multiple) multipleSummary {
	s := multipleSummary{Current: rounded(m.Current, 2), Raw: rounded(m.Raw, 2)}
	if h := m.History; h != nil {
		s.Since, s.Samples = h.Since, h.Samples
		// 样本不足（不到一年）时和 sec valuation 一样不给区间，免得拿几个月的数据判断高低。
		if !h.Short {
			s.Min, s.Median, s.Max = rounded(&h.Min, 2), rounded(&h.Median, 2), rounded(&h.Max, 2)
			s.Percentile = rounded(h.Percentile, 2)
		}
	}
	return s
}

func summarizeDividends(d *valuation.Dividends) *dividendSummary {
	if d == nil {
		return nil
	}
	s := &dividendSummary{
		Yield: rounded(d.Yield, 2), PerShare: round(d.PerShare, 4), FiscalYear: d.FiscalYear, Average5Y: rounded(d.Average5Y, 2),
		ConsecutiveYears: d.ConsecutiveYears, Pending: []pendingDividend{},
	}
	if d.History != nil {
		s.YieldPercentile = rounded(d.History.Percentile, 2)
	}
	for _, p := range d.Pending {
		s.Pending = append(s.Pending, pendingDividend{Report: p.Report, Progress: p.Progress, PerShare: rounded(p.PerShare, 4), ExDate: p.ExDate})
	}
	return s
}

func summarizePeers(p *valuation.Peers) *peersSummary {
	if p == nil {
		return nil
	}
	peer := func(m valuation.PeerMetric) peerSummary {
		return peerSummary{
			Median: rounded(m.Median, 2), Rank: m.Rank, Samples: m.Samples, Excluded: m.Excluded, Short: m.Short,
			Percentile: rounded(m.Percentile, 2), Premium: rounded(m.Premium, 2),
		}
	}
	return &peersSummary{Board: p.Board, Date: p.Date, PE: peer(p.PE), PB: peer(p.PB), PS: peer(p.PS)}
}
