package macrodata

import (
	"fmt"
	"strings"
	"time"
)

// StalenessPolicy 显式声明一个宏观指标的发布频率、常规发布滞后窗口（天）、第四季度特殊滞后及豁免标记。
// 所有 67 个目录指标及各序列均须在此表中显式声明，避免依赖隐式默认分支或序列 ID 子串猜测。
type StalenessPolicy struct {
	Frequency       string
	LagDays         int
	Q4LagDays       int
	SkipCNJanSingle bool
	// SkipCNDecJanFebSingle 表示单月序列在 12 月（年度稿仅公布全年累计）、1 月及 2 月（1—2 月合并期）无单月值，预期最新所属期回退至上年 11 月。
	SkipCNDecJanFebSingle bool
	// QuarterEndMonths 表示月度序列只在 3、6、9、12 月有官方值，预期最新所属期只取季末月份。
	QuarterEndMonths bool
	Exempt           bool
}

var indicatorStalenessPolicies = map[string]StalenessPolicy{
	// CN（30 个目录指标及其细分 Series.Indicator）
	"cn:gdp":                     {Frequency: "quarterly", LagDays: 35},
	"cn:industrial":              {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:pmi":                     {Frequency: "monthly", LagDays: 7},
	"cn:nonmanufacturing-pmi":    {Frequency: "monthly", LagDays: 7},
	"cn:rail-freight":            {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:power-generation":        {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:electricity-consumption": {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:keqiang":                 {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true, SkipCNDecJanFebSingle: true},
	"cn:cpi":                     {Frequency: "monthly", LagDays: 30},
	"cn:core-cpi":                {Frequency: "monthly", LagDays: 30},
	"cn:ppi":                     {Frequency: "monthly", LagDays: 30},
	"cn:unemployment":            {Frequency: "monthly", LagDays: 30},
	"cn:retail":                  {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:household":               {Frequency: "quarterly", LagDays: 35},
	"cn:investment":              {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:property":                {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:enterprise":              {Frequency: "monthly", LagDays: 42, SkipCNJanSingle: true},
	"cn:money":                   {Frequency: "monthly", LagDays: 30},
	"cn:m1":                      {Frequency: "monthly", LagDays: 30},
	"cn:m2":                      {Frequency: "monthly", LagDays: 30},
	"cn:financing":               {Frequency: "monthly", LagDays: 30},
	"cn:loans":                   {Frequency: "monthly", LagDays: 30},
	"cn:deposits":                {Frequency: "monthly", LagDays: 30},
	"cn:lpr":                     {Frequency: "monthly", LagDays: 5},
	"cn:reverse-repo":            {Frequency: "event", Exempt: true},
	"cn:reverse-repo-history":    {Frequency: "event", Exempt: true},
	"cn:rrr":                     {Frequency: "event", Exempt: true},
	"cn:treasury":                {Frequency: "daily", LagDays: 14},
	"cn:fiscal":                  {Frequency: "monthly", LagDays: 30, SkipCNJanSingle: true},
	"cn:trade":                   {Frequency: "monthly", LagDays: 30},
	"cn:goods-trade":             {Frequency: "monthly", LagDays: 30},
	"cn:services-trade":          {Frequency: "monthly", LagDays: 42, SkipCNJanSingle: true},
	// 月末总市值在月末交易日收盘后即可得，留出节假日顺延的余量。
	"cn:market-cap-gdp": {Frequency: "monthly", LagDays: 10},

	// US（37 个目录指标及其细分 Series.Indicator）
	"us:gdp":                   {Frequency: "quarterly", LagDays: 45},
	"us:industrial-production": {Frequency: "monthly", LagDays: 28},
	"us:capacity-utilization":  {Frequency: "monthly", LagDays: 28},
	"us:cpi":                   {Frequency: "monthly", LagDays: 28},
	"us:core-cpi":              {Frequency: "monthly", LagDays: 28},
	"us:pce":                   {Frequency: "monthly", LagDays: 40},
	"us:core-pce":              {Frequency: "monthly", LagDays: 40},
	"us:payrolls":              {Frequency: "monthly", LagDays: 28},
	"us:unemployment":          {Frequency: "monthly", LagDays: 28},
	"us:participation":         {Frequency: "monthly", LagDays: 28},
	"us:earnings":              {Frequency: "monthly", LagDays: 28},
	"us:weekly-hours":          {Frequency: "monthly", LagDays: 28},
	"us:initial-claims":        {Frequency: "weekly", LagDays: 14},
	"us:continued-claims":      {Frequency: "weekly", LagDays: 21},
	"us:real-pce":              {Frequency: "monthly", LagDays: 40},
	"us:real-income":           {Frequency: "monthly", LagDays: 40},
	"us:equipment-investment":  {Frequency: "quarterly", LagDays: 45},
	"us:housing-starts":        {Frequency: "monthly", LagDays: 28},
	"us:building-permits":      {Frequency: "monthly", LagDays: 28},
	"us:housing":               {Frequency: "monthly", LagDays: 40},
	"us:new-sales":             {Frequency: "monthly", LagDays: 40},
	"us:existing-sales":        {Frequency: "monthly", LagDays: 40},
	"us:house-price":           {Frequency: "quarterly", LagDays: 70},
	"us:corporate-profits":     {Frequency: "quarterly", LagDays: 70, Q4LagDays: 95},
	"us:business-inventories":  {Frequency: "monthly", LagDays: 55},
	"us:new-orders":            {Frequency: "monthly", LagDays: 55},
	"us:money":                 {Frequency: "monthly", LagDays: 40},
	"us:m2":                    {Frequency: "monthly", LagDays: 40},
	"us:bank-credit":           {Frequency: "monthly", LagDays: 28},
	"us:lending-standards":     {Frequency: "quarterly", LagDays: 15},
	"us:debt-service":          {Frequency: "quarterly", LagDays: 105},
	"us:target-rate":           {Frequency: "event", Exempt: true},
	"us:effr":                  {Frequency: "daily", LagDays: 10},
	"us:treasury":              {Frequency: "daily", LagDays: 10},
	"us:fiscal":                {Frequency: "monthly", LagDays: 28},
	"us:debt":                  {Frequency: "daily", LagDays: 10},
	"us:treasury-debt":         {Frequency: "daily", LagDays: 10},
	"us:debt-cash":             {Frequency: "daily", LagDays: 10},
	"us:treasury-debt-cash":    {Frequency: "daily", LagDays: 10},
	"us:auctions":              {Frequency: "event", LagDays: 14},
	"us:treasury-auctions":     {Frequency: "event", LagDays: 14},
	"us:trade":                 {Frequency: "monthly", LagDays: 55},
	"us:exports":               {Frequency: "monthly", LagDays: 55},
	"us:imports":               {Frequency: "monthly", LagDays: 55},
	"us:trade-balance":         {Frequency: "monthly", LagDays: 55},
	"us:real-trade":            {Frequency: "quarterly", LagDays: 45},
	"us:real-exports":          {Frequency: "quarterly", LagDays: 45},
	"us:real-imports":          {Frequency: "quarterly", LagDays: 45},
	"us:real-net-exports":      {Frequency: "quarterly", LagDays: 45},
	// Z.1 金融账户在季后约 10 周发布（第四季度在次年 3 月中旬前后）。
	"us:market-cap-gdp": {Frequency: "quarterly", LagDays: 80},
}

// CatalogStalenessPolicy 查询目录指标 (region, command) 的显式过期策略；用于回归断言全部 67 个指标均已配置。
func CatalogStalenessPolicy(region, command string) (StalenessPolicy, bool) {
	key := strings.ToLower(strings.TrimSpace(region)) + ":" + strings.ToLower(strings.TrimSpace(command))
	policy, ok := indicatorStalenessPolicies[key]
	return policy, ok
}

func seriesStalenessPolicy(region string, s Series) (StalenessPolicy, bool) {
	reg := strings.ToLower(strings.TrimSpace(region))
	ind := strings.ToLower(strings.TrimSpace(s.Indicator))
	if policy, ok := indicatorStalenessPolicies[reg+":"+ind]; ok {
		return applyMeasureOverrides(policy, s), true
	}
	// 子分项指标形如 pmi.manufacturing、loans.total、treasury.10y、goods-trade.partner.exports，取顶级指标名查表。
	if dot := strings.IndexByte(ind, '.'); dot > 0 {
		if policy, ok := indicatorStalenessPolicies[reg+":"+ind[:dot]]; ok {
			return applyMeasureOverrides(policy, s), true
		}
	}
	return StalenessPolicy{}, false
}

func applyMeasureOverrides(policy StalenessPolicy, s Series) StalenessPolicy {
	// 中国工业增加值季调环比取自官方文字稿，较发布库同比稍晚，且单月1月正常发布（不适用1—2月合并豁免）。
	if s.ID == "cn.industrial.mom_percent" {
		policy.LagDays = 42
		policy.SkipCNJanSingle = false
	}
	// 住户存款官方同比只在季度货币政策执行报告公布季末值；2016Q2—2026Q3 各期在季末后 40—58 天公布，留 60 天窗口。
	if s.Indicator == "deposits.households" && s.Measure == "reported_yoy_percent" {
		policy.LagDays = 60
		policy.QuarterEndMonths = true
	}
	// 国家能源局全社会用电量年度稿（12月）与部分年份 1—2 月合并稿不公布单月值，单月序列在 12—2 月窗口回退至上年 11 月。
	if (s.Indicator == "electricity-consumption" || strings.HasPrefix(s.Indicator, "electricity-consumption.")) && s.PeriodBasis == "month" {
		policy.SkipCNDecJanFebSingle = true
	}
	// 克强指数默认口径下合成值随最晚分项（全社会用电量 12 月只发布全年累计，1、2 月常合并）缺失，回退至上年 11 月；
	// 发电量口径在 Dataset.seriesStalenessPolicy 中切换为仅跳过 1 月单月。
	// 分项沿用各自来源的空缺规律：贷款逐月有值，铁路货运量与发电量 1 月合并发布，全社会用电量保留 12—2 月回退。
	switch s.Indicator {
	case "keqiang.medium-long-term-loans":
		policy.SkipCNDecJanFebSingle, policy.SkipCNJanSingle = false, false
	case "keqiang.rail-freight", "keqiang.power-generation":
		policy.SkipCNDecJanFebSingle, policy.SkipCNJanSingle = false, true
	}
	// 美国非农历史首次/第二次/第三次公布值档案分别随初值、次月修正、隔月修正收录。
	switch s.Measure {
	case "monthly_change_first_release":
		policy.LagDays = 45
	case "monthly_change_second_release":
		policy.LagDays = 70
	case "monthly_change_third_release":
		policy.LagDays = 100
	}
	return policy
}

func (d *Dataset) seriesStalenessPolicy(s Series) (StalenessPolicy, bool) {
	policy, ok := seriesStalenessPolicy(d.Region, s)
	if !ok {
		return policy, false
	}
	// 发电量口径（--power-proxy generation）下三项分项 12 月均有单月值，合成值在 12 月不回退至 11 月，仅保留 1 月合并豁免。
	if s.Indicator == "keqiang" && d.hasSeriesIndicator("keqiang.power-generation") {
		policy.SkipCNDecJanFebSingle, policy.SkipCNJanSingle = false, true
	}
	return policy, true
}

func (d *Dataset) hasSeriesIndicator(indicator string) bool {
	for i := range d.Series {
		if strings.EqualFold(strings.TrimSpace(d.Series[i].Indicator), indicator) {
			return true
		}
	}
	return false
}

// EvaluateStaleness 按指定参考时刻（零值时采用当前真实墙钟时间 time.Now().UTC()）计算各序列与顶层的数据过期标记。
// 仅当查询区间覆盖了按序列频率与显式滞后策略推算出的预期最新所属期（Begin <= Expected <= End），
// 且该序列最新可用观测早于该预期所属期时，才标记 stale=true：
//   - 纯历史切片查询不会误标过期；
//   - 即使命中较早缓存，仍按当前真实墙钟时间检出滞后，不会被旧缓存的 fetched_at 掩盖。
func (d *Dataset) EvaluateStaleness(now time.Time) *Dataset {
	if d == nil {
		return nil
	}
	ref := now
	if ref.IsZero() {
		ref = time.Now().UTC()
	}
	latestBySeries := make(map[string]string, len(d.Series))
	for _, o := range d.Observations {
		if o.Value != nil && o.Period > latestBySeries[o.SeriesID] {
			latestBySeries[o.SeriesID] = o.Period
		}
	}
	datasetStale := false
	for i := range d.Series {
		s := &d.Series[i]
		s.Stale = false
		s.ExpectedLatestPeriod = ""
		if s.stalenessExempt {
			continue
		}
		policy, ok := d.seriesStalenessPolicy(*s)
		if !ok || policy.Exempt {
			continue
		}
		expected := expectedLatestPeriod(d.Region, *s, policy, ref)
		if expected == "" {
			continue
		}
		if d.Begin > expected || d.End < expected {
			continue
		}
		s.ExpectedLatestPeriod = expected
		latest := latestBySeries[s.ID]
		if latest == "" || latest < expected {
			s.Stale = true
			datasetStale = true
		}
	}
	d.Stale = datasetStale
	return d
}

func (d *Dataset) finalize() *Dataset {
	return d.EvaluateStaleness(time.Time{}).ResolvePublication()
}

func expectedLatestPeriod(region string, s Series, policy StalenessPolicy, ref time.Time) string {
	zone := time.UTC
	if strings.EqualFold(region, "CN") {
		zone = time.FixedZone("CST", 8*60*60)
	}
	local := ref.In(zone)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)

	switch s.Frequency {
	case "daily", "event":
		if policy.LagDays <= 0 {
			return ""
		}
		return today.AddDate(0, 0, -policy.LagDays).Format("20060102")

	case "weekly":
		cutoff := today.AddDate(0, 0, -policy.LagDays)
		offset := (int(cutoff.Weekday()) - int(time.Saturday) + 7) % 7
		return cutoff.AddDate(0, 0, -offset).Format("20060102")

	case "monthly":
		firstOfCurrent := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
		for m := firstOfCurrent; m.Year() >= 1900; m = m.AddDate(0, -1, 0) {
			monthEnd := m.AddDate(0, 1, -1)
			if policy.QuarterEndMonths && m.Month()%3 != 0 {
				continue
			}
			if !monthEnd.AddDate(0, 0, policy.LagDays).After(today) {
				if policy.SkipCNDecJanFebSingle {
					switch m.Month() {
					case time.December:
						return time.Date(m.Year(), time.November, 1, 0, 0, 0, 0, time.UTC).Format("200601")
					case time.January, time.February:
						return time.Date(m.Year()-1, time.November, 1, 0, 0, 0, 0, time.UTC).Format("200601")
					}
				}
				if m.Month() == time.January && policy.SkipCNJanSingle {
					return m.AddDate(0, -1, 0).Format("200601")
				}
				return m.Format("200601")
			}
		}

	case "quarterly":
		q := (int(today.Month())-1)/3 + 1
		year := today.Year()
		for ordinal := year*4 + (q - 1); ordinal >= 1900*4; ordinal-- {
			qy, qq := ordinal/4, ordinal%4+1
			quarterEnd := time.Date(qy, time.Month(qq*3)+1, 0, 0, 0, 0, 0, time.UTC)
			lagDays := policy.LagDays
			if qq == 4 && policy.Q4LagDays > 0 {
				lagDays = policy.Q4LagDays
			}
			if !quarterEnd.AddDate(0, 0, lagDays).After(today) {
				return fmt.Sprintf("%04dQ%d", qy, qq)
			}
		}
	}
	return ""
}
