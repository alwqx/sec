package macrodata

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// SummaryPoint 是摘要引用的一期观测；Value 为 nil 表示该期缺失，不按零处理。
type SummaryPoint struct {
	Period                 string   `json:"period"`
	EventID                string   `json:"event_id,omitempty"`
	Value                  *float64 `json:"value"`
	Preliminary            *bool    `json:"preliminary,omitempty"`
	DerivedFromPreliminary *bool    `json:"derived_from_preliminary,omitempty"`
}

// SummaryChange 是最新值相对一个基期的变化。Change 为 nil 时 Reason 说明不计算的原因。
// 水平值给出 Change（序列单位）和 Percent（涨跌幅 %）；利率、增速、百分比类给出 Change（百分点）和 BasisPoints；
// 相对指数和扩散指数给出 Change（指数点）。
type SummaryChange struct {
	Base                   *SummaryPoint `json:"base"`
	Change                 *float64      `json:"change"`
	ChangeUnit             string        `json:"change_unit,omitempty"`
	Percent                *float64      `json:"percent,omitempty"`
	BasisPoints            *float64      `json:"basis_points,omitempty"`
	DerivedFromPreliminary bool          `json:"derived_from_preliminary,omitempty"`
	Reason                 string        `json:"reason,omitempty"`
	ReasonText             string        `json:"reason_text,omitempty"`
	Note                   string        `json:"note,omitempty"`
}

// SeriesSummary 是一条序列的最新值、前值和近期窗口变化，全部由观测确定性计算，不补值、不拆分合并期。
type SeriesSummary struct {
	SeriesID    string        `json:"series_id"`
	Frequency   string        `json:"frequency"`
	ChangeKind  string        `json:"change_kind"`
	Window      string        `json:"window"`
	WindowLabel string        `json:"window_label"`
	Latest      *SummaryPoint `json:"latest"`
	Previous    SummaryChange `json:"previous"`
	Recent      SummaryChange `json:"recent"`
	Notes       []string      `json:"notes,omitempty"`
}

// 变化类型：level 水平值，rate 利率/增速/百分比，index_points 相对指数与扩散指数。
const (
	ChangeLevel       = "level"
	ChangeRate        = "rate"
	ChangeIndexPoints = "index_points"
)

// 不计算变化量的原因代码。
const (
	ReasonNoObservation     = "no_observation"
	ReasonAmbiguousPeriod   = "ambiguous_period"
	ReasonCumulativeBasis   = "cumulative_basis"
	ReasonWindowNotCovered  = "window_not_covered"
	ReasonBaselineMissing   = "baseline_missing"
	ReasonBaselineNotFound  = "baseline_not_found"
	ReasonMethodologyBreak  = "methodology_break"
	ReasonNoPreviousEvent   = "no_previous_event"
	ReasonChangeSeries      = "change_series"
	ReasonUnsupportedPeriod = "unsupported_frequency"
)

var summaryReasonTexts = map[string]string{
	ReasonNoObservation:     "查询区间内没有有效观测",
	ReasonAmbiguousPeriod:   "同一所属期有多条有值记录，无法确定唯一值",
	ReasonCumulativeBasis:   "累计口径（年初、财年或月初累计），不同所属期的累计值不相减",
	ReasonChangeSeries:      "本序列是每次事件的调整幅度，不再对调整幅度做差",
	ReasonWindowNotCovered:  "查询区间未覆盖基期，请向前扩大开始所属期",
	ReasonBaselineMissing:   "基期数值缺失，不按零处理",
	ReasonBaselineNotFound:  "基期附近没有观测",
	ReasonMethodologyBreak:  "基期与最新期之间存在不可比统计断点",
	ReasonNoPreviousEvent:   "区间内没有更早的同类事件",
	ReasonUnsupportedPeriod: "不支持的序列频率",
}

// SummaryReasonText 返回原因代码的中文说明。
func SummaryReasonText(reason string) string { return summaryReasonTexts[reason] }

// 日度序列近三月基期最多向前回溯的天数（覆盖长假休市）。
const dailyBaseToleranceDays = 10

var summaryWindows = map[string][2]string{
	"monthly":   {"3_months", "近三月"},
	"quarterly": {"1_quarter", "近一季"},
	"weekly":    {"13_weeks", "近13周"},
	"daily":     {"3_months", "近三月"},
	"event":     {"last_two_events", "最近两次"},
}

// WithSummary 计算全部序列的摘要并写入 Summary，返回 d 本身。
func (d *Dataset) WithSummary() *Dataset {
	if d == nil {
		return nil
	}
	d.Summary = d.Summarize()
	return d
}

// Summarize 按序列顺序返回各序列摘要；没有任何观测的序列也返回，说明区间内无数据。
func (d *Dataset) Summarize() []SeriesSummary {
	bySeries := map[string][]Observation{}
	for _, o := range d.Observations {
		bySeries[o.SeriesID] = append(bySeries[o.SeriesID], o)
	}
	out := make([]SeriesSummary, 0, len(d.Series))
	for _, s := range d.Series {
		out = append(out, d.summarizeSeries(s, bySeries[s.ID]))
	}
	return out
}

// changeKind 按单位和口径决定变化量的表达方式。
func changeKind(s Series) string {
	switch strings.ToLower(s.Unit) {
	case "%", "percent", "百分点", "percentage_points", "basis_points", "基点":
		return ChangeRate
	}
	switch s.Measure {
	case "yoy_index", "mom_index", "qoq_index", "ytd_yoy_index", "diffusion_index":
		return ChangeIndexPoints
	}
	return ChangeLevel
}

func isCumulative(s Series) bool {
	switch s.PeriodBasis {
	case "year-to-date", "fiscal-year-to-date", "month-to-date":
		return true
	}
	return false
}

// isChangeMeasure 判断序列本身是变化量或可正可负的差额（如新增、净额、盈余／赤字、余额差），这类值不计算涨跌幅。
func isChangeMeasure(measure string) bool {
	m := strings.ToLower(measure)
	for _, token := range []string{"change", "flow", "surplus", "deficit", "net_", "balance", "spread"} {
		if strings.Contains(m, token) {
			return true
		}
	}
	return false
}

func point(o Observation) *SummaryPoint {
	return &SummaryPoint{Period: o.Period, EventID: o.EventID, Value: o.Value, Preliminary: o.Preliminary, DerivedFromPreliminary: o.DerivedFromPreliminary}
}

func (p *SummaryPoint) preliminary() bool {
	return p != nil && ((p.Preliminary != nil && *p.Preliminary) || (p.DerivedFromPreliminary != nil && *p.DerivedFromPreliminary))
}

type summaryContext struct {
	d       *Dataset
	s       Series
	obs     []Observation // 按所属期升序，稳定排序
	byKey   map[string][]Observation
	skipJan bool
	notes   []string
}

func (d *Dataset) summarizeSeries(s Series, obs []Observation) SeriesSummary {
	window := summaryWindows[s.Frequency]
	out := SeriesSummary{SeriesID: s.ID, Frequency: s.Frequency, ChangeKind: changeKind(s), Window: window[0], WindowLabel: window[1]}
	obs = slices.Clone(obs)
	slices.SortStableFunc(obs, func(a, b Observation) int { return strings.Compare(a.Period, b.Period) })
	c := &summaryContext{d: d, s: s, obs: obs, byKey: map[string][]Observation{}}
	for _, o := range obs {
		c.byKey[o.Period] = append(c.byKey[o.Period], o)
	}
	if policy, ok := seriesStalenessPolicy(d.Region, s); ok && strings.EqualFold(d.Region, "CN") && s.Frequency == "monthly" {
		c.skipJan = policy.SkipCNJanSingle
	}
	fail := func(reason string) {
		out.Previous = unavailable(reason)
		out.Recent = unavailable(reason)
	}
	if window[0] == "" {
		fail(ReasonUnsupportedPeriod)
		return out
	}
	latestIndex := -1
	for i := len(obs) - 1; i >= 0; i-- {
		if obs[i].Value != nil {
			latestIndex = i
			break
		}
	}
	if latestIndex < 0 {
		fail(ReasonNoObservation)
		return out
	}
	latest := obs[latestIndex]
	if c.valued(latest.Period) > 1 {
		fail(ReasonAmbiguousPeriod)
		return out
	}
	out.Latest = point(latest)
	if c.isMergedJanFeb(latest.Period) {
		c.note("最新期为1—2月合并发布，按一期计，不拆分1月")
	}
	switch s.Frequency {
	case "event":
		base, reason := c.previousEvent(latestIndex)
		out.Previous = c.change(out.Latest, base, reason)
		out.Recent = out.Previous
	case "daily":
		prev, reason := c.previousValued(latestIndex)
		out.Previous = c.change(out.Latest, prev, reason)
		base, reason := c.dailyBase(latest.Period)
		out.Recent = c.change(out.Latest, base, reason)
	default:
		steps := map[string]int{"monthly": 3, "quarterly": 1, "weekly": 13}[s.Frequency]
		prevPeriod := c.stepBack(latest.Period, 1)
		prev, reason := c.exact(prevPeriod)
		out.Previous = c.change(out.Latest, prev, reason)
		if steps == 1 {
			out.Recent = out.Previous
		} else {
			basePeriod := c.stepBack(latest.Period, steps)
			base, reason := c.exact(basePeriod)
			out.Recent = c.change(out.Latest, base, reason)
			if c.skipJan && c.spansMergedJanFeb(basePeriod, latest.Period) {
				out.Recent.Note = joinNote(out.Recent.Note, "1—2月合并期按一期计，窗口跨4个自然月")
			}
		}
	}
	out.Notes = c.notes
	return out
}

func unavailable(reason string) SummaryChange {
	return SummaryChange{Reason: reason, ReasonText: summaryReasonTexts[reason]}
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

func (c *summaryContext) note(text string) {
	if !slices.Contains(c.notes, text) {
		c.notes = append(c.notes, text)
	}
}

func (c *summaryContext) valued(period string) int {
	n := 0
	for _, o := range c.byKey[period] {
		if o.Value != nil {
			n++
		}
	}
	return n
}

// exact 取指定所属期的唯一观测；区间外返回 window_not_covered，区间内无观测或无值返回 baseline_missing。
func (c *summaryContext) exact(period string) (*SummaryPoint, string) {
	if period == "" {
		return nil, ReasonUnsupportedPeriod
	}
	if c.beforeBegin(period) {
		return &SummaryPoint{Period: period}, ReasonWindowNotCovered
	}
	items := c.byKey[period]
	if len(items) == 0 {
		return &SummaryPoint{Period: period}, ReasonBaselineMissing
	}
	if c.valued(period) > 1 {
		return &SummaryPoint{Period: period}, ReasonAmbiguousPeriod
	}
	for _, o := range items {
		if o.Value != nil {
			return point(o), ""
		}
	}
	return point(items[0]), ReasonBaselineMissing
}

// beforeBegin 判断所属期是否早于查询开始；格式与查询区间不同（混合频率）时不判断。
func (c *summaryContext) beforeBegin(period string) bool {
	return len(period) == len(c.d.Begin) && period < c.d.Begin
}

// previousValued 返回最新期之前最近一条有值观测（日度序列跳过休市缺失）。
func (c *summaryContext) previousValued(latestIndex int) (*SummaryPoint, string) {
	latest := c.obs[latestIndex].Period
	for i := latestIndex - 1; i >= 0; i-- {
		o := c.obs[i]
		if o.Value == nil || o.Period == latest {
			continue
		}
		if c.valued(o.Period) > 1 {
			return &SummaryPoint{Period: o.Period}, ReasonAmbiguousPeriod
		}
		return point(o), ""
	}
	return nil, ReasonWindowNotCovered
}

// dailyBase 取最新日三个自然月前当日或之前最近的有值观测，最多回溯 dailyBaseToleranceDays 天。
func (c *summaryContext) dailyBase(latest string) (*SummaryPoint, string) {
	day, err := time.Parse("20060102", latest)
	if err != nil {
		return nil, ReasonUnsupportedPeriod
	}
	target := day.AddDate(0, -3, 0).Format("20060102")
	floor := day.AddDate(0, -3, -dailyBaseToleranceDays).Format("20060102")
	for i := len(c.obs) - 1; i >= 0; i-- {
		o := c.obs[i]
		if o.Period > target || o.Value == nil {
			continue
		}
		if o.Period < floor {
			break
		}
		if c.valued(o.Period) > 1 {
			return &SummaryPoint{Period: o.Period}, ReasonAmbiguousPeriod
		}
		return point(o), ""
	}
	if c.beforeBegin(target) {
		return &SummaryPoint{Period: target}, ReasonWindowNotCovered
	}
	return &SummaryPoint{Period: target}, ReasonBaselineNotFound
}

// previousEvent 返回最新事件之前最近一次同类事件：拍卖按证券类型和期限、政策调整按适用范围区分。
func (c *summaryContext) previousEvent(latestIndex int) (*SummaryPoint, string) {
	latest := c.obs[latestIndex]
	key := c.eventScope(latest.EventID)
	for i := latestIndex - 1; i >= 0; i-- {
		o := c.obs[i]
		if o.Period == latest.Period || c.eventScope(o.EventID) != key {
			continue
		}
		if o.Value == nil {
			return point(o), ReasonBaselineMissing
		}
		// 同一基期日有多条同类有值记录（如同日多次逆回购操作）时无法确定唯一基期。
		same := 0
		for _, other := range c.byKey[o.Period] {
			if other.Value != nil && c.eventScope(other.EventID) == key {
				same++
			}
		}
		if same > 1 {
			return &SummaryPoint{Period: o.Period}, ReasonAmbiguousPeriod
		}
		return point(o), ""
	}
	return nil, ReasonNoPreviousEvent
}

func (c *summaryContext) eventScope(id string) string {
	if id == "" {
		return ""
	}
	for _, e := range c.d.Events {
		if e.ID == id {
			return "auction:" + e.SecurityType + "|" + e.Term
		}
	}
	for _, e := range c.d.PolicyEvents {
		if e.ID == id {
			return "policy:" + e.ScopeType + "|" + e.Scope
		}
	}
	return ""
}

// isMergedJanFeb 判断月度序列的 2 月是否代表 1—2 月合并期：序列声明 1 月不单独发布，且当年 1 月没有有值观测。
func (c *summaryContext) isMergedJanFeb(period string) bool {
	if !c.skipJan || len(period) != 6 || period[4:] != "02" {
		return false
	}
	return c.valued(period[:4]+"01") == 0
}

func (c *summaryContext) spansMergedJanFeb(base, latest string) bool {
	for _, o := range c.obs {
		if o.Period > base && o.Period <= latest && c.isMergedJanFeb(o.Period) {
			return true
		}
	}
	// 基期区间内没有 2 月观测时按日历检查。
	for p := c.stepBackRaw(latest, 1); p > base; p = c.stepBackRaw(p, 1) {
		if c.isMergedJanFeb(p) {
			return true
		}
	}
	return false
}

func (c *summaryContext) stepBackRaw(period string, n int) string {
	month, err := time.Parse("200601", period)
	if err != nil {
		return ""
	}
	return month.AddDate(0, -n, 0).Format("200601")
}

// stepBack 返回往前 n 期的所属期；1—2 月合并发布时 1 月不是独立的一期。
func (c *summaryContext) stepBack(period string, n int) string {
	switch c.s.Frequency {
	case "quarterly":
		var year, q int
		if _, err := fmt.Sscanf(period, "%4dQ%d", &year, &q); err != nil {
			return ""
		}
		ordinal := year*4 + q - 1 - n
		return fmt.Sprintf("%04dQ%d", ordinal/4, ordinal%4+1)
	case "weekly":
		day, err := time.Parse("20060102", period)
		if err != nil {
			return ""
		}
		return day.AddDate(0, 0, -7*n).Format("20060102")
	case "monthly":
		for range n {
			period = c.stepBackRaw(period, 1)
			if period == "" {
				return ""
			}
			if period[4:] == "01" && c.isMergedJanFeb(period[:4]+"02") {
				period = c.stepBackRaw(period, 1)
			}
		}
		return period
	}
	return ""
}

// breakPeriod 把断点所属期换成序列频率的格式；无法定位时返回空。
func breakPeriod(period, frequency string) string {
	if period == "" {
		return ""
	}
	if validatePeriod(period, frequency) == nil {
		return period
	}
	if (frequency == "daily" || frequency == "weekly" || frequency == "event") && validatePeriod(period, "monthly") == nil {
		return period + "01"
	}
	return ""
}

func (c *summaryContext) hasLocatedBreak(kind string) bool {
	return slices.ContainsFunc(c.s.Breaks, func(b SeriesBreak) bool {
		return !b.Comparable && b.Kind == kind && breakPeriod(b.Period, c.s.Frequency) != ""
	})
}

func round(v float64) float64 { return math.Round(v*1e8) / 1e8 }

// change 计算最新值相对基期的变化；按累计口径、基期缺失、不可比断点的顺序判断是否给数值。
func (c *summaryContext) change(latest, base *SummaryPoint, reason string) SummaryChange {
	out := SummaryChange{Base: base}
	set := func(r string) SummaryChange {
		out.Reason, out.ReasonText = r, summaryReasonTexts[r]
		return out
	}
	if isCumulative(c.s) {
		return set(ReasonCumulativeBasis)
	}
	// 事件型的调整幅度（如降息 -25bp）对上一次调整做差会被误读为方向相反的调整。
	if c.s.Frequency == "event" && isChangeMeasure(c.s.Measure) {
		return set(ReasonChangeSeries)
	}
	if reason != "" {
		return set(reason)
	}
	if base == nil || base.Value == nil {
		return set(ReasonBaselineMissing)
	}
	for _, b := range c.s.Breaks {
		if b.Comparable {
			continue
		}
		p := breakPeriod(b.Period, c.s.Frequency)
		if p == "" {
			// 周期性说明（如每五年基期轮换）已逐期列出同类断点时，由逐期断点拦截，不再重复提示。
			if c.hasLocatedBreak(b.Kind) {
				continue
			}
			c.note("存在未标明所属期的不可比口径说明：" + b.Summary)
			continue
		}
		if base.Period < p && p <= latest.Period {
			out = set(ReasonMethodologyBreak)
			out.ReasonText += "（" + b.Summary + "）"
			return out
		}
	}
	diff := round(*latest.Value - *base.Value)
	out.Change = &diff
	out.DerivedFromPreliminary = latest.preliminary() || base.preliminary()
	switch changeKind(c.s) {
	case ChangeRate:
		switch strings.ToLower(c.s.Unit) {
		case "basis_points", "基点":
			out.ChangeUnit = "basis_points"
		default:
			out.ChangeUnit = "percentage_points"
			bp := round(diff * 100)
			out.BasisPoints = &bp
		}
	case ChangeIndexPoints:
		out.ChangeUnit = "index_points"
	default:
		out.ChangeUnit = c.s.Unit
		switch {
		case isChangeMeasure(c.s.Measure):
			out.Note = "变化量或差额序列，不计算涨跌幅"
		case *base.Value <= 0:
			out.Note = "基期非正，不计算涨跌幅"
		case *latest.Value < 0:
			out.Note = "最新值为负，不计算涨跌幅"
		default:
			pct := round((*latest.Value / *base.Value - 1) * 100)
			out.Percent = &pct
		}
	}
	return out
}
