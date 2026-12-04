package macrodata

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ComparisonLeg 是中美对照一侧的一条序列：由 sec macro <region> <command> --standard-json 中的 SeriesID 给出。
type ComparisonLeg struct {
	Region   string `json:"region"`
	Command  string `json:"command"`
	SeriesID string `json:"series_id"`
	Label    string `json:"label"`
}

// ComparisonPair 是一组显式的中美指标配对。每组都必须写明口径差异；Comparable 为 false 的配对只能并排展示，
// 不计算中美差值，也不比较高低。可比配对两侧各只有一条序列。
type ComparisonPair struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Category string          `json:"category"`
	CN       []ComparisonLeg `json:"cn"`
	US       []ComparisonLeg `json:"us"`
	// Comparable 表示两侧数值口径一致，可以计算中国减美国的差值并比较高低。
	Comparable bool `json:"comparable"`
	// Methodology 是口径差异说明，必填。
	Methodology string `json:"methodology"`
	// NotComparableReason 是不可直接比较的原因，Comparable 为 false 时必填。
	NotComparableReason string `json:"not_comparable_reason,omitempty"`
}

// comparisonPairs 按分类顺序列出中美配对；口径说明随数据一起输出，CLI、MCP、Desktop 共用。
var comparisonPairs = []ComparisonPair{
	{
		ID: "gdp-headline", Title: "实际GDP增速（官方默认口径）", Category: "growth",
		CN: []ComparisonLeg{
			{"cn", "gdp", "cn.gdp.yoy_percent", "当季同比（未季调）"},
			{"cn", "gdp", "cn.gdp.ytd_yoy_percent", "累计同比（未季调）"},
		},
		US: []ComparisonLeg{{"us", "gdp", "us.gdp.qoq_annualized_percent", "环比折年率（季调，SAAR）"}},
		Methodology: "美国 BEA 默认公布季调后实际GDP的环比折年率（SAAR），即把季度环比增速按复利折算为全年；" +
			"中国国家统计局默认公布未季调的不变价当季同比和年初至今累计同比（累计同比不同季度之间不相减）。环比折年率约为环比的 4 倍、波动更大，与同比含义不同。",
		NotComparableReason: "增速定义不同（环比折年率 vs 同比），数值不能直接比较高低",
	},
	{
		ID: "gdp-yoy", Title: "实际GDP同比", Category: "growth",
		CN:         []ComparisonLeg{{"cn", "gdp", "cn.gdp.yoy_percent", "当季同比（未季调）"}},
		US:         []ComparisonLeg{{"us", "gdp", "us.gdp.yoy_percent", "同比（由季调链式实际GDP计算）"}},
		Comparable: true,
		Methodology: "两侧都是实际GDP较上年同季的增速：中国为国家统计局公布的不变价当季同比（未季调）；" +
			"美国为 sec 由 BEA 季调链式美元实际GDP（GDPC1）计算的同比，季节因素在同比中基本抵消。价格平减与核算方法仍有差异，差值仅作粗略参考。",
	},
	{
		ID: "industrial", Title: "工业生产同比", Category: "growth",
		CN: []ComparisonLeg{{"cn", "industrial", "cn.industrial.yoy_percent", "规模以上工业增加值同比（未季调）"}},
		US: []ComparisonLeg{{"us", "industrial-production", "us.industrial-production.total.yoy_percent", "工业生产指数同比（季调）"}},
		Methodology: "中国为规模以上工业企业（年主营业务收入 2000 万元及以上）工业增加值的实际同比，未季调，1—2 月合并发布；" +
			"美国为美联储工业生产指数（制造业、采矿业、公用事业）同比，由季调指数计算。统计范围与编制方法不同。",
		NotComparableReason: "统计范围（规模以上企业增加值 vs 全部工业产出指数）与季调处理不同",
	},
	{
		ID: "cpi-yoy", Title: "CPI同比", Category: "prices",
		CN:         []ComparisonLeg{{"cn", "cpi", "cn.cpi.yoy_percent", "同比（未季调）"}},
		US:         []ComparisonLeg{{"us", "cpi", "us.cpi.nsa.yoy_percent", "同比（CPI-U，未季调）"}},
		Comparable: true,
		Methodology: "两侧都是未季调的全部消费品和服务价格同比。篮子权重不同：中国食品（尤其猪肉）权重较高；" +
			"美国住房（含自有住房等价租金）约占三分之一。差值相同，背后的驱动因素可能完全不同。",
	},
	{
		ID: "core-cpi-yoy", Title: "核心CPI同比", Category: "prices",
		CN:          []ComparisonLeg{{"cn", "core-cpi", "cn.core-cpi.yoy_percent", "不含食品和能源同比（未季调）"}},
		US:          []ComparisonLeg{{"us", "core-cpi", "us.core-cpi.nsa.yoy_percent", "不含食品和能源同比（未季调）"}},
		Comparable:  true,
		Methodology: "两侧都剔除食品和能源，均为未季调同比。美国核心CPI中住房占比更高（约四成），中国核心CPI中服务与住房权重较低。",
	},
	{
		ID: "cpi-mom", Title: "CPI环比", Category: "prices",
		CN:                  []ComparisonLeg{{"cn", "cpi", "cn.cpi.mom_percent", "环比（未季调）"}},
		US:                  []ComparisonLeg{{"us", "cpi", "us.cpi.sa.mom_percent", "环比（季调）"}},
		Methodology:         "中国国家统计局公布的CPI环比未经季节调整，含春节、季节性食品等因素；美国 BLS 默认引用季调后的CPI环比。",
		NotComparableReason: "中国环比未季调、美国环比已季调，季节因素会主导两者差异",
	},
	{
		ID: "labor", Title: "就业与失业", Category: "labor",
		CN: []ComparisonLeg{{"cn", "unemployment", "cn.unemployment.urban-surveyed.national-surveyed.rate", "全国城镇调查失业率（未季调）"}},
		US: []ComparisonLeg{
			{"us", "unemployment", "us.unemployment.rate", "失业率（CPS 家庭调查，季调）"},
			{"us", "payrolls", "us.payrolls.monthly_change", "非农就业月度变化（CES 机构调查，季调）"},
		},
		Methodology: "美国就业看两项：机构工薪调查（CES）的非农就业人数变化，和家庭调查（CPS）的失业率（16 岁以上民用非机构人口，季调）；" +
			"中国为国家统计局劳动力调查的全国城镇调查失业率（16 岁以上城镇常住人口，未季调），覆盖范围、失业判定与季调处理都不同，" +
			"且中国没有对应非农新增就业人数的月度数据。",
		NotComparableReason: "调查范围、失业定义和季调处理不同；非农就业是人数变化，与失业率不是同一类指标",
	},
	{
		ID: "consumption", Title: "消费", Category: "consumption",
		CN: []ComparisonLeg{{"cn", "retail", "cn.retail.yoy_percent", "社会消费品零售总额当月同比（名义，未季调）"}},
		US: []ComparisonLeg{{"us", "real-pce", "us.real-pce.total.yoy_percent", "实际个人消费支出同比（链式实际，季调）"}},
		Methodology: "美国 real-pce 是 BEA 链式美元实际个人消费支出，含服务（约占三分之二），季调；" +
			"中国 retail 是社会消费品零售总额，名义值，只含商品零售和餐饮收入，不含大部分服务消费，还包括部分单位（非居民）购买，未季调。名义与实际、覆盖范围都不同。",
		NotComparableReason: "名义 vs 实际，商品加餐饮 vs 含服务的全部个人消费",
	},
	{
		ID: "m2-yoy", Title: "M2同比", Category: "money",
		CN: []ComparisonLeg{{"cn", "money", "cn.m2.pbc-m2.yoy_percent", "M2同比（月末余额，未季调）"}},
		US: []ComparisonLeg{{"us", "money", "us.m2.yoy_percent", "M2同比（月均，季调）"}},
		Methodology: "中国 M2 为人民银行公布的月末余额，未季调；美国 M2 为美联储公布的月均值，季调，2020 年 5 月起储蓄存款并入 M1。" +
			"时点、季调和包含项目都不同，两国金融结构（银行存款占比）差异也很大。",
		NotComparableReason: "月末余额 vs 月均值，季调处理和包含项目不同",
	},
	{
		ID: "policy-rate", Title: "政策利率", Category: "rates",
		CN: []ComparisonLeg{
			{"cn", "reverse-repo", "cn.reverse-repo.7d.rate", "7天逆回购操作利率（政策利率）"},
			{"cn", "lpr", "cn.lpr.1y.rate", "1年期LPR"},
		},
		US: []ComparisonLeg{
			{"us", "target-rate", "us.target-rate.lower_bound", "联邦基金目标区间下限"},
			{"us", "target-rate", "us.target-rate.upper_bound", "联邦基金目标区间上限"},
			{"us", "effr", "us.effr.fr2420-volume-weighted-median.rate", "有效联邦基金利率（EFFR）"},
		},
		Methodology: "美联储以联邦基金利率目标区间为政策利率，EFFR 是隔夜无担保银行间拆借的成交量加权中位数，在区间内运行；" +
			"人民银行以 7 天期逆回购操作利率为主要政策利率（7 天期、有抵押的公开市场操作），LPR 是报价行在政策利率基础上加点形成的 1 年期和 5 年期以上贷款市场报价利率，按月报价。" +
			"期限（隔夜 vs 7 天、1 年）、担保方式和传导链条都不同。",
		NotComparableReason: "期限、担保方式和传导机制不同，利率高低不代表政策松紧",
	},
	{
		ID: "treasury-10y", Title: "10年期国债收益率", Category: "rates",
		CN:         []ComparisonLeg{{"cn", "treasury", "cn.treasury.10y.yield", "中债10年期国债到期收益率"}},
		US:         []ComparisonLeg{{"us", "treasury", "us.treasury.10y.yield", "美国财政部10年期平价收益率"}},
		Comparable: true,
		Methodology: "两侧都是 10 年期国债收益率（%）：中国为中债估值中心国债收益率曲线的到期收益率（北京时间估值日）；" +
			"美国为财政部平价收益率曲线（纽约收盘）。曲线构建方法和时区不同，只对同一日期相减；中美利差还受汇率预期和资本流动管理影响，不直接代表套利空间。",
	},
}

// ComparisonPairs 返回全部中美配对，按分类顺序排列。
func ComparisonPairs() []ComparisonPair {
	out := make([]ComparisonPair, len(comparisonPairs))
	for i, pair := range comparisonPairs {
		pair.CN, pair.US = slices.Clone(pair.CN), slices.Clone(pair.US)
		out[i] = pair
	}
	return out
}

// Validate 检查配对的护栏：口径说明必填；不可比配对必须写明原因；可比配对两侧各只有一条序列。
func (p ComparisonPair) Validate() error {
	var errs []error
	if p.ID == "" || p.Title == "" || p.Category == "" {
		errs = append(errs, fmt.Errorf("配对缺少 id、标题或分类"))
	}
	if strings.TrimSpace(p.Methodology) == "" {
		errs = append(errs, fmt.Errorf("配对 %s 缺少口径差异说明", p.ID))
	}
	if !p.Comparable && strings.TrimSpace(p.NotComparableReason) == "" {
		errs = append(errs, fmt.Errorf("配对 %s 不可直接比较，但没有说明原因", p.ID))
	}
	if p.Comparable && p.NotComparableReason != "" {
		errs = append(errs, fmt.Errorf("配对 %s 标为可比，却写了不可比原因", p.ID))
	}
	if p.Comparable && (len(p.CN) != 1 || len(p.US) != 1) {
		errs = append(errs, fmt.Errorf("可比配对 %s 两侧必须各只有一条序列", p.ID))
	}
	for region, legs := range map[string][]ComparisonLeg{"cn": p.CN, "us": p.US} {
		if len(legs) == 0 {
			errs = append(errs, fmt.Errorf("配对 %s 缺少 %s 序列", p.ID, region))
		}
		for _, leg := range legs {
			if leg.Region != region || leg.Command == "" || leg.Label == "" || !strings.HasPrefix(leg.SeriesID, region+".") {
				errs = append(errs, fmt.Errorf("配对 %s 的 %s 序列 %q 定义不完整或地区不符", p.ID, region, leg.SeriesID))
			}
		}
	}
	return errors.Join(errs...)
}

// ComparisonValue 是对照一侧一条序列的最新值、前值和近期变化，Summary 直接复用 Dataset.Summarize。
type ComparisonValue struct {
	ComparisonLeg
	Unit               string         `json:"unit,omitempty"`
	Frequency          string         `json:"frequency,omitempty"`
	SeasonalAdjustment string         `json:"seasonal_adjustment,omitempty"`
	PeriodBasis        string         `json:"period_basis,omitempty"`
	Definition         string         `json:"definition,omitempty"`
	Stale              bool           `json:"stale,omitempty"`
	Summary            *SeriesSummary `json:"summary,omitempty"`
	// Error 说明这条序列为什么没有值：查询失败，或导出结果里没有这条序列。
	Error string `json:"error,omitempty"`
	// points 是各所属期唯一的有值观测，用于在两侧最新期不同时找共同所属期；同期多条有值记录时不收录。
	points map[string]*SummaryPoint
}

// ComparisonSpread 是可比配对同一所属期的中国减美国差值：两侧最新期相同时取最新期，
// 不同时取两侧都有唯一有值观测的共同最新所属期，并在 Note 说明。
type ComparisonSpread struct {
	Period    string  `json:"period"`
	CNMinusUS float64 `json:"cn_minus_us"`
	// Unit 为 percentage_points 时附 BasisPoints；其他单位与两侧序列一致。
	Unit        string   `json:"unit"`
	BasisPoints *float64 `json:"basis_points,omitempty"`
	// Higher 是最新值较高的一侧：cn、us 或 equal（差值绝对值小于 0.005，基本持平）。只有可比配对才有。
	Higher                 string `json:"higher"`
	DerivedFromPreliminary bool   `json:"derived_from_preliminary,omitempty"`
	Note                   string `json:"note,omitempty"`
}

// Comparison 是一组配对的对照结果。Spread 为 nil 时 SpreadReason 说明为什么不计算差值。
type Comparison struct {
	ComparisonPair
	CNValues         []ComparisonValue `json:"cn_values"`
	USValues         []ComparisonValue `json:"us_values"`
	Spread           *ComparisonSpread `json:"spread"`
	SpreadReason     string            `json:"spread_reason,omitempty"`
	SpreadReasonText string            `json:"spread_reason_text,omitempty"`
}

// 不计算中美差值的原因代码。
const (
	SpreadNotComparable    = "not_comparable"
	SpreadValueUnavailable = "value_unavailable"
	SpreadPeriodMismatch   = "period_mismatch"
	SpreadUnitMismatch     = "unit_mismatch"
)

var spreadReasonTexts = map[string]string{
	SpreadNotComparable:    "口径不同，只并排展示，不计算中美差值、不比较高低",
	SpreadValueUnavailable: "至少一侧没有最新值",
	SpreadPeriodMismatch:   "查询区间内两侧没有共同所属期，不跨期相减",
	SpreadUnitMismatch:     "两侧单位或频率不一致",
}

// ComparisonDataset 返回一侧指标命令的统一导出（须已计算 Summary）；查询失败时返回 error。
type ComparisonDataset func(region, command string) (*Dataset, error)

// BuildComparison 从两侧数据集取出配对序列的摘要，并在后端决定是否给出中美差值：
// 不可比配对一律不给差值和高低；可比配对还要求两侧单位、频率一致，且只对同一所属期相减。
func BuildComparison(pair ComparisonPair, load ComparisonDataset) Comparison {
	out := Comparison{ComparisonPair: pair}
	for _, leg := range pair.CN {
		out.CNValues = append(out.CNValues, comparisonValue(leg, load))
	}
	for _, leg := range pair.US {
		out.USValues = append(out.USValues, comparisonValue(leg, load))
	}
	out.Spread, out.SpreadReason = spread(pair, out.CNValues, out.USValues)
	if out.SpreadReason != "" {
		out.SpreadReasonText = spreadReasonTexts[out.SpreadReason]
		if out.SpreadReason == SpreadPeriodMismatch {
			out.SpreadReasonText += fmt.Sprintf("（中国最新 %s，美国最新 %s）", out.CNValues[0].Summary.Latest.Period, out.USValues[0].Summary.Latest.Period)
		}
	}
	return out
}

func comparisonValue(leg ComparisonLeg, load ComparisonDataset) ComparisonValue {
	value := ComparisonValue{ComparisonLeg: leg}
	dataset, err := load(leg.Region, leg.Command)
	if err != nil {
		value.Error = err.Error()
		return value
	}
	index := slices.IndexFunc(dataset.Series, func(s Series) bool { return s.ID == leg.SeriesID })
	if index < 0 {
		value.Error = "导出结果中没有序列 " + leg.SeriesID
		return value
	}
	s := dataset.Series[index]
	value.Unit, value.Frequency, value.SeasonalAdjustment, value.PeriodBasis, value.Definition, value.Stale = s.Unit, s.Frequency, s.SeasonalAdjustment, s.PeriodBasis, s.Definition, s.Stale
	value.points = map[string]*SummaryPoint{}
	ambiguous := map[string]bool{}
	for _, o := range dataset.Observations {
		if o.SeriesID != leg.SeriesID || o.Value == nil {
			continue
		}
		if _, dup := value.points[o.Period]; dup {
			ambiguous[o.Period] = true
		}
		value.points[o.Period] = point(o)
	}
	for period := range ambiguous {
		delete(value.points, period)
	}
	summaries := dataset.Summary
	if summaries == nil {
		summaries = dataset.Summarize()
	}
	for i := range summaries {
		if summaries[i].SeriesID == leg.SeriesID {
			value.Summary = &summaries[i]
			break
		}
	}
	return value
}

func spread(pair ComparisonPair, cn, us []ComparisonValue) (*ComparisonSpread, string) {
	// 护栏放在最前：即使数据齐全，不可比配对也不计算差值和高低。
	if !pair.Comparable || len(cn) != 1 || len(us) != 1 {
		return nil, SpreadNotComparable
	}
	a, b := cn[0], us[0]
	if a.Summary == nil || a.Summary.Latest == nil || a.Summary.Latest.Value == nil ||
		b.Summary == nil || b.Summary.Latest == nil || b.Summary.Latest.Value == nil {
		return nil, SpreadValueUnavailable
	}
	if a.Unit != b.Unit || a.Frequency != b.Frequency {
		return nil, SpreadUnitMismatch
	}
	pa, pb, note := a.Summary.Latest, b.Summary.Latest, ""
	if pa.Period != pb.Period {
		period := commonPeriod(a.points, b.points, min(pa.Period, pb.Period))
		if period == "" {
			return nil, SpreadPeriodMismatch
		}
		pa, pb = a.points[period], b.points[period]
		note = fmt.Sprintf("两侧最新所属期不同（中国 %s，美国 %s），按共同最新所属期 %s 计算", a.Summary.Latest.Period, b.Summary.Latest.Period, period)
	}
	diff := round(*pa.Value - *pb.Value)
	out := &ComparisonSpread{Period: pa.Period, CNMinusUS: diff, Unit: a.Unit, Higher: "equal",
		DerivedFromPreliminary: pa.preliminary() || pb.preliminary(), Note: note}
	// 差值按 2 位小数展示，绝对值小于展示精度一半时视为基本持平，避免显示「0 百分点，美国较高」。
	switch {
	case diff >= spreadEqualTolerance:
		out.Higher = "cn"
	case diff <= -spreadEqualTolerance:
		out.Higher = "us"
	}
	if changeKind(Series{Unit: a.Unit}) == ChangeRate && a.Unit != "basis_points" && a.Unit != "基点" {
		out.Unit = "percentage_points"
		bp := round(diff * 100)
		out.BasisPoints = &bp
	}
	return out, ""
}

// spreadEqualTolerance 是判断高低的最小差值：小于 2 位小数展示精度的一半时 higher 为 equal（基本持平）。
const spreadEqualTolerance = 0.005

// commonPeriod 返回不晚于 limit、两侧都有唯一有值观测的最新所属期；没有时返回空。
func commonPeriod(a, b map[string]*SummaryPoint, limit string) string {
	best := ""
	for period := range a {
		if period <= limit && period > best && b[period] != nil {
			best = period
		}
	}
	return best
}
