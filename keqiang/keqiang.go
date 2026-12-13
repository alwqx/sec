// Package keqiang 用铁路货运量、用电量和中长期贷款余额三项同比合成克强指数（Keqiang Index）。
//
// 三项指标出自 2007 年李克强在辽宁任职时的谈话，2010 年《经济学人》据此编制指数。官方从未发布合成口径；
// 本包使用市场常用权重：中长期贷款 40%、用电量 25%、铁路货运量 35%。权重是市场惯例，不是官方定义。
//
// 只做确定性计算：
//   - 铁路货运量、用电量（全社会用电量或规上工业发电量）取官方公布的单月同比，不由累计值推算；
//   - 中长期贷款余额 = 住户中长期贷款 + 企（事）业单位中长期贷款，同比由本月余额与上年同月余额计算，
//     不是人民银行公布的同比（官方同比会调整核销、口径变化等因素）；
//   - 任一分项缺失（如 1 月、1—2 月合并发布、12 月只发布全年累计）时合成值为空并说明原因，不插值、不换用累计同比。
package keqiang

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/provider/pbc"
)

// 市场常用权重（不是官方定义）。
const (
	WeightLoans = 0.40
	WeightPower = 0.25
	WeightRail  = 0.35
)

// WeightsNote 是输出与导出中标注的权重口径说明。
const WeightsNote = "权重为市场常用惯例（中长期贷款 40%、用电量 25%、铁路货运量 35%），不是官方定义；李克强从未公布合成口径"

// LoansEarliestMonth 是 sec 人民币贷款结构表的最早月份；贷款余额同比需要上年同月余额，所以合成值最早为 EarliestMonth。
const LoansEarliestMonth = pbc.LoansEarliestMonth

// EarliestMonth 是三项同比都可能有值的最早月份。
const EarliestMonth = "202101"

// 用电量口径（--power-proxy）。
const (
	PowerConsumption = "consumption"
	PowerGeneration  = "generation"
)

// Point 是一个分项在某月的同比。
type Point struct {
	Period string   `json:"period"`
	YoY    *float64 `json:"yoy_percent"`
	Note   string   `json:"note,omitempty"`
	Source string   `json:"source,omitempty"`
	// PublishedAt 是来源给出的发布时间（仅国家能源局发布稿有）。
	PublishedAt *time.Time `json:"published_at,omitempty"`
	FetchedAt   *time.Time `json:"fetched_at,omitempty"`
}

// LoanPoint 是中长期贷款余额同比及其计算输入（亿元）。
type LoanPoint struct {
	Point
	Balance         *float64 `json:"balance"`
	PreviousPeriod  string   `json:"previous_period"`
	PreviousBalance *float64 `json:"previous_balance"`
}

// Observation 是一期合成结果。
type Observation struct {
	Period string    `json:"period"`
	Rail   Point     `json:"rail_freight"`
	Power  Point     `json:"power"`
	Loans  LoanPoint `json:"medium_long_term_loans"`
	// Index 是加权同比（%）；任一分项缺失时为 null。
	Index *float64 `json:"index_percent"`
	Note  string   `json:"note,omitempty"`
}

// Weights 是合成使用的权重。
type Weights struct {
	Loans float64 `json:"medium_long_term_loans"`
	Power float64 `json:"power"`
	Rail  float64 `json:"rail_freight"`
}

// Result 是一次查询的合成结果。
type Result struct {
	Region       string        `json:"region"`
	Frequency    string        `json:"frequency"`
	Begin        string        `json:"begin"`
	End          string        `json:"end"`
	PowerProxy   string        `json:"power_proxy"`
	PowerTitle   string        `json:"power_title"`
	Weights      Weights       `json:"weights"`
	WeightsBasis string        `json:"weights_basis"`
	Formula      string        `json:"formula"`
	Observations []Observation `json:"observations"`
	Note         string        `json:"note"`
}

// Formula 是合成公式。
const Formula = "0.40 * medium_long_term_loans_yoy + 0.25 * power_yoy + 0.35 * rail_freight_yoy"

// PowerTitle 返回用电量口径的中文名。
func PowerTitle(proxy string) string {
	if proxy == PowerGeneration {
		return "发电量"
	}
	return "全社会用电量"
}

// ValidateProxy 校验 --power-proxy。
func ValidateProxy(proxy string) error {
	if proxy != PowerConsumption && proxy != PowerGeneration {
		return fmt.Errorf("无效的用电量口径 %q，可选 consumption（全社会用电量）或 generation（发电量）", proxy)
	}
	return nil
}

// ValidateMonths 校验查询月份；更早月份没有上年同月贷款余额，直接报错。
func ValidateMonths(begin, end string) error {
	for _, p := range []string{begin, end} {
		d, err := time.Parse("200601", p)
		if err != nil || d.Format("200601") != p {
			return fmt.Errorf("无效月份: %s", p)
		}
	}
	if begin > end {
		return fmt.Errorf("开始月份不能晚于截至月份")
	}
	if begin < EarliestMonth {
		return fmt.Errorf("克强指数最早可查询 %s（中长期贷款余额自 %s 起，计算同比需要上年同月余额）", EarliestMonth, LoansEarliestMonth)
	}
	return nil
}

// LoansBegin 返回贷款需要多取的开始月份：上年同月，且不早于 LoansEarliestMonth。
func LoansBegin(begin string) string {
	d, _ := time.Parse("200601", begin)
	out := d.AddDate(-1, 0, 0).Format("200601")
	if out < LoansEarliestMonth {
		out = LoansEarliestMonth
	}
	return out
}

// FromVolume 把国家统计局铁路货运量或发电量转换为同比点。
func FromVolume(items []nbs.VolumeObservation) []Point {
	out := make([]Point, 0, len(items))
	for _, item := range items {
		p := Point{Period: item.Period, YoY: item.YoY, Note: item.Note, Source: item.Source}
		if !item.FetchedAt.IsZero() {
			fetched := item.FetchedAt
			p.FetchedAt = &fetched
		}
		out = append(out, p)
	}
	return out
}

// FromElectricity 把国家能源局全社会用电量转换为同比点。
func FromElectricity(result *nea.ElectricityResult) []Point {
	if result == nil {
		return nil
	}
	out := make([]Point, 0, len(result.Observations))
	for _, item := range result.Observations {
		out = append(out, Point{Period: item.Period, YoY: item.YoY, Note: item.Note, Source: item.Source, PublishedAt: item.PublishedAt, FetchedAt: item.FetchedAt})
	}
	return out
}

// Compute 按月对齐三项同比并合成。begin—end 内的每个月都输出一行；分项未返回的月份视为缺失。
func Compute(begin, end, proxy string, rail, power []Point, loans []pbc.LoanObservation) (*Result, error) {
	if err := ValidateMonths(begin, end); err != nil {
		return nil, err
	}
	if err := ValidateProxy(proxy); err != nil {
		return nil, err
	}
	railByPeriod, err := index(rail, "铁路货运量")
	if err != nil {
		return nil, err
	}
	powerByPeriod, err := index(power, PowerTitle(proxy))
	if err != nil {
		return nil, err
	}
	balances, err := loanBalances(loans)
	if err != nil {
		return nil, err
	}
	result := &Result{
		Region: "CN", Frequency: "monthly", Begin: begin, End: end, PowerProxy: proxy, PowerTitle: PowerTitle(proxy),
		Weights:      Weights{Loans: WeightLoans, Power: WeightPower, Rail: WeightRail},
		WeightsBasis: "market_convention", Formula: Formula, Observations: []Observation{},
		Note: WeightsNote + "。中长期贷款同比由余额计算，不是人民银行公布的同比；任一分项缺失时合成值为空，不插值。",
	}
	first, _ := time.Parse("200601", begin)
	last, _ := time.Parse("200601", end)
	for month := first; !month.After(last); month = month.AddDate(0, 1, 0) {
		period := month.Format("200601")
		o := Observation{Period: period}
		o.Rail = component(railByPeriod, period)
		o.Power = component(powerByPeriod, period)
		o.Loans = loanPoint(balances, period, month.AddDate(-1, 0, 0).Format("200601"))
		var missing []string
		for _, c := range []struct {
			name  string
			point Point
		}{{"中长期贷款", o.Loans.Point}, {PowerTitle(proxy), o.Power}, {"铁路货运量", o.Rail}} {
			if c.point.YoY == nil {
				missing = append(missing, c.name)
			}
		}
		if len(missing) == 0 {
			v := round2(WeightLoans**o.Loans.YoY + WeightPower**o.Power.YoY + WeightRail**o.Rail.YoY)
			o.Index = &v
		} else {
			o.Note = strings.Join(missing, "、") + "同比缺失，合成值为空"
		}
		result.Observations = append(result.Observations, o)
	}
	return result, nil
}

func index(points []Point, name string) (map[string]Point, error) {
	out := make(map[string]Point, len(points))
	for _, p := range points {
		if _, ok := out[p.Period]; ok {
			return nil, fmt.Errorf("%s所属期重复: %s", name, p.Period)
		}
		if p.YoY != nil && (math.IsNaN(*p.YoY) || math.IsInf(*p.YoY, 0)) {
			return nil, fmt.Errorf("%s同比不是有限数值: %s", name, p.Period)
		}
		out[p.Period] = p
	}
	return out, nil
}

func component(points map[string]Point, period string) Point {
	p, ok := points[period]
	if !ok {
		return Point{Period: period, Note: "来源未返回该月"}
	}
	if p.YoY == nil && p.Note == "" {
		p.Note = "来源未公布该月同比"
	}
	return p
}

type loanBalance struct {
	value  *float64
	source string
	at     time.Time
	note   string
}

// loanBalances 取住户中长期与企（事）业单位中长期贷款余额之和；任一分项缺失时该月余额为空。
func loanBalances(items []pbc.LoanObservation) (map[string]loanBalance, error) {
	out := make(map[string]loanBalance, len(items))
	for _, item := range items {
		if _, ok := out[item.Period]; ok {
			return nil, fmt.Errorf("人民币贷款所属期重复: %s", item.Period)
		}
		parts := map[string]*float64{}
		for _, c := range item.Components {
			if c.Key == "households-long" || c.Key == "enterprises-long" {
				if _, ok := parts[c.Key]; ok {
					return nil, fmt.Errorf("人民币贷款 %s 分项重复: %s", item.Period, c.Key)
				}
				parts[c.Key] = c.Balance
			}
		}
		b := loanBalance{source: item.BalanceSource, at: item.BalanceFetchedAt}
		h, e := parts["households-long"], parts["enterprises-long"]
		switch {
		case h == nil || e == nil:
			b.note = "住户或企（事）业单位中长期贷款余额缺失"
		case *h < 0 || *e < 0:
			return nil, fmt.Errorf("人民币贷款 %s 中长期贷款余额为负", item.Period)
		default:
			// 余额表为亿元、至多两位小数，四舍五入到 0.01 避免浮点误差。
			sum := round2(*h + *e)
			b.value = &sum
		}
		out[item.Period] = b
	}
	return out, nil
}

func loanPoint(balances map[string]loanBalance, period, previous string) LoanPoint {
	p := LoanPoint{Point: Point{Period: period}, PreviousPeriod: previous}
	current, ok := balances[period]
	if ok {
		p.Balance, p.Source = current.value, current.source
		if !current.at.IsZero() {
			at := current.at
			p.FetchedAt = &at
		}
	}
	prior, priorOK := balances[previous]
	if priorOK {
		p.PreviousBalance = prior.value
	}
	switch {
	case !ok:
		p.Note = "人民银行未返回该月贷款余额"
	case current.value == nil:
		p.Note = current.note
	case previous < LoansEarliestMonth:
		p.Note = "上年同月早于 " + LoansEarliestMonth + "，无贷款余额"
	case !priorOK || prior.value == nil:
		p.Note = "缺少上年同月中长期贷款余额"
	case *prior.value == 0:
		p.Note = "上年同月中长期贷款余额为 0"
	default:
		v := round2((*current.value / *prior.value - 1) * 100)
		p.YoY = &v
	}
	return p
}

// round2 四舍五入到两位小数，保证输出可复现；先在 8 位小数处取整，消除二进制浮点误差（10.075 不会变成 10.07）。
func round2(v float64) float64 { return math.Round(math.Round(v*1e8)/1e6) / 100 }
