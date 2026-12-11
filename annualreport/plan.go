package annualreport

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/alwqx/sec/provider/cninfo"
)

// 支持识别的经营计划指标键。
const (
	MetricRevenue              = "revenue"
	MetricParentNetProfit      = "parent_net_profit"
	MetricDeductNetProfit      = "deduct_net_profit"
	MetricNetProfit            = "net_profit"
	MetricTotalProfit          = "total_profit"
	MetricOperatingProfit      = "operating_profit"
	MetricFixedAssetInvestment = "fixed_asset_investment"
	MetricRDExpense            = "rd_expense"
	MetricRDInvestment         = "rd_investment"
	MetricNewContracts         = "new_contracts"
)

// 目标表达类型与限定方式。
const (
	KindGrowth      = "growth"
	KindGrowthRange = "growth_range"
	KindAmount      = "amount"
	KindAmountRange = "amount_range"

	ComparatorPoint  = "point"
	ComparatorApprox = "approx"
	ComparatorMin    = "min"
	ComparatorMax    = "max"
	ComparatorRange  = "range"
)

// PlanTarget 是从「经营计划 / 未来发展展望」原文确定性提取的一条量化目标。
// 金额单位已换算为人民币元，增长率单位为 %。
type PlanTarget struct {
	Metric          string   `json:"metric"`
	MetricLabel     string   `json:"metric_label"`
	TargetYear      int      `json:"target_year,omitempty"`
	Kind            string   `json:"kind"`
	Comparator      string   `json:"comparator"`
	RawText         string   `json:"raw_text"`
	TargetAmount    *float64 `json:"target_amount"`
	TargetAmountMin *float64 `json:"target_amount_min,omitempty"`
	TargetAmountMax *float64 `json:"target_amount_max,omitempty"`
	TargetGrowth    *float64 `json:"target_growth"`
	TargetGrowthMin *float64 `json:"target_growth_min,omitempty"`
	TargetGrowthMax *float64 `json:"target_growth_max,omitempty"`
}

// AnnualActuals 是一期年报利润表的实际金额（单位：人民币元）。缺失科目为 nil。
type AnnualActuals struct {
	Year            int      `json:"year"`
	ReportDate      string   `json:"report_date"`
	Revenue         *float64 `json:"revenue"`           // 营业总收入（无则取营业收入）
	OperatingProfit *float64 `json:"operating_profit"`  // 营业利润
	TotalProfit     *float64 `json:"total_profit"`      // 利润总额
	NetProfit       *float64 `json:"net_profit"`        // 净利润（缺失时回退归母净利润并注明）
	ParentNetProfit *float64 `json:"parent_net_profit"` // 归母净利润
	DeductNetProfit *float64 `json:"deduct_net_profit"` // 扣非归母净利润
	RDExpense       *float64 `json:"rd_expense"`        // 研发费用
}

// TargetComparison 是一条经营计划指标与本年财报实际结果的对照。无法计算的数值为 nil，并在 Note 中说明原因。
type TargetComparison struct {
	Metric              string   `json:"metric"`
	MetricLabel         string   `json:"metric_label"`
	ActualMetricLabel   string   `json:"actual_metric_label,omitempty"`
	Kind                string   `json:"kind"`
	Comparator          string   `json:"comparator"`
	RawTarget           string   `json:"raw_target"`
	TargetAmount        *float64 `json:"target_amount"`
	TargetAmountMin     *float64 `json:"target_amount_min,omitempty"`
	TargetAmountMax     *float64 `json:"target_amount_max,omitempty"`
	TargetGrowth        *float64 `json:"target_growth"`
	TargetGrowthMin     *float64 `json:"target_growth_min,omitempty"`
	TargetGrowthMax     *float64 `json:"target_growth_max,omitempty"`
	PrevActual          *float64 `json:"prev_actual"`
	ImpliedTargetAmount *float64 `json:"implied_target_amount,omitempty"`
	ActualAmount        *float64 `json:"actual_amount"`
	ActualGrowth        *float64 `json:"actual_growth"`
	AchievementRate     *float64 `json:"achievement_rate"`
	AmountDiff          *float64 `json:"amount_diff"`
	GrowthDiff          *float64 `json:"growth_diff"`
	Rule                string   `json:"rule"`
	Note                string   `json:"note,omitempty"`
}

// YearPlanComparison 是一个目标年度（TargetYear）的经营计划兑现对照：
// 计划取自上一年度（SourceYear = TargetYear - 1）年报，实际数据取自 TargetYear 年报财务报表。
type YearPlanComparison struct {
	TargetYear            int                `json:"target_year"`
	SourceYear            int                `json:"source_year"`
	SourceDocumentID      string             `json:"source_document_id,omitempty"`
	SourceTitle           string             `json:"source_title,omitempty"`
	SourceDate            string             `json:"source_date,omitempty"`
	SourceURL             string             `json:"source_url,omitempty"`
	PlanHeading           string             `json:"plan_heading,omitempty"`
	PlanStartPage         *int               `json:"plan_start_page"`
	PlanEndPage           *int               `json:"plan_end_page"`
	PlanExcerpt           string             `json:"plan_excerpt,omitempty"`
	ActualReportDate      string             `json:"actual_report_date,omitempty"`
	PrevRevenue           *float64           `json:"prev_revenue"`
	ActualRevenue         *float64           `json:"actual_revenue"`
	ActualRevenueGrowth   *float64           `json:"actual_revenue_growth"`
	PrevParentNetProfit   *float64           `json:"prev_parent_net_profit"`
	ActualParentNetProfit *float64           `json:"actual_parent_net_profit"`
	ActualProfitGrowth    *float64           `json:"actual_profit_growth"`
	Items                 []TargetComparison `json:"items"`
	Notes                 []string           `json:"notes"`
}

// NextYearPlan 是当前所查看年报中披露的「下一年度经营计划」（尚无或分开展示的远期一年计划）。
type NextYearPlan struct {
	ReportYear int          `json:"report_year"`
	TargetYear int          `json:"target_year"`
	SourceURL  string       `json:"source_url,omitempty"`
	Heading    string       `json:"heading,omitempty"`
	StartPage  *int         `json:"start_page"`
	EndPage    *int         `json:"end_page"`
	Excerpt    string       `json:"excerpt,omitempty"`
	Targets    []PlanTarget `json:"targets"`
	Notes      []string     `json:"notes"`
}

// PlanReport 是一家公司的历年经营计划兑现对照汇总结果（供 CLI --plan 和 Desktop 公告栏目共用）。
type PlanReport struct {
	Code           string               `json:"code"`
	Name           string               `json:"name"`
	Currency       string               `json:"currency"`
	RequestedYears int                  `json:"requested_years"`
	Short          bool                 `json:"short"`
	Comparisons    []YearPlanComparison `json:"comparisons"`
	NextPlan       *NextYearPlan        `json:"next_plan,omitempty"`
	Notes          []string             `json:"notes"`
	Disclaimer     string               `json:"disclaimer"`
}

type metricDef struct {
	key     string
	canon   string
	aliases []string
}

// metricDefs 按从长到短排列，避免「扣除非经常性损益后的净利润」先被「净利润」截走。
var metricDefs = []metricDef{
	{MetricDeductNetProfit, "扣非归母净利润", []string{
		"归属于上市公司股东的扣除非经常性损益的净利润",
		"归属于上市公司股东的扣除非经常性损益后的净利润",
		"归属于母公司所有者的扣除非经常性损益的净利润",
		"扣除非经常性损益后的归母净利润",
		"扣除非经常性损益后的净利润",
		"扣除非经常性损益的净利润",
		"扣非归母净利润",
		"扣非后净利润",
		"扣非净利润",
	}},
	{MetricParentNetProfit, "归母净利润", []string{
		"归属于上市公司股东的净利润",
		"归属于母公司股东的净利润",
		"归属于母公司所有者的净利润",
		"归属母公司股东的净利润",
		"归母净利润",
	}},
	{MetricRevenue, "营业总收入", []string{
		"营业总收入",
		"总营业收入",
		"总营收",
		"主营业务收入",
		"营业收入",
		"营收",
	}},
	{MetricTotalProfit, "利润总额", []string{"利润总额", "税前利润"}},
	{MetricOperatingProfit, "营业利润", []string{"营业利润"}},
	{MetricNetProfit, "净利润", []string{"合并净利润", "净利润"}},
	{MetricFixedAssetInvestment, "固定资产投资", []string{"固定资产投资", "基本建设投资", "资本性支出", "资本开支"}},
	{MetricRDExpense, "研发费用", []string{"研发费用"}},
	{MetricRDInvestment, "研发投入", []string{"研发经费投入", "研发投入", "研发支出"}},
	{MetricNewContracts, "新签合同额", []string{"新签合同额", "新签订单额", "新签订单"}},
}

var (
	quotedSpanRe     = regexp.MustCompile(`(?:“[^”]{1,50}”|"[^"]{1,50}"|「[^」]{1,50}」|『[^』]{1,50}』)`)
	baselineYearRe   = regexp.MustCompile(`(?:(?:结合|立足(?:于)?|基于|根据|参考|依托|总结|回顾|复盘|延续|承接|较|比|相比|对比|相对于|与|截至|自|在)\s*(?:19|20)\d{2}\s*(?:年|年度|财年)|(?:19|20)\d{2}\s*年(?:度)?(?:以来|末|底|初|同期|基础上))`)
	yearMentionRe    = regexp.MustCompile(`((?:19|20)\d{2})\s*(?:年|年度|财年|经营)`)
	thousandsCommaRe = regexp.MustCompile(`(\d),(\d{3})`)
	bulletStartRe    = regexp.MustCompile(`^(?:\d+[、.）)]|[（(][一二三四五六七八九十0-9]+[)）]|[一二三四五六七八九十]+、)`)

	growthBasisExpr = `(?:同比|较上(?:一)?年度?|比上(?:一)?年度?|较上年同期|(?:较|比|相比)(?:19|20)\d{2}\s*年(?:度)?|在(?:19|20)\d{2}\s*年(?:度)?基础上)`
	growthRangeRe   = regexp.MustCompile(`^([^0-9%％。；，]{0,16}?` + growthBasisExpr + `?[^0-9%％。；，]{0,12}?)(?:增长|增幅|增速)[^0-9%％。；，]{0,8}?(\d+(?:\.\d+)?)\s*[%％]?\s*(?:[-~～—–]|至|到)\s*(\d+(?:\.\d+)?)\s*[%％]`)
	growthSingleRe  = regexp.MustCompile(`^([^0-9%％。；，]{0,16}?` + growthBasisExpr + `?[^0-9%％。；，]{0,12}?)(?:增长|增幅|增速)(?:率)?(?:为|达|达到|约|在)?\s*(不低于|不少于|超过|高于|约|大约)?\s*(\d+(?:\.\d+)?)\s*[%％]\s*(左右|以上)?`)
	amountRangeRe   = regexp.MustCompile(`^([^0-9%％。；，]{0,14}?)(\d+(?:\.\d+)?)\s*(万亿|亿|万)?(元)?\s*(?:[-~～—–]|至|到)\s*(\d+(?:\.\d+)?)\s*(万亿|亿|万)(元)?`)
	amountSingleRe  = regexp.MustCompile(`^([^0-9%％。；，]{0,14}?)(不低于|不少于|超过|高于|不高于|不超过|约|大约)?\s*(\d+(?:\.\d+)?)\s*(万亿|亿|万)(元)?\s*(左右|以上|以内|以下)?`)
)

// otherSubjectTerms 拦截指标词与数字之间切换到其他业务口径（如「围绕营业收入高质量增长并新增产能100万吨」）的桥接短语。
var otherSubjectTerms = []string{
	"并", "同时", "以及", "此外", "另外", "其中",
	"产能", "产量", "销量", "出货", "交付", "装机", "门店", "网点", "终端",
	"客户", "用户", "员工", "人数", "面积", "市占率", "市场占有率", "市场份额",
	"毛利率", "净利率", "费用率", "资产负债率", "良率", "合格率",
}

// ParsePlanTargets 从经营计划或未来展望文本中确定性提取针对下一年度（reportYear+1）的量化经营目标。
// 只提取有明确阿拉伯数字和单位/百分比的目标；定性表述（如「稳健增长」「两位数增长」）不臆造数字。
func ParsePlanTargets(planText string, reportYear int) []PlanTarget {
	if strings.TrimSpace(planText) == "" {
		return []PlanTarget{}
	}
	targetYear := 0
	if reportYear > 0 {
		targetYear = reportYear + 1
	}

	paragraphs := joinWrappedParagraphs(planText)
	seenMetric := map[string]bool{}
	out := []PlanTarget{}

	for _, para := range paragraphs {
		cleaned := maskOtherYearQuotes(para, targetYear)
		for _, sentence := range splitSentences(cleaned) {
			if isRetrospectiveClause(sentence, reportYear) {
				continue
			}
			// 按句重置年份上下文，避免上一句或上一段的背景年份跨句污染后续无显式年份的经营目标。
			activeYear := 0
			clauses := splitClauses(sentence)
			for _, clause := range clauses {
				clause = strings.TrimSpace(clause)
				if clause == "" {
					continue
				}
				if y := extractClauseYear(clause); y > 0 {
					activeYear = y
				} else if mentionsTargetYearImplicitly(clause) && targetYear > 0 {
					activeYear = targetYear
				} else if reportYear > 0 && activeYear == reportYear && hasForwardPlanVerb(clause) && !isRetrospectiveClause(clause, reportYear) {
					activeYear = targetYear
				}
				if isRetrospectiveClause(clause, reportYear) {
					continue
				}
				if targetYear > 0 && activeYear > 0 && activeYear != targetYear {
					continue
				}
				for _, target := range extractClauseTargets(clause, targetYear) {
					if seenMetric[target.Metric] {
						continue
					}
					seenMetric[target.Metric] = true
					out = append(out, target)
				}
			}
		}
	}
	return out
}

// PlanExcerpt 提取经营计划小节开头的摘要片段（去掉小节标题和「√适用 □不适用」），最多 maxRunes 字。
func PlanExcerpt(text string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 240
	}
	paras := joinWrappedParagraphs(text)
	if len(paras) == 0 {
		return ""
	}
	joined := strings.Join(paras, " ")
	runes := []rune(joined)
	if len(runes) <= maxRunes {
		return joined
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func joinWrappedParagraphs(text string) []string {
	rawLines := strings.Split(text, "\n")
	var paras []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			paras = append(paras, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
	}
	for i, raw := range rawLines {
		line := strings.TrimSpace(raw)
		if line == "" || checkboxLineRe.MatchString(line) || notApplicableRe.MatchString(line) {
			flush()
			continue
		}
		if i == 0 && (planHeadingRe.MatchString(line) || outlookHeadingRe.MatchString(line)) {
			continue
		}
		if cur.Len() > 0 && bulletStartRe.MatchString(line) {
			flush()
		}
		if cur.Len() > 0 {
			prev := cur.String()
			lastRune, _ := utf8.DecodeLastRuneInString(prev)
			firstRune, _ := utf8.DecodeRuneInString(line)
			if isASCIIAlphaNum(lastRune) && isASCIIAlphaNum(firstRune) {
				cur.WriteByte(' ')
			}
		}
		cur.WriteString(line)
		if strings.HasSuffix(line, "。") || strings.HasSuffix(line, "！") || strings.HasSuffix(line, "？") {
			flush()
		}
	}
	flush()
	return paras
}

func isASCIIAlphaNum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// maskOtherYearQuotes 屏蔽引号内带非目标年份的战略口号（如 2023 年报中的“2025年挑战营收150亿”）。
func maskOtherYearQuotes(s string, targetYear int) string {
	if targetYear <= 0 {
		return s
	}
	return quotedSpanRe.ReplaceAllStringFunc(s, func(q string) string {
		m := yearMentionRe.FindStringSubmatch(q)
		if len(m) >= 2 {
			if y, err := strconv.Atoi(m[1]); err == nil && y != targetYear {
				return " "
			}
		}
		return q
	})
}

func splitSentences(para string) []string {
	var out []string
	start := 0
	for i, r := range para {
		if r == '。' || r == '！' || r == '？' {
			end := i + utf8.RuneLen(r)
			if s := strings.TrimSpace(para[start:end]); s != "" {
				out = append(out, s)
			}
			start = end
		}
	}
	if s := strings.TrimSpace(para[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

func splitClauses(sentence string) []string {
	// 先合并数字千分位逗号（如 1,250.5 亿元），避免在千分位处拆句。
	normalized := sentence
	for thousandsCommaRe.MatchString(normalized) {
		normalized = thousandsCommaRe.ReplaceAllString(normalized, "$1$2")
	}
	var out []string
	start := 0
	for i, r := range normalized {
		if r == '；' || r == ';' || r == '，' || r == ',' {
			if s := strings.TrimSpace(normalized[start:i]); s != "" {
				out = append(out, s)
			}
			start = i + utf8.RuneLen(r)
		}
	}
	if s := strings.TrimSpace(normalized[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

func extractClauseYear(clause string) int {
	// 先剥离「结合2024年」「立足2024年」「较2024年」「在2024年基础上」等基期/背景年份短语，
	// 避免将对比基准年误判为目标所属年份。
	stripped := baselineYearRe.ReplaceAllString(clause, " ")
	matches := yearMentionRe.FindAllStringSubmatch(stripped, -1)
	if len(matches) == 0 {
		return 0
	}
	// 取分句中最后一个明确目标年份（如「结合2023经营情况确定2024年目标」取 2024）。
	y, _ := strconv.Atoi(matches[len(matches)-1][1])
	return y
}

func mentionsTargetYearImplicitly(clause string) bool {
	for _, kw := range []string{"今年", "本年", "本年度", "下一年度", "下一年", "新的一年", "新一年", "明年", "全年", "年度经营目标", "主要目标"} {
		if strings.Contains(clause, kw) {
			return true
		}
	}
	return false
}

func hasForwardPlanVerb(clause string) bool {
	for _, kw := range []string{"计划", "预计", "力争", "争取", "目标", "拟"} {
		if strings.Contains(clause, kw) {
			return true
		}
	}
	return false
}

func isRetrospectiveClause(clause string, reportYear int) bool {
	for _, kw := range []string{"报告期内", "本报告期", "上年实现", "去年实现", "已完成", "年初规划"} {
		if strings.Contains(clause, kw) {
			return true
		}
	}
	if reportYear > 0 {
		prefix := strconv.Itoa(reportYear) + "年"
		for _, verb := range []string{"实现", "完成", "达成", "录得"} {
			if strings.Contains(clause, prefix) && strings.Contains(clause, verb) && !strings.Contains(clause, strconv.Itoa(reportYear+1)+"年") {
				return true
			}
		}
	}
	return false
}

type metricHit struct {
	start, end int
	key        string
	label      string
}

func extractClauseTargets(clause string, targetYear int) []PlanTarget {
	var hits []metricHit
	occupied := make([]bool, len(clause))
	for _, def := range metricDefs {
		for _, alias := range def.aliases {
			searchFrom := 0
			for {
				idx := strings.Index(clause[searchFrom:], alias)
				if idx < 0 {
					break
				}
				absStart := searchFrom + idx
				absEnd := absStart + len(alias)
				searchFrom = absEnd
				overlap := false
				for b := absStart; b < absEnd; b++ {
					if occupied[b] {
						overlap = true
						break
					}
				}
				if overlap {
					continue
				}
				for b := absStart; b < absEnd; b++ {
					occupied[b] = true
				}
				hits = append(hits, metricHit{start: absStart, end: absEnd, key: def.key, label: alias})
			}
		}
	}
	if len(hits) == 0 {
		return nil
	}
	// 按在句子中的出现位置排序，每个指标只扫描到下一个指标之前，避免串取后一个指标的数值。
	for i := 0; i < len(hits); i++ {
		for j := i + 1; j < len(hits); j++ {
			if hits[j].start < hits[i].start {
				hits[i], hits[j] = hits[j], hits[i]
			}
		}
	}

	var out []PlanTarget
	for i, h := range hits {
		segEnd := len(clause)
		if i+1 < len(hits) {
			segEnd = hits[i+1].start
		}
		tail := clause[h.end:segEnd]
		fullSeg := strings.TrimSpace(clause[h.start:segEnd])
		if target, ok := matchTargetValue(h, tail, fullSeg, targetYear); ok {
			out = append(out, target)
		}
	}
	return out
}

func matchTargetValue(h metricHit, tail, fullSeg string, targetYear int) (PlanTarget, bool) {
	base := PlanTarget{
		Metric:      h.key,
		MetricLabel: h.label,
		TargetYear:  targetYear,
		RawText:     strings.TrimRight(fullSeg, "。；;，, "),
	}
	// 1. 增长率区间（如「同比增长5%-12%」）
	if m := growthRangeRe.FindStringSubmatch(tail); m != nil && validMetricBridge(m[1], true) {
		lo, err1 := strconv.ParseFloat(m[2], 64)
		hi, err2 := strconv.ParseFloat(m[3], 64)
		if err1 == nil && err2 == nil && lo <= hi && hi <= 1000 {
			base.Kind = KindGrowthRange
			base.Comparator = ComparatorRange
			base.TargetGrowthMin = &lo
			base.TargetGrowthMax = &hi
			return base, true
		}
	}
	// 2. 单一增长率（如「较上年度增长9%左右」「同比增长不低于15%」）
	if m := growthSingleRe.FindStringSubmatch(tail); m != nil && validMetricBridge(m[1], true) {
		val, err := strconv.ParseFloat(m[3], 64)
		if err == nil && val <= 1000 {
			base.Kind = KindGrowth
			base.Comparator = classifyComparator(m[2], m[4])
			base.TargetGrowth = &val
			return base, true
		}
	}
	// 3. 绝对金额区间（如「100-120亿元」「50亿元至60亿元」）
	if loc := amountRangeRe.FindStringSubmatchIndex(tail); loc != nil {
		prefix := submatchStr(tail, loc, 1)
		rest := tail[loc[1]:]
		hasYuan2 := submatchStr(tail, loc, 7) != ""
		if validMetricBridge(prefix, false) && validCurrencySuffix(hasYuan2, rest) {
			v1, err1 := strconv.ParseFloat(submatchStr(tail, loc, 2), 64)
			v2, err2 := strconv.ParseFloat(submatchStr(tail, loc, 5), 64)
			unit1, unit2 := submatchStr(tail, loc, 3), submatchStr(tail, loc, 6)
			if unit1 == "" {
				unit1 = unit2
			}
			if err1 == nil && err2 == nil && unit1 != "" && unit2 != "" {
				lo := v1 * unitMultiplier(unit1)
				hi := v2 * unitMultiplier(unit2)
				if lo > 0 && lo <= hi {
					base.Kind = KindAmountRange
					base.Comparator = ComparatorRange
					base.TargetAmountMin = &lo
					base.TargetAmountMax = &hi
					return base, true
				}
			}
		}
	}
	// 4. 单一绝对金额（如「122亿元左右」「122亿左右」「47.11亿元」）
	if loc := amountSingleRe.FindStringSubmatchIndex(tail); loc != nil {
		prefix := submatchStr(tail, loc, 1)
		rest := tail[loc[1]:]
		hasYuan := submatchStr(tail, loc, 5) != ""
		if validMetricBridge(prefix, false) && validCurrencySuffix(hasYuan, rest) {
			val, err := strconv.ParseFloat(submatchStr(tail, loc, 3), 64)
			if err == nil && val > 0 {
				yuan := val * unitMultiplier(submatchStr(tail, loc, 4))
				base.Kind = KindAmount
				base.Comparator = classifyComparator(submatchStr(tail, loc, 2), submatchStr(tail, loc, 6))
				base.TargetAmount = &yuan
				return base, true
			}
		}
	}
	return PlanTarget{}, false
}

func submatchStr(s string, loc []int, group int) string {
	start, end := loc[2*group], loc[2*group+1]
	if start < 0 || end < 0 {
		return ""
	}
	return s[start:end]
}

// validMetricBridge 校验指标名称与目标数值之间的桥接文本未切换到其他业务主语，
// 且绝对金额目标前不含「增长/增加/下降/减少」等增量表述。
func validMetricBridge(prefix string, allowGrowthWords bool) bool {
	for _, term := range otherSubjectTerms {
		if strings.Contains(prefix, term) {
			return false
		}
	}
	if !allowGrowthWords {
		for _, gw := range []string{"增长", "增幅", "增速", "增加", "减少", "下降", "降幅"} {
			if strings.Contains(prefix, gw) {
				return false
			}
		}
	}
	return true
}

// validCurrencySuffix 校验金额匹配之后紧跟的字符是否为合法人民币金额结尾：
//   - 无论是否带「元」，排除「元/股」「万元/吨」等单价形式；
//   - 省略「元」（如「122亿」「122亿左右」）时，仅允许分句结尾、标点、「人民币」或并列连词，
//     严格拒绝「万吨」「万辆」「万家」「万户」「亿股」「万美元」「亿千瓦时」等非人民币数量。
func validCurrencySuffix(hasYuan bool, rest string) bool {
	trimmed := strings.TrimLeft(rest, " \t")
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "／") || strings.HasPrefix(trimmed, "每") {
		return false
	}
	if hasYuan {
		return true
	}
	if trimmed == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(trimmed)
	if strings.ContainsRune("，,。；;、：:）)】]”\"'’！!？?", r) {
		return true
	}
	for _, allowed := range []string{"人民币", "并", "及", "且", "和", "与"} {
		if strings.HasPrefix(trimmed, allowed) {
			return true
		}
	}
	return false
}

func classifyComparator(prefix, suffix string) string {
	switch {
	case prefix == "不低于" || prefix == "不少于" || prefix == "超过" || prefix == "高于" || suffix == "以上":
		return ComparatorMin
	case prefix == "不高于" || prefix == "不超过" || suffix == "以内" || suffix == "以下":
		return ComparatorMax
	case prefix == "约" || prefix == "大约" || suffix == "左右":
		return ComparatorApprox
	default:
		return ComparatorPoint
	}
}

func unitMultiplier(unit string) float64 {
	switch unit {
	case "万亿":
		return 1e12
	case "亿":
		return 1e8
	case "万":
		return 1e4
	default:
		return 1
	}
}

// CompareYearPlan 将上一年度年报（prevReport，报告期 targetYear-1）中的下一年度经营计划
// 与 targetYear 年报利润表实际数据（actual）及基期（prevActual）逐项确定性对照。
func CompareYearPlan(targetYear int, prevFiling *cninfo.AnnualReportFiling, prevExtracted *ExtractedReport, prevExtractErr error, actual, prevActual *AnnualActuals) YearPlanComparison {
	comp := YearPlanComparison{
		TargetYear: targetYear,
		SourceYear: targetYear - 1,
		Items:      []TargetComparison{},
		Notes:      []string{},
	}
	if prevFiling != nil {
		comp.SourceDocumentID = prevFiling.ID
		comp.SourceTitle = prevFiling.Title
		comp.SourceDate = prevFiling.Date
		comp.SourceURL = prevFiling.URL
	}
	if prevActual != nil {
		comp.PrevRevenue = prevActual.Revenue
		comp.PrevParentNetProfit = prevActual.ParentNetProfit
	}
	if actual != nil {
		comp.ActualReportDate = actual.ReportDate
		comp.ActualRevenue = actual.Revenue
		comp.ActualParentNetProfit = actual.ParentNetProfit
		comp.ActualRevenueGrowth = yoyPct(actual.Revenue, comp.PrevRevenue)
		comp.ActualProfitGrowth = yoyPct(actual.ParentNetProfit, comp.PrevParentNetProfit)
	} else {
		comp.Notes = append(comp.Notes, fmt.Sprintf("%d 年度财务报表尚未披露或暂无数据，实际结果为空。", targetYear))
	}

	switch {
	case prevFiling == nil && prevExtracted == nil:
		comp.Notes = append(comp.Notes, fmt.Sprintf("未找到 %d 年年度报告全文（可能上市时间较短或巨潮未收录），无法提取 %d 年初经营计划。", targetYear-1, targetYear))
		return comp
	case prevExtractErr != nil:
		comp.Notes = append(comp.Notes, fmt.Sprintf("%d 年年度报告章节提取失败：%v", targetYear-1, prevExtractErr))
		return comp
	case prevExtracted == nil:
		comp.Notes = append(comp.Notes, fmt.Sprintf("%d 年年度报告未提取到内容。", targetYear-1))
		return comp
	}

	comp.Notes = append(comp.Notes, prevExtracted.Notes...)
	switch {
	case prevExtracted.Plan != nil:
		comp.PlanHeading = prevExtracted.Plan.Title
		sp, ep := prevExtracted.Plan.StartPage, prevExtracted.Plan.EndPage
		comp.PlanStartPage, comp.PlanEndPage = &sp, &ep
		comp.PlanExcerpt = PlanExcerpt(prevExtracted.Plan.Text, 240)
	case prevExtracted.Outlook != nil:
		comp.PlanHeading = prevExtracted.Outlook.Title
		sp, ep := prevExtracted.Outlook.StartPage, prevExtracted.Outlook.EndPage
		comp.PlanStartPage, comp.PlanEndPage = &sp, &ep
		comp.PlanExcerpt = PlanExcerpt(prevExtracted.Outlook.Text, 240)
	default:
		comp.Notes = append(comp.Notes, fmt.Sprintf("%d 年年度报告未检出“经营计划 / 未来发展展望”小节。", targetYear-1))
		return comp
	}

	if len(prevExtracted.Targets) == 0 {
		comp.Notes = append(comp.Notes, fmt.Sprintf("%d 年年报经营计划为定性工作部署或非数字表述，未披露量化的 %d 年营收或利润数字目标。", targetYear-1, targetYear))
		return comp
	}

	for _, t := range prevExtracted.Targets {
		comp.Items = append(comp.Items, compareSingleTarget(t, targetYear, actual, prevActual))
	}
	return comp
}

func compareSingleTarget(t PlanTarget, targetYear int, actual, prevActual *AnnualActuals) TargetComparison {
	item := TargetComparison{
		Metric:          t.Metric,
		MetricLabel:     t.MetricLabel,
		Kind:            t.Kind,
		Comparator:      t.Comparator,
		RawTarget:       t.RawText,
		TargetAmount:    t.TargetAmount,
		TargetAmountMin: t.TargetAmountMin,
		TargetAmountMax: t.TargetAmountMax,
		TargetGrowth:    t.TargetGrowth,
		TargetGrowthMin: t.TargetGrowthMin,
		TargetGrowthMax: t.TargetGrowthMax,
	}

	curVal, prevVal, actualLabel, unsupportedNote := lookupMetricActuals(t.Metric, actual, prevActual)
	item.ActualMetricLabel = actualLabel
	item.PrevActual = prevVal
	item.ActualAmount = curVal
	item.ActualGrowth = yoyPct(curVal, prevVal)

	if unsupportedNote != "" {
		item.Note = unsupportedNote
		item.Rule = fmt.Sprintf("计划：%s（财报无直接同口径科目，不计算完成率）", formatPlannedSummary(t))
		return item
	}
	if actual == nil || curVal == nil {
		item.Note = fmt.Sprintf("%d 年度财报缺少“%s”实际数据，无法计算兑现差额。", targetYear, actualLabel)
		item.Rule = fmt.Sprintf("计划：%s；%d 年财报实际数据暂缺", formatPlannedSummary(t), targetYear)
		return item
	}

	switch t.Kind {
	case KindGrowth:
		if t.TargetGrowth != nil && prevVal != nil && *prevVal > 0 {
			implied := *prevVal * (1 + *t.TargetGrowth/100)
			item.ImpliedTargetAmount = &implied
		}
		if item.ActualGrowth == nil {
			item.Note = "上一年基期数值缺失或不为正，无法计算实际同比增速。"
			item.Rule = fmt.Sprintf("计划：%s；%d 年实际 %s 为 %s（基期不可比，无法计算同比增速）",
				formatPlannedSummary(t), targetYear, actualLabel, formatYuan(*curVal))
			return item
		}
		diff := *item.ActualGrowth - *t.TargetGrowth
		item.GrowthDiff = &diff
		item.Rule = fmt.Sprintf("计划%s，实际同比 %+.2f%%（较计划值 %+.2f 个百分点；实际 %s %s）",
			formatPlannedSummary(t), *item.ActualGrowth, diff, actualLabel, formatYuan(*curVal))

	case KindGrowthRange:
		if item.ActualGrowth == nil {
			item.Note = "上一年基期数值缺失或不为正，无法计算实际同比增速。"
			item.Rule = fmt.Sprintf("计划：%s；%d 年实际 %s 为 %s（基期不可比，无法计算同比增速）",
				formatPlannedSummary(t), targetYear, actualLabel, formatYuan(*curVal))
			return item
		}
		lo, hi := *t.TargetGrowthMin, *t.TargetGrowthMax
		ag := *item.ActualGrowth
		var posText string
		switch {
		case ag < lo:
			diff := ag - lo
			item.GrowthDiff = &diff
			posText = fmt.Sprintf("低于计划区间下限 %.2f 个百分点", lo-ag)
		case ag > hi:
			diff := ag - hi
			item.GrowthDiff = &diff
			posText = fmt.Sprintf("高于计划区间上限 %.2f 个百分点", ag-hi)
		default:
			zero := 0.0
			item.GrowthDiff = &zero
			posText = "位于计划区间内"
		}
		item.Rule = fmt.Sprintf("计划%s，实际同比 %+.2f%%（%s；实际 %s %s）",
			formatPlannedSummary(t), ag, posText, actualLabel, formatYuan(*curVal))

	case KindAmount:
		targetAmt := *t.TargetAmount
		diff := *curVal - targetAmt
		item.AmountDiff = &diff
		if targetAmt > 0 {
			rate := (*curVal / targetAmt) * 100
			item.AchievementRate = &rate
			item.Rule = fmt.Sprintf("计划%s，实际 %s %s（完成率 %.2f%%，差额 %s）",
				formatPlannedSummary(t), actualLabel, formatYuan(*curVal), rate, formatSignedYuan(diff))
		} else {
			item.Note = "计划目标金额不为正，无法计算完成率。"
			item.Rule = fmt.Sprintf("计划%s，实际 %s %s（差额 %s）",
				formatPlannedSummary(t), actualLabel, formatYuan(*curVal), formatSignedYuan(diff))
		}

	case KindAmountRange:
		lo, hi := *t.TargetAmountMin, *t.TargetAmountMax
		var posText string
		switch {
		case *curVal < lo:
			diff := *curVal - lo
			item.AmountDiff = &diff
			posText = fmt.Sprintf("低于计划区间下限 %s", formatYuan(lo-*curVal))
		case *curVal > hi:
			diff := *curVal - hi
			item.AmountDiff = &diff
			posText = fmt.Sprintf("高于计划区间上限 %s", formatYuan(*curVal-hi))
		default:
			zero := 0.0
			item.AmountDiff = &zero
			posText = "位于计划区间内"
		}
		item.Rule = fmt.Sprintf("计划%s，实际 %s %s（%s）",
			formatPlannedSummary(t), actualLabel, formatYuan(*curVal), posText)
	}
	return item
}

func lookupMetricActuals(metric string, actual, prev *AnnualActuals) (curVal, prevVal *float64, label, unsupportedNote string) {
	pick := func(a *AnnualActuals, fn func(*AnnualActuals) *float64) *float64 {
		if a == nil {
			return nil
		}
		return fn(a)
	}
	switch metric {
	case MetricRevenue:
		return pick(actual, func(a *AnnualActuals) *float64 { return a.Revenue }),
			pick(prev, func(a *AnnualActuals) *float64 { return a.Revenue }),
			"营业总收入", ""
	case MetricParentNetProfit:
		return pick(actual, func(a *AnnualActuals) *float64 { return a.ParentNetProfit }),
			pick(prev, func(a *AnnualActuals) *float64 { return a.ParentNetProfit }),
			"归母净利润", ""
	case MetricDeductNetProfit:
		return pick(actual, func(a *AnnualActuals) *float64 { return a.DeductNetProfit }),
			pick(prev, func(a *AnnualActuals) *float64 { return a.DeductNetProfit }),
			"扣非归母净利润", ""
	case MetricNetProfit:
		// 经营计划只写「净利润」时，优先取合并净利润，数据源未单列合并净利润时用归母净利润并在标签中写明。
		if actual != nil && actual.NetProfit != nil {
			return actual.NetProfit, pick(prev, func(a *AnnualActuals) *float64 { return a.NetProfit }), "净利润", ""
		}
		return pick(actual, func(a *AnnualActuals) *float64 { return a.ParentNetProfit }),
			pick(prev, func(a *AnnualActuals) *float64 { return a.ParentNetProfit }),
			"归母净利润（财报口径）", ""
	case MetricTotalProfit:
		return pick(actual, func(a *AnnualActuals) *float64 { return a.TotalProfit }),
			pick(prev, func(a *AnnualActuals) *float64 { return a.TotalProfit }),
			"利润总额", ""
	case MetricOperatingProfit:
		return pick(actual, func(a *AnnualActuals) *float64 { return a.OperatingProfit }),
			pick(prev, func(a *AnnualActuals) *float64 { return a.OperatingProfit }),
			"营业利润", ""
	case MetricRDExpense:
		return pick(actual, func(a *AnnualActuals) *float64 { return a.RDExpense }),
			pick(prev, func(a *AnnualActuals) *float64 { return a.RDExpense }),
			"研发费用", ""
	case MetricRDInvestment:
		return nil, nil, "研发投入", "年报计划口径为“研发投入”（通常含资本化研发支出），与利润表费用化“研发费用”口径不同，不直接折算完成率。"
	case MetricFixedAssetInvestment:
		return nil, nil, "固定资产投资", "财报无同口径“固定资产投资/基建投资完成额”科目（现金流量表购建长期资产支付的现金为收付实现制且含无形资产，口径不同，不计算完成率）。"
	case MetricNewContracts:
		return nil, nil, "新签合同额", "新签合同额属于经营业务统计指标，不在标准财务三表科目内，无法由财报直接核对。"
	default:
		return nil, nil, metric, "财务报表无同口径指标。"
	}
}

func yoyPct(cur, prev *float64) *float64 {
	if cur == nil || prev == nil || *prev <= 0 {
		return nil
	}
	g := ((*cur - *prev) / *prev) * 100
	if math.IsNaN(g) || math.IsInf(g, 0) {
		return nil
	}
	return &g
}

func formatPlannedSummary(t PlanTarget) string {
	qual := ""
	switch t.Comparator {
	case ComparatorApprox:
		qual = "（原文含“左右/约”）"
	case ComparatorMin:
		qual = "（下限目标）"
	case ComparatorMax:
		qual = "（上限目标）"
	}
	switch t.Kind {
	case KindGrowth:
		if t.TargetGrowth != nil {
			return fmt.Sprintf("%s同比增长 %.2f%%%s", t.MetricLabel, *t.TargetGrowth, qual)
		}
	case KindGrowthRange:
		if t.TargetGrowthMin != nil && t.TargetGrowthMax != nil {
			return fmt.Sprintf("%s同比增长 %.2f%%–%.2f%%", t.MetricLabel, *t.TargetGrowthMin, *t.TargetGrowthMax)
		}
	case KindAmount:
		if t.TargetAmount != nil {
			return fmt.Sprintf("%s %s%s", t.MetricLabel, formatYuan(*t.TargetAmount), qual)
		}
	case KindAmountRange:
		if t.TargetAmountMin != nil && t.TargetAmountMax != nil {
			return fmt.Sprintf("%s %s–%s", t.MetricLabel, formatYuan(*t.TargetAmountMin), formatYuan(*t.TargetAmountMax))
		}
	}
	return t.RawText
}

func formatYuan(v float64) string {
	abs := math.Abs(v)
	switch {
	case abs >= 1e12:
		return fmt.Sprintf("%.2f 万亿元", v/1e12)
	case abs >= 1e8:
		return fmt.Sprintf("%.2f 亿元", v/1e8)
	case abs >= 1e4:
		return fmt.Sprintf("%.2f 万元", v/1e4)
	default:
		return fmt.Sprintf("%.2f 元", v)
	}
}

func formatSignedYuan(v float64) string {
	if v >= 0 {
		return "+" + formatYuan(v)
	}
	return formatYuan(v)
}
