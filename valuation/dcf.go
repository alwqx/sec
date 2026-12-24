package valuation

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	dcfYears           = 5
	dcfCashRatio       = 0.7
	dcfDefaultGrowth   = 5.0
	dcfDefaultTerminal = 3.0
	dcfMaxAutoGrowth   = 15.0 // 自动取值的上下限
	// dcfAverageYears 是现金基数取平均的年数，降低单年波动。
	dcfAverageYears = 3
	// 反向 DCF 求解的增长率范围，与手动输入增长率的范围一致，单位 %。
	impliedGrowthLow  = -50.0
	impliedGrowthHigh = 100.0
)

// DCF 现金基数口径。
const (
	// BaseOwner 是所有者收益：归母净利润 + 折旧摊销 − 维持性资本支出，维持性资本支出以折旧摊销近似、不超过实际资本支出。
	BaseOwner = "owner"
	// BaseFCF 是自由现金流：经营活动现金流 − 全部资本支出，最保守。
	BaseFCF = "fcf"
	// BaseProfit 是旧口径：TTM 归母净利润 × 70%，用于对照。
	BaseProfit = "profit"
)

// DCF 折现率来源。
const (
	WACCFixed    = "fixed"
	WACCTreasury = "treasury"
)

// DCFBases 是可选的现金基数口径，第一个是默认值。
var DCFBases = []string{BaseOwner, BaseFCF, BaseProfit}

// DCFParams 是 DCF 参数，比率的单位都是 %。Growth 为 nil 时自动取值，0 表示零增长。
// Base 为空时按 owner；WACCMode 为空时按 fixed。WACCMode 为 treasury 时 WACC 只在取不到国债收益率时作为回退值。
// BaseExplicit 和 TerminalGrowthExplicit 记录调用方是否显式指定了对应参数，用于在港股回退和国债折现率偏低时区分默认值与用户输入。
type DCFParams struct {
	Growth                 *float64 `json:"growth"`
	TerminalGrowth         float64  `json:"terminal_growth"`
	TerminalGrowthExplicit bool     `json:"-"`
	WACC                   float64  `json:"wacc"`
	MarginOfSafety         float64  `json:"margin_of_safety"`
	Base                   string   `json:"base"`
	BaseExplicit           bool     `json:"-"`
	WACCMode               string   `json:"wacc_mode"`
}

// DefaultDCFParams 返回默认 DCF 参数。
func DefaultDCFParams() DCFParams {
	return DCFParams{TerminalGrowth: dcfDefaultTerminal, WACC: 8, MarginOfSafety: 20, Base: BaseOwner, WACCMode: WACCFixed}
}

// CashBase 返回现金基数口径，空值按默认的 owner。
func (p DCFParams) CashBase() string {
	if p.Base == "" {
		return BaseOwner
	}
	return p.Base
}

// Treasury 判断是否按 10 年期国债收益率折现。
func (p DCFParams) Treasury() bool { return p.WACCMode == WACCTreasury }

// Validate 校验参数。按国债收益率折现时，折现率在取到收益率后由 ComputeDCF 检查。
func (p DCFParams) Validate() error {
	if !slices.Contains(DCFBases, p.CashBase()) {
		return fmt.Errorf("现金基数须为 %s 之一", strings.Join(DCFBases, "、"))
	}
	if p.WACCMode != "" && p.WACCMode != WACCFixed && p.WACCMode != WACCTreasury {
		return fmt.Errorf("折现率来源须为 %s 或 %s", WACCFixed, WACCTreasury)
	}
	growth := 0.0
	if p.Growth != nil {
		growth = *p.Growth
	}
	for _, check := range []struct {
		name      string
		value     float64
		low, high float64
	}{{"增长率", growth, impliedGrowthLow, impliedGrowthHigh}, {"永续增长率", p.TerminalGrowth, -5, 20}, {"折现率", p.WACC, 1, 50}, {"安全边际", p.MarginOfSafety, 0, 90}} {
		if math.IsNaN(check.value) || check.value < check.low || check.value > check.high {
			return fmt.Errorf("%s须在 %g%% 至 %g%% 之间", check.name, check.low, check.high)
		}
	}
	if p.WACC-p.TerminalGrowth < 1 {
		if p.Treasury() {
			return errors.New("国债收益率取不到时回退的折现率须比永续增长率至少高 1 个百分点")
		}
		return errors.New("折现率须比永续增长率至少高 1 个百分点")
	}
	return nil
}

// CashFlowYear 是一个财年的现金基数原始科目和计算结果，缺失为 nil，原因见 Note。
// 归母净利润来自利润表；折旧摊销、资本支出和经营活动现金流来自合并现金流量表（含少数股东部分）。
type CashFlowYear struct {
	Year        string   `json:"year"`
	NetProfit   *float64 `json:"net_profit"`        // 归母净利润
	DA          *float64 `json:"da"`                // 折旧摊销
	Capex       *float64 `json:"capex"`             // 资本支出：购建固定资产、无形资产和其他长期资产支付的现金
	OCF         *float64 `json:"ocf"`               // 经营活动现金流净额
	Maintenance *float64 `json:"maintenance_capex"` // 估计的维持性资本支出 = min(折旧摊销, 资本支出)
	Owner       *float64 `json:"owner_earnings"`    // 所有者收益 = 归母净利润 + 折旧摊销 − 维持性资本支出
	FCF         *float64 `json:"fcf"`               // 自由现金流 = 经营活动现金流 − 资本支出
	Note        string   `json:"note,omitempty"`
}

// Fill 计算维持性资本支出、所有者收益和自由现金流，缺少科目时写入 Note。只读写 y 本身，没有 I/O。
func (y *CashFlowYear) Fill() {
	missing := []string{}
	for _, item := range []struct {
		name  string
		value *float64
	}{{"归母净利润", y.NetProfit}, {"折旧摊销", y.DA}, {"资本支出", y.Capex}, {"经营活动现金流", y.OCF}} {
		if item.value == nil {
			missing = append(missing, item.name)
		}
	}
	if y.DA != nil && y.Capex != nil {
		y.Maintenance = ptr(math.Min(*y.DA, *y.Capex))
		if y.NetProfit != nil {
			y.Owner = ptr(*y.NetProfit + *y.DA - *y.Maintenance)
		}
	}
	if y.OCF != nil && y.Capex != nil {
		y.FCF = ptr(*y.OCF - *y.Capex)
	}
	if len(missing) > 0 {
		y.Note = "缺少" + strings.Join(missing, "、")
	}
}

func (y CashFlowYear) value(base string) *float64 {
	if base == BaseFCF {
		return y.FCF
	}
	return y.Owner
}

// TreasuryYield 是折现用的 10 年期国债收益率，单位 %。
type TreasuryYield struct {
	Rate   float64 `json:"rate"`
	Date   string  `json:"date"`
	Source string  `json:"source"`
}

// DCFInputs 是估值倍数之外 DCF 用到的数据。
type DCFInputs struct {
	CashFlows     []CashFlowYear // 年报，按年份降序
	CashFlowsNote string         // 没有年报现金流时的原因
	Treasury      *TreasuryYield
	TreasuryNote  string // 没有国债收益率时的原因
}

// DCF 是折现结果，Params.Growth 是实际使用的增长率，Params.WACC 是实际使用的折现率。不适用时数值为 nil，原因见 Note。
type DCF struct {
	Applicable   bool      `json:"applicable"`
	Note         string    `json:"note"`
	Warning      string    `json:"warning"`
	Params       DCFParams `json:"params"`
	GrowthSource string    `json:"growth_source"`
	// BaseLabel 说明现金基数口径，BasePeriod 说明所属期间；BaseYears 是 owner、fcf 口径的逐年原始科目，profit 口径为空。
	BaseLabel   string         `json:"base_label"`
	BasePeriod  string         `json:"base_period"`
	BaseYears   []CashFlowYear `json:"base_years"`
	BaseLatest  *float64       `json:"base_latest"`  // 最近一个财年的值
	BaseAverage *float64       `json:"base_average"` // 最近 3 个财年的平均，不足 3 年或有缺失时为 nil
	// WACCSource 说明折现率来源；按国债收益率折现时 Treasury 是所用收益率和日期。
	// TerminalGrowthSource 只在永续增长率因国债收益率偏低而自动下调时非空。
	WACCSource           string         `json:"wacc_source"`
	Treasury             *TreasuryYield `json:"treasury"`
	TerminalGrowthSource string         `json:"terminal_growth_source,omitempty"`
	// 以下数值在 DCF 不适用时为 nil；Upside 在没有收盘价时也为 nil。
	BaseCash      *float64 `json:"base_cash"`
	GrowthPV      *float64 `json:"growth_pv"`
	TerminalPV    *float64 `json:"terminal_pv"`
	TerminalShare *float64 `json:"terminal_share"` // 终值现值占比，单位 %
	Value         *float64 `json:"value"`
	PerShare      *float64 `json:"per_share"`
	FairPrice     *float64 `json:"fair_price"`
	Upside        *float64 `json:"upside"` // 单位 %
	// ImpliedGrowth 是反向 DCF：沿用永续增长率和折现率，让每股价值（未扣安全边际）等于收盘价的 5 年增长率，单位 %。
	// 无解或不适用时为 nil，原因见 ImpliedGrowthNote。
	ImpliedGrowth     *float64 `json:"implied_growth"`
	ImpliedGrowthNote string   `json:"implied_growth_note"`
}

// baseLabels 说明各口径的计算方法。
var baseLabels = map[string]string{
	BaseOwner:  "所有者收益 = 归母净利润 + 折旧摊销 − 维持性资本支出（以折旧摊销近似，不超过实际资本支出）",
	BaseFCF:    "自由现金流 = 经营活动现金流 − 全部资本支出",
	BaseProfit: "TTM 归母净利润 × 70%",
}

// BaseLabel 返回现金基数口径的说明。
func BaseLabel(base string) string { return baseLabels[base] }

// financialBoards 是净利润不能近似现金流的行业。
var financialBoards = []string{"银行", "保险", "证券", "多元金融", "金融业"}

func isFinancialIndustry(industry string) bool {
	for _, board := range financialBoards {
		if strings.Contains(industry, board) {
			return true
		}
	}
	return false
}

// DCFSubject 是 DCF 用到的个股数据，与 Result 中的同名字段一致：Industry 用于金融行业提示，Price 是收盘价（不大于 0 时不算上涨空间和反向 DCF），
// Shares 是总股本，ProfitTTM 是 TTM 归母净利润（profit 口径的现金基数），Growth 是自动取增长率时用的历史净利润 CAGR。
type DCFSubject struct {
	Industry  string
	Price     float64
	Shares    float64
	ProfitTTM *float64
	Growth    Growth
}

// dcfSubject 取 Result 中 DCF 用到的字段。
func dcfSubject(r *Result) DCFSubject {
	return DCFSubject{Industry: r.Industry, Price: r.Price, Shares: r.Shares, ProfitTTM: r.ProfitTTM, Growth: r.Growth}
}

// computeDCF 用 Result 中的个股数据计算 DCF，见 ComputeDCF。
func computeDCF(r *Result, params DCFParams, in DCFInputs) DCF {
	return ComputeDCF(dcfSubject(r), params, in)
}

// ComputeDCF 是两阶段股权现金流折现，折现结果直接视为股权价值，不再扣净负债。现金基数按 params.Base 取：
// owner、fcf 用年报现金流（3 年平均，不足 3 年用最近一年），profit 用 TTM 归母净利润的 70%。
// 纯计算，没有 I/O；in.CashFlows 中的年份按值复制后计算，不修改调用方的数据。
func ComputeDCF(r DCFSubject, params DCFParams, in DCFInputs) DCF {
	base := params.CashBase()
	params.Base = base
	if params.WACCMode == "" {
		params.WACCMode = WACCFixed
	}
	dcf := DCF{Params: params, BaseLabel: baseLabels[base], BaseYears: []CashFlowYear{}}
	if isFinancialIndustry(r.Industry) {
		dcf.Warning = "金融行业的利润和现金流不能近似为可分配现金流，DCF 结果参考价值很低。"
	}

	// 折现率：国债收益率取不到时回退为固定折现率并说明。
	if params.Treasury() {
		if t := in.Treasury; t != nil {
			dcf.Treasury = t
			dcf.Params.WACC = t.Rate
			dcf.WACCSource = fmt.Sprintf("%s 10 年期国债收益率（%s）", t.Source, t.Date)
		} else {
			reason := in.TreasuryNote
			if reason == "" {
				reason = "国债收益率不可用"
			}
			dcf.WACCSource = fmt.Sprintf("%s，回退为固定 %g%%", reason, params.WACC)
		}
	} else {
		dcf.WACCSource = fmt.Sprintf("固定 %g%%", params.WACC)
	}

	cash, ok := dcfBaseCash(r.ProfitTTM, base, in, &dcf)
	if !ok {
		return dcf
	}
	if r.Shares <= 0 {
		dcf.Note = "总股本不可用，无法计算每股价值"
		return dcf
	}
	wacc, terminalGrowth := dcf.Params.WACC, dcf.Params.TerminalGrowth
	if dcf.Treasury != nil {
		if wacc < 1-1e-9 {
			dcf.Note = fmt.Sprintf("10 年期国债收益率 %.2f%% 低于 1%%，DCF 不适用", wacc)
			return dcf
		}
		if wacc-terminalGrowth < 1-1e-9 {
			if !params.TerminalGrowthExplicit && terminalGrowth == dcfDefaultTerminal {
				terminalGrowth = math.Floor((wacc-1)*10+1e-9) / 10
				dcf.Params.TerminalGrowth = terminalGrowth
				dcf.TerminalGrowthSource = fmt.Sprintf("国债收益率 %.2f%% 低于默认 %g%% + 1 个百分点，自动下调", wacc, dcfDefaultTerminal)
			} else {
				dcf.Note = fmt.Sprintf("10 年期国债收益率 %.2f%% 须比永续增长率 %g%% 至少高 1 个百分点，DCF 不适用；可用 --terminal-growth 调低永续增长率", wacc, terminalGrowth)
				return dcf
			}
		}
	}

	growth := dcfDefaultGrowth
	if dcf.Params.Growth != nil {
		growth = *dcf.Params.Growth
		dcf.GrowthSource = "手动输入"
	} else if rate := r.Growth.Rate; rate != nil {
		growth = math.Max(-dcfMaxAutoGrowth, math.Min(*rate, dcfMaxAutoGrowth))
		dcf.GrowthSource = fmt.Sprintf("%s–%s 年净利润 CAGR %.1f%%", r.Growth.FromYear, r.Growth.ToYear, *rate)
		if math.Abs(*rate) > dcfMaxAutoGrowth {
			dcf.GrowthSource += fmt.Sprintf("，自动取值限制在 ±%g%%", dcfMaxAutoGrowth)
		}
	} else {
		dcf.GrowthSource = fmt.Sprintf("没有可用的历史增长率，使用默认 %g%%", dcfDefaultGrowth)
	}
	dcf.Params.Growth = ptr(growth)
	dcf.BaseCash = ptr(cash)
	growthPV, terminalPV := discount(cash, growth, terminalGrowth, wacc)
	value := growthPV + terminalPV
	perShare := value / r.Shares
	fairPrice := perShare * (1 - dcf.Params.MarginOfSafety/100)
	dcf.GrowthPV, dcf.TerminalPV, dcf.Value = ptr(growthPV), ptr(terminalPV), ptr(value)
	dcf.TerminalShare = ptr(terminalPV / value * 100)
	dcf.PerShare, dcf.FairPrice = ptr(perShare), ptr(fairPrice)
	dcf.Applicable = true
	if r.Price > 0 {
		dcf.Upside = ptr((fairPrice/r.Price - 1) * 100)
		dcf.ImpliedGrowth, dcf.ImpliedGrowthNote = ImpliedGrowth(cash, r.Shares, r.Price, terminalGrowth, wacc)
	} else {
		dcf.ImpliedGrowthNote = "没有收盘价，无法反推增长率"
	}
	return dcf
}

// dcfBaseCash 按口径取现金基数，写入 BasePeriod、BaseYears 等说明；不适用时写入 Note 并返回 false。
func dcfBaseCash(profitTTM *float64, base string, in DCFInputs, dcf *DCF) (float64, bool) {
	if base == BaseProfit {
		dcf.BasePeriod = "最近四个季度（TTM）"
		if profitTTM == nil || *profitTTM <= 0 {
			dcf.Note = "最近四个季度亏损或利润不可用，DCF 不适用"
			return 0, false
		}
		dcf.BaseLatest = ptr(*profitTTM * dcfCashRatio)
		return *dcf.BaseLatest, true
	}
	name := "所有者收益"
	if base == BaseFCF {
		name = "自由现金流"
	}
	if len(in.CashFlows) == 0 {
		reason := in.CashFlowsNote
		if reason == "" {
			reason = "没有年报现金流量表"
		}
		dcf.Note = fmt.Sprintf("%s，无法计算%s，DCF 不适用；可用 --dcf-base profit 按净利润估算", reason, name)
		return 0, false
	}
	for _, year := range in.CashFlows {
		year.Fill()
		dcf.BaseYears = append(dcf.BaseYears, year)
	}
	latest := dcf.BaseYears[0]
	dcf.BaseLatest = latest.value(base)
	if dcf.BaseLatest == nil {
		dcf.BasePeriod = latest.Year + " 年报"
		dcf.Note = fmt.Sprintf("%s 年报%s，无法计算%s，DCF 不适用", latest.Year, latest.Note, name)
		return 0, false
	}
	cash := *dcf.BaseLatest
	dcf.BasePeriod = latest.Year + " 年报"
	if len(dcf.BaseYears) >= dcfAverageYears {
		sum, complete := 0.0, true
		for _, year := range dcf.BaseYears[:dcfAverageYears] {
			if v := year.value(base); v != nil {
				sum += *v
			} else {
				complete = false
			}
		}
		if complete {
			dcf.BaseAverage = ptr(sum / dcfAverageYears)
			cash = *dcf.BaseAverage
			dcf.BasePeriod = fmt.Sprintf("%s–%s 年报 %d 年平均", dcf.BaseYears[dcfAverageYears-1].Year, latest.Year, dcfAverageYears)
		} else {
			dcf.BasePeriod += fmt.Sprintf("（近 %d 年有缺失，未取平均）", dcfAverageYears)
		}
	} else {
		dcf.BasePeriod += fmt.Sprintf("（年报不足 %d 年，未取平均）", dcfAverageYears)
	}
	if cash <= 0 {
		dcf.Note = fmt.Sprintf("%s（%s）为 %s，不大于 0，DCF 不适用", name, dcf.BasePeriod, formatAmount(cash))
		return 0, false
	}
	return cash, true
}

// discount 返回 5 年增长期和永续期的现值，比率单位是 %。
func discount(cash, growth, terminalGrowth, wacc float64) (growthPV, terminalPV float64) {
	rate := wacc / 100
	for year := 1; year <= dcfYears; year++ {
		cash *= 1 + growth/100
		growthPV += cash / math.Pow(1+rate, float64(year))
	}
	terminal := cash * (1 + terminalGrowth/100) / (rate - terminalGrowth/100)
	return growthPV, terminal / math.Pow(1+rate, dcfYears)
}

// ImpliedGrowth 是反向 DCF：用二分法求 5 年增长期的增长率，使现金基数 cash 按永续增长率 terminalGrowth、折现率 wacc（单位都是 %）
// 折现后的每股价值（未扣安全边际）等于 price，返回的增长率单位是 %。现金基数为正时每股价值随增长率单调递增，
// 在 [-50%, 100%] 内无解时返回 nil 并说明原因。纯计算，没有 I/O。
func ImpliedGrowth(cash, shares, price, terminalGrowth, wacc float64) (*float64, string) {
	perShare := func(growth float64) float64 {
		growthPV, terminalPV := discount(cash, growth, terminalGrowth, wacc)
		return (growthPV + terminalPV) / shares
	}
	low, high := impliedGrowthLow, impliedGrowthHigh
	if perShare(low) > price {
		return nil, fmt.Sprintf("增长率为 %g%% 时每股价值仍高于收盘价，在 %g%% 至 %g%% 内无解", low, low, high)
	}
	if perShare(high) < price {
		return nil, fmt.Sprintf("增长率为 %g%% 时每股价值仍低于收盘价，在 %g%% 至 %g%% 内无解", high, low, high)
	}
	for i := 0; i < 100 && high-low > 1e-9; i++ {
		mid := (low + high) / 2
		if perShare(mid) < price {
			low = mid
		} else {
			high = mid
		}
	}
	return ptr((low + high) / 2), ""
}

// formatAmount 用亿或万显示金额，说明文字用。
func formatAmount(value float64) string {
	switch abs := math.Abs(value); {
	case abs >= 1e8:
		return fmt.Sprintf("%.2f 亿", value/1e8)
	case abs >= 1e4:
		return fmt.Sprintf("%.2f 万", value/1e4)
	}
	return fmt.Sprintf("%.2f", value)
}
