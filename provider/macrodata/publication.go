package macrodata

import (
	"sort"
	"strings"
	"time"
)

// 观测公布日状态（Observation.PublishedDateStatus）。
const (
	// PublishedReported 表示公布日取自来源：发布稿、报告元数据、公告时间或拍卖记录等。
	PublishedReported = "reported"
	// PublishedConvention 表示公布日按序列公开的发布惯例从数据本身推定（如收益率曲线估值日当日发布、
	// EFFR 与 DTS 次一营业日发布），依据写在 published_date_note 中。
	PublishedConvention = "convention"
	// PublishedUnknown 表示来源没有可靠的公布日；不按发布日程估算，原因写在 published_date_note 中。
	PublishedUnknown = "unknown"
	// PublishedNotApplicable 表示观测没有数值（缺失或并入合并发布期），不存在需要对齐的公布日。
	PublishedNotApplicable = "not_applicable"
)

// 公布日规则（PublicationPolicy.Rule）。
const (
	// RuleSource 只采用来源给出的 published_date / published_at；来源缺失时标记为未知。
	RuleSource = "source"
	// RuleSameDay 按惯例取所属日当日为公布日（日度收益率曲线收盘后发布）。
	RuleSameDay = "same_day"
	// RuleNextObservation 取查询结果中下一个所属日（即下一营业日）为公布日；窗口内最后一天未知。
	RuleNextObservation = "next_observation"
	// RuleAuctionDate 取观测关联拍卖事件的拍卖日为公布日。
	RuleAuctionDate = "auction_date"
	// RuleAsOfDate 按惯例取观测的 as_of_date（如月末最后一个交易日，当日收盘后公布）为公布日；缺少时未知。
	RuleAsOfDate = "as_of_date"
)

// 可得时点依据（Observation.AvailableAtBasis）：说明 available_at 如何得出，供跨资产对齐判断公布当日收盘前是否可用。
const (
	// AvailablePublishedAt 表示来源给出了公布时刻（published_at），available_at 即该时刻。
	AvailablePublishedAt = "published_at"
	// AvailableReleaseTime 表示按序列公开的发布惯例时刻推定（如 EFFR 美东 9:00、DTS 美东 16:00），依据见 publication_basis。
	AvailableReleaseTime = "release_time"
	// AvailableEndOfDay 表示只知道公布日、不知道时刻，保守按公布日发布机构当地 23:59:59 计：公布当日发布机构所在市场收盘前不视为可得（对其他时区的市场按绝对时刻比较，如北京时间 23:59:59 早于美东当日收盘）。
	AvailableEndOfDay = "end_of_day"
)

// PublicationPolicy 显式声明一个宏观指标观测公布日的取得方式。
// Basis 描述规则依据（写入 Series.PublicationBasis）；UnknownReason 是来源缺失或无法推定时写入观测的原因。
// ReleaseTime 是按惯例推定公布日时的当地发布时刻 HH:MM（Zone 时区）；为空时只知道日期，可得时点按当日结束计。
type PublicationPolicy struct {
	Rule          string
	Zone          string
	Basis         string
	UnknownReason string
	ReleaseTime   string
	// calendar 把来源没有逐期日期的序列关联到官方发布日历（release_calendar.go），按序列修订口径取实际发布日。
	calendar calendarRule
}

const (
	reasonNBSDatabase    = "国家统计局数据库（data.stats.gov.cn）接口只返回数值，不返回逐期发布日期；不按发布日程表估算"
	reasonFRED           = "FRED 图表 CSV 只提供当前可见修订值，不含逐期首次公布或修订公布日期；该序列未接入发布机构的发布日历，不估算"
	reasonBLS            = "BLS Public Data API 只返回当前可见修订值，不返回逐期发布日期；不按 BLS 发布日程估算"
	reasonPBCReport      = "该期数值来自人民银行年度统计表（逐月滚动更新，无逐月发布日期），或未匹配到带发布日期的人民银行报告"
	reasonMOFCOM         = "商务部数据接口未给出该期发布日期；不按海关或商务部发布日程估算"
	reasonNextMissing    = "下一营业日不在查询结果中，无法从数据确定公布日；最新一期待下一营业日数据发布后可确定，历史窗口可扩大 --end"
	reasonPayrollArchive = "非农历次公布值来自发布档案，档案只保留各次公布的数值，不含发布日期；不按 BLS 发布日程估算"
	basisPayrollArchive  = "非农首次、第二次、第三次公布值发布档案，无发布日期，标记为未知"

	basisNBSDatabase = "国家统计局数据库数值无逐期发布日期，标记为未知；有新闻发布稿的期次取发布稿日期。中国 1—2 月合并发布时，2 月（或 1—2 月累计）观测的公布日为 3 月的合并发布日，1 月不单独发布"
	basisFRED        = "经 FRED 分发的当前可见修订值，无逐期公布日期，且未接入发布机构的发布日历，标记为未知"
	basisBLS         = "BLS API 当前可见修订值，无逐期公布日期，标记为未知"
	basisPBCReport   = "取数值所在人民银行统计数据报告/货币政策执行报告的发布日期（以当前可见值所在文档为准）；年度统计表数值没有逐月发布日期，标记为未知"
	basisPBCNotice   = "取人民银行（或授权的全国银行间同业拆借中心）公告的发布日期或时间"
	basisMOF         = "取财政部财政收支情况发布稿日期；1—2 月合并发布时，2 月累计观测的公布日为合并发布日"
	basisMOFCOM      = "取商务部或海关数据发布日期；来源无日期的期次标记为未知"
	basisNEA         = "取国家能源局全社会用电量发布稿日期或时间；1—2 月合并发布时，2 月累计观测的公布日为合并发布日"
)

var nbsPolicy = PublicationPolicy{Rule: RuleSource, Zone: "Asia/Shanghai", Basis: basisNBSDatabase, UnknownReason: reasonNBSDatabase}
var fredPolicy = PublicationPolicy{Rule: RuleSource, Zone: "America/New_York", Basis: basisFRED, UnknownReason: reasonFRED}
var blsPolicy = PublicationPolicy{Rule: RuleSource, Zone: "America/New_York", Basis: basisBLS, UnknownReason: reasonBLS}
var pbcReportPolicy = PublicationPolicy{Rule: RuleSource, Zone: "Asia/Shanghai", Basis: basisPBCReport, UnknownReason: reasonPBCReport}
var pbcNoticePolicy = PublicationPolicy{Rule: RuleSource, Zone: "Asia/Shanghai", Basis: basisPBCNotice, UnknownReason: "该事件未取得人民银行公告日期"}
var mofcomPolicy = PublicationPolicy{Rule: RuleSource, Zone: "Asia/Shanghai", Basis: basisMOFCOM, UnknownReason: reasonMOFCOM}
var dtsPolicy = PublicationPolicy{Rule: RuleNextObservation, Zone: "America/New_York", Basis: "美国财政部每日国库报表（DTS）在记录日的下一营业日美东 16:00 发布；取查询结果中的下一记录日为公布日（发布当日收盘后可得）", UnknownReason: reasonNextMissing, ReleaseTime: "16:00"}
var auctionPolicy = PublicationPolicy{Rule: RuleAuctionDate, Zone: "America/New_York", Basis: "美国财政部在拍卖日收标后公布拍卖结果；取拍卖记录的拍卖日为公布日（发行规模在更早的公告日已公布，取拍卖日偏保守）", UnknownReason: "观测未关联到带拍卖日的拍卖事件"}

var indicatorPublicationPolicies = map[string]PublicationPolicy{
	// CN
	"cn:gdp":                     nbsPolicy,
	"cn:industrial":              nbsPolicy,
	"cn:pmi":                     nbsPolicy,
	"cn:nonmanufacturing-pmi":    nbsPolicy,
	"cn:rail-freight":            nbsPolicy,
	"cn:power-generation":        nbsPolicy,
	"cn:electricity-consumption": {Rule: RuleSource, Zone: "Asia/Shanghai", Basis: basisNEA, UnknownReason: "该期未匹配到国家能源局发布稿日期"},
	"cn:keqiang":                 {Rule: RuleSource, Zone: "Asia/Shanghai", Basis: "分项沿用来源日期：全社会用电量取国家能源局发布稿时间，铁路货运量、发电量与人民银行年度贷款表无逐期发布日期；合成值由多个来源计算，不推定公布日，标记为未知", UnknownReason: "国家统计局数据库与人民银行年度贷款表不提供逐期发布日期，合成值未对齐各分项公布日，不估算"},
	"cn:cpi":                     nbsPolicy,
	"cn:core-cpi":                nbsPolicy,
	"cn:ppi":                     nbsPolicy,
	"cn:unemployment":            nbsPolicy,
	"cn:retail":                  nbsPolicy,
	"cn:household":               nbsPolicy,
	"cn:investment":              nbsPolicy,
	"cn:property":                nbsPolicy,
	"cn:enterprise":              nbsPolicy,
	"cn:money":                   pbcReportPolicy,
	"cn:m1":                      pbcReportPolicy,
	"cn:m2":                      pbcReportPolicy,
	"cn:financing":               pbcReportPolicy,
	"cn:loans":                   pbcReportPolicy,
	"cn:deposits":                pbcReportPolicy,
	"cn:lpr":                     pbcNoticePolicy,
	"cn:reverse-repo":            pbcNoticePolicy,
	"cn:reverse-repo-history":    pbcNoticePolicy,
	"cn:rrr":                     pbcNoticePolicy,
	"cn:treasury":                {Rule: RuleSameDay, Zone: "Asia/Shanghai", Basis: "中债国债收益率曲线在估值日收盘后发布当日曲线；公布日取估值日（当日收盘后可得）"},
	"cn:fiscal":                  {Rule: RuleSource, Zone: "Asia/Shanghai", Basis: basisMOF, UnknownReason: "该期未匹配到财政部发布稿日期"},
	"cn:trade":                   mofcomPolicy,
	"cn:goods-trade":             mofcomPolicy,
	"cn:services-trade":          mofcomPolicy,
	"cn:market-cap-gdp":          {Rule: RuleAsOfDate, Zone: "Asia/Shanghai", Basis: "交易所在交易日收盘后公布当日市场统计，公布日取月末最后一个交易日（as_of_date）；分母只用该日前按惯例已公布的季度 GDP（季后首月 25 日起），比值在该日收盘后可得", UnknownReason: "未取得月末最后一个交易日"},

	// US
	"us:gdp":                   fredPolicy,
	"us:industrial-production": fredPolicy,
	"us:capacity-utilization":  fredPolicy,
	"us:cpi":                   blsPolicy,
	"us:core-cpi":              blsPolicy,
	"us:pce":                   fredPolicy,
	"us:core-pce":              fredPolicy,
	"us:payrolls":              blsPolicy,
	"us:unemployment":          blsPolicy,
	"us:participation":         blsPolicy,
	"us:earnings":              blsPolicy,
	"us:weekly-hours":          blsPolicy,
	"us:initial-claims":        fredPolicy,
	"us:continued-claims":      fredPolicy,
	"us:real-pce":              fredPolicy,
	"us:real-income":           fredPolicy,
	"us:equipment-investment":  fredPolicy,
	"us:housing-starts":        fredPolicy,
	"us:building-permits":      fredPolicy,
	"us:housing":               fredPolicy,
	"us:new-sales":             fredPolicy,
	"us:existing-sales":        fredPolicy,
	"us:house-price":           fredPolicy,
	"us:corporate-profits":     fredPolicy,
	"us:business-inventories":  fredPolicy,
	"us:new-orders":            fredPolicy,
	"us:money":                 fredPolicy,
	"us:m2":                    fredPolicy,
	"us:bank-credit":           fredPolicy,
	"us:lending-standards":     fredPolicy,
	"us:debt-service":          fredPolicy,
	"us:target-rate":           {Rule: RuleSource, Zone: "America/New_York", Basis: "取美联储声明或执行说明的公告日期与时间", UnknownReason: "该调整未匹配到美联储公告日期"},
	"us:effr":                  {Rule: RuleNextObservation, Zone: "America/New_York", Basis: "纽约联储在交易日的下一营业日美东 9:00 左右发布 EFFR；取查询结果中的下一所属日为公布日（发布当日可得）", UnknownReason: reasonNextMissing, ReleaseTime: "09:00"},
	"us:treasury":              {Rule: RuleSameDay, Zone: "America/New_York", Basis: "美国财政部在每个营业日收盘后发布当日平价收益率曲线；公布日取所属日（当日收盘后可得，可得时点保守按美东 18:00 计）", ReleaseTime: "18:00"},
	"us:fiscal":                fredPolicy,
	"us:debt":                  dtsPolicy,
	"us:treasury-debt":         dtsPolicy,
	"us:debt-cash":             dtsPolicy,
	"us:treasury-debt-cash":    dtsPolicy,
	"us:auctions":              auctionPolicy,
	"us:treasury-auctions":     auctionPolicy,
	"us:trade":                 fredPolicy,
	"us:exports":               fredPolicy,
	"us:imports":               fredPolicy,
	"us:trade-balance":         fredPolicy,
	"us:real-trade":            fredPolicy,
	"us:real-exports":          fredPolicy,
	"us:real-imports":          fredPolicy,
	"us:real-net-exports":      fredPolicy,
	"us:market-cap-gdp":        {Rule: RuleSource, Zone: "America/New_York", Basis: "Z.1 金融账户与 BEA 名义 GDP 经 FRED 分发的当前可见修订值，无逐期公布日期，未接入发布日历，标记为未知", UnknownReason: "FRED 图表 CSV 不含 Z.1 与 GDP 的逐期公布日期（Z.1 通常在季后约 10 周发布），不估算"},
}

// CatalogPublicationPolicy 查询目录指标 (region, command) 的公布日规则；用于回归断言全部目录指标均已配置。
func CatalogPublicationPolicy(region, command string) (PublicationPolicy, bool) {
	key := strings.ToLower(strings.TrimSpace(region)) + ":" + strings.ToLower(strings.TrimSpace(command))
	policy, ok := indicatorPublicationPolicies[key]
	return policy, ok
}

// seriesPublicationPolicy 与过期策略使用相同的键：先查完整 Series.Indicator，再查第一个点号前的顶级指标名。
// 接入发布日历的序列另带 calendar 规则，Basis 改写为日历口径。
func seriesPublicationPolicy(region string, s Series) (PublicationPolicy, bool) {
	policy, ok := baseSeriesPublicationPolicy(region, s)
	if !ok {
		return policy, false
	}
	if rule, ok := seriesCalendarRule(region, s); ok && policy.Rule == RuleSource {
		policy.calendar = rule
		policy.Basis = rule.basis(true)
	}
	return policy, true
}

func baseSeriesPublicationPolicy(region string, s Series) (PublicationPolicy, bool) {
	reg := strings.ToLower(strings.TrimSpace(region))
	ind := strings.ToLower(strings.TrimSpace(s.Indicator))
	if reg == "us" && strings.HasPrefix(s.Measure, "monthly_change_") && strings.HasSuffix(s.Measure, "_release") {
		return PublicationPolicy{Rule: RuleSource, Zone: "America/New_York", Basis: basisPayrollArchive, UnknownReason: reasonPayrollArchive}, true
	}
	if policy, ok := indicatorPublicationPolicies[reg+":"+ind]; ok {
		return policy, true
	}
	if dot := strings.IndexByte(ind, '.'); dot > 0 {
		policy, ok := indicatorPublicationPolicies[reg+":"+ind[:dot]]
		return policy, ok
	}
	return PublicationPolicy{}, false
}

// ResolvePublication 为每个观测确定公布日与状态，并在序列上写明规则依据。
// 来源已给出的 published_date 保留；只有 published_at 时按发布机构所在时区换算日期。
// 不在规则内的序列一律标记为未知，不估算公布日。
func (d *Dataset) ResolvePublication() *Dataset {
	if d == nil {
		return nil
	}
	policies := make(map[string]PublicationPolicy, len(d.Series))
	for i := range d.Series {
		policy, ok := seriesPublicationPolicy(d.Region, d.Series[i])
		if !ok {
			policy = PublicationPolicy{Rule: RuleSource, UnknownReason: "序列未配置公布日规则"}
		}
		d.Series[i].PublicationBasis = policy.Basis
		policies[d.Series[i].ID] = policy
	}
	periods := make([]string, 0, len(d.Observations))
	seen := map[string]bool{}
	for _, o := range d.Observations {
		if !seen[o.Period] {
			seen[o.Period] = true
			periods = append(periods, o.Period)
		}
	}
	sort.Strings(periods)
	auctionDates := make(map[string]string, len(d.Events))
	for _, event := range d.Events {
		auctionDates[event.ID] = event.AuctionDate
	}
	for i := range d.Observations {
		o := &d.Observations[i]
		policy, ok := policies[o.SeriesID]
		if !ok {
			policy = PublicationPolicy{Rule: RuleSource, UnknownReason: "观测引用的序列不在数据集中"}
		}
		resolveObservation(o, policy, periods, auctionDates, d.fetchedAt)
	}
	return d
}

func resolveObservation(o *Observation, policy PublicationPolicy, periods []string, auctionDates map[string]string, fetchedAt time.Time) {
	if o.PublishedDateStatus == PublishedConvention {
		// 推定日期不是来源日期：重复调用时重新推定，不升级为 reported。
		o.PublishedDate = nil
	}
	o.PublishedDateStatus, o.PublishedDateNote = "", nil
	o.AvailableAt, o.AvailableAtBasis = nil, ""
	var calendar calendarResult
	if policy.calendar.enabled() && o.PublishedAt == nil && o.Value != nil {
		// 日历日期确定可复现：重复解析（含反序列化后的导出结果）时日期相同，仍按日历口径写说明与可得时刻；
		// 来源给出的日期与日历不一致时以来源为准。
		asOf := o.FetchedAt
		if asOf == nil && !fetchedAt.IsZero() {
			asOf = &fetchedAt
		}
		calendar = policy.calendar.resolve(o.Period, asOf)
		if calendar.ok && (o.PublishedDate == nil || strings.HasPrefix(*o.PublishedDate, calendar.date)) {
			date := calendar.date
			o.PublishedDate, o.PublishedDateStatus, o.PublishedDateNote = &date, PublishedReported, text(calendar.note)
			if at, ok := releaseTime(date, PublicationPolicy{Zone: policy.Zone, ReleaseTime: calendar.clock}); ok {
				setAvailable(o, at, AvailableReleaseTime)
			} else {
				setAvailable(o, endOfDay(date, policy.Zone), AvailableEndOfDay)
			}
			return
		}
	}
	if o.PublishedDate != nil {
		if date, ok := isoDate(*o.PublishedDate); ok {
			o.PublishedDate, o.PublishedDateStatus = &date, PublishedReported
			if o.PublishedAt != nil && o.PublishedAt.In(zone(policy.Zone)).Format("2006-01-02") == date {
				setAvailable(o, *o.PublishedAt, AvailablePublishedAt)
			} else {
				setAvailable(o, endOfDay(date, policy.Zone), AvailableEndOfDay)
			}
			return
		}
		o.PublishedDate = nil
	}
	if o.PublishedAt != nil {
		date := o.PublishedAt.In(zone(policy.Zone)).Format("2006-01-02")
		o.PublishedDate, o.PublishedDateStatus = &date, PublishedReported
		setAvailable(o, *o.PublishedAt, AvailablePublishedAt)
		return
	}
	if o.Value == nil {
		o.PublishedDateStatus = PublishedNotApplicable
		o.PublishedDateNote = text("该期无数值（缺失或并入合并发布期），不参与按公布日对齐")
		return
	}
	var derived string
	switch policy.Rule {
	case RuleSameDay:
		derived = compactDate(o.Period)
	case RuleNextObservation:
		if index := sort.SearchStrings(periods, o.Period); index+1 < len(periods) {
			derived = compactDate(periods[index+1])
		}
	case RuleAuctionDate:
		if date, ok := isoDate(auctionDates[o.EventID]); ok && o.EventID != "" {
			derived = date
		}
	case RuleAsOfDate:
		if o.AsOfDate != nil {
			if date, ok := isoDate(*o.AsOfDate); ok {
				derived = date
			}
		}
	}
	if derived != "" {
		o.PublishedDate, o.PublishedDateStatus, o.PublishedDateNote = &derived, PublishedConvention, text(policy.Basis)
		if at, ok := releaseTime(derived, policy); ok {
			setAvailable(o, at, AvailableReleaseTime)
		} else {
			setAvailable(o, endOfDay(derived, policy.Zone), AvailableEndOfDay)
		}
		return
	}
	reason := policy.UnknownReason
	if calendar.reason != "" {
		reason = calendar.reason
	}
	o.PublishedDateStatus, o.PublishedDateNote = PublishedUnknown, text(reason)
}

func setAvailable(o *Observation, at time.Time, basis string) {
	at = at.UTC()
	o.AvailableAt, o.AvailableAtBasis = &at, basis
}

// endOfDay 是公布日在发布机构当地的 23:59:59，只知道日期时作为保守的可得时点。
func endOfDay(date, zoneName string) time.Time {
	day, _ := time.ParseInLocation("2006-01-02", date, zone(zoneName))
	return day.Add(24*time.Hour - time.Second)
}

// releaseTime 把惯例发布时刻 HH:MM 落在公布日的当地时间上。
func releaseTime(date string, policy PublicationPolicy) (time.Time, bool) {
	if policy.ReleaseTime == "" {
		return time.Time{}, false
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", date+" "+policy.ReleaseTime, zone(policy.Zone))
	return at, err == nil
}

func isoDate(value string) (string, bool) {
	if len(value) < 10 {
		return "", false
	}
	parsed, err := time.Parse("2006-01-02", value[:10])
	if err != nil || parsed.Format("2006-01-02") != value[:10] {
		return "", false
	}
	return value[:10], true
}

// compactDate 把 YYYYMMDD 所属日转换为 YYYY-MM-DD；月度、季度所属期返回空。
func compactDate(period string) string {
	parsed, err := time.Parse("20060102", period)
	if err != nil || parsed.Format("20060102") != period {
		return ""
	}
	return parsed.Format("2006-01-02")
}

func zone(name string) *time.Location {
	switch name {
	case "Asia/Shanghai":
		return time.FixedZone("CST", 8*60*60)
	case "":
		return time.UTC
	}
	if location, err := time.LoadLocation(name); err == nil {
		return location
	}
	return time.UTC
}
