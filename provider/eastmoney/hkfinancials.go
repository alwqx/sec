package eastmoney

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// 港股财报来自东方财富港股 F10 的长表：每个报表项目一行，按报告期 REPORT_DATE 和项目 STD_ITEM_CODE 分组。
// 利润表和资产负债表用原币报表（和公司公告一致）；现金流量表只有折成人民币的 _PC 版本，
// 用同一报告期「_PC 利润表 ÷ 原币利润表」反推期末汇率换回原币。口径见 docs/hk-research.md「财报」一节。
const (
	hkIncomeReport     = "RPT_HKF10_FN_INCOME"
	hkIncomePCReport   = "RPT_HKF10_FN_INCOME_PC"
	hkBalanceReport    = "RPT_HKF10_FN_BALANCE"
	hkCashFlowPCReport = "RPT_HKF10_FN_CASHFLOW_PC"

	hkPeriodColumns = "SECURITY_NAME_ABBR,REPORT_DATE,START_DATE,REPORT,CURRENCY_CODE,CURRENCY,ACCOUNT_STANDARD,FISCAL_YEAR,ORG_TYPE"
	hkItemColumns   = "REPORT_DATE,STD_ITEM_CODE,ITEM_NAME,AMOUNT"
	hkPCColumns     = "REPORT_DATE,STD_ITEM_CODE,STD_ITEM_NAME,AMOUNT"

	// hkPeriodItem 是用来列出报告期的项目：各类公司（一般企业、银行、保险、其他金融）的利润表都有。
	hkPeriodItem = "股东应占溢利"
	// hkPageSize 一次取完所选报告期的全部项目：资产负债表每期约 55 项，最多 hkMaxPeriods 期加 TTM 用到的几期不到 3000 行。
	// 返回整页时可能还有下一页，按失败处理，不静默少数据。
	hkPageSize = 5000
	// hkMaxPeriods 是一次最多查询的报告期数，Limit 为 0 或更大时按它截断。
	hkMaxPeriods = 40
	// hkPeriodPageSize 足够列出全部报告期：腾讯从 2001 年起约 100 期。
	hkPeriodPageSize = 500
)

// ErrHKNoFinancials 表示东方财富没有这只港股的财务报表，比如港股 ETF、人民币柜台（如 80700，财报按港币柜台查询）。
var ErrHKNoFinancials = errors.New("东方财富没有这只港股的财务报表")

// HKStatement 是港股的一张报表。
type HKStatement string

const (
	HKIncome   HKStatement = "income"
	HKBalance  HKStatement = "balance"
	HKCashFlow HKStatement = "cashflow"
)

// HKStatements 是全部报表，按利润表、资产负债表、现金流量表排列。
var HKStatements = []HKStatement{HKIncome, HKBalance, HKCashFlow}

// Name 返回报表的中文名。
func (s HKStatement) Name() string {
	switch s {
	case HKIncome:
		return "利润表"
	case HKBalance:
		return "资产负债表"
	case HKCashFlow:
		return "现金流量表"
	}
	return string(s)
}

// HKPeriodFilter 把 annual、halfyear、q1、q3、all 换成 REPORT 的期间代码，all 是空字符串；不认识时 ok 为 false。
func HKPeriodFilter(text string) (period string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "", "annual":
		return "FY", true
	case "halfyear":
		return "Q6", true
	case "q1":
		return "Q1", true
	case "q3":
		return "Q9", true
	case "all":
		return "", true
	}
	return "", false
}

// hkPeriodNames 是 REPORT 期间代码的中文名：数值都是财年内累计，Q6 是财年前 6 个月，Q9 是前 9 个月。
var hkPeriodNames = map[string]string{"Q1": "一季报", "Q6": "中报", "Q9": "三季报", "FY": "年报"}

// hkOrgTypes 是 ORG_TYPE 的公司类型，和 A 股的 company_type 同名。003 是券商、交易所等其他金融机构。
var hkOrgTypes = map[string]string{"001": "bank", "002": "insurance", "003": "financial", "004": "general"}

// HKLine 是报表的一行。Key 是东方财富的标准项目代码，Label 是项目名（同一代码以最新一期的名称为准）。
type HKLine struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	PerShare bool   `json:"per_share,omitempty"` // 每股盈利等每股金额，其他行是金额
}

// HKPeriod 是一个报告期。数值是财年内累计（资产负债表是期末值），用 Currency 列报。
type HKPeriod struct {
	ReportDate   string `json:"report_date"`          // 报告期末 2026-09-30
	StartDate    string `json:"start_date,omitempty"` // 财年第一天，资产负债表为空
	Report       string `json:"report"`               // 东方财富的期间，如 2027/Q6
	FiscalYear   int    `json:"fiscal_year"`          // 财年，按财年结束的年份（阿里巴巴截至 2026-03-31 是 2026）
	FiscalPeriod string `json:"fiscal_period"`        // Q1、Q6、Q9、FY
	Label        string `json:"label"`                // 显示用，如 FY2027 中报
	Currency     string `json:"currency"`             // 列报币种代码 CNY、HKD、USD
	CurrencyName string `json:"currency_name"`        // 列报币种中文名
	Standard     string `json:"standard"`             // 会计准则，如 国际会计准则、香港会计准则、美国会计准则
	// Rate 只用于现金流量表：东方财富把原币折成人民币用的期末汇率（1 单位列报币种 = Rate 元人民币），由利润表反推，
	// 用它换回原币；列报币种是人民币时为空。
	Rate *float64 `json:"rate,omitempty"`
	// CNY 表示现金流量表没能换回原币（这一期没有可比的利润表），金额是人民币，Currency 为 CNY。
	CNY    bool                `json:"cny,omitempty"`
	Values map[string]*float64 `json:"values"`
}

// HKTTM 是最近十二个月（TTM）：最新一期累计 + 上一财年年报 − 上一财年同期累计。
// 上年同期缺失（新上市、改财年、币种变化）时不拼不同长度的期间，退回最近年报，Fallback 为 true。
type HKTTM struct {
	End      string              `json:"end"`      // TTM 截止日，即所用最新一期的报告期末
	Basis    string              `json:"basis"`    // 计算方式，如 FY2026 三季报 + FY2025 年报 − FY2025 三季报
	Fallback bool                `json:"fallback"` // 退回了最近年报
	Values   map[string]*float64 `json:"values"`
}

// HKReport 是一张报表，Periods 从新到旧。TTM 只有利润表和现金流量表有，算不出时为空。
type HKReport struct {
	Statement HKStatement `json:"statement"`
	Lines     []HKLine    `json:"lines"`
	Periods   []*HKPeriod `json:"periods"`
	TTM       *HKTTM      `json:"ttm,omitempty"`
}

// Value 返回 values 里第一个存在的项目，按项目名查找，比如营业收入在一般企业叫营运收入、在银行叫经营收入总额。
func (r *HKReport) Value(values map[string]*float64, labels ...string) *float64 {
	for _, label := range labels {
		for _, line := range r.Lines {
			if line.Label == label {
				if v := values[line.Key]; v != nil {
					return v
				}
			}
		}
	}
	return nil
}

// Period 返回报告期末为 date 的一期，没有时返回 nil。
func (r *HKReport) Period(date string) *HKPeriod {
	for _, p := range r.Periods {
		if p.ReportDate == date {
			return p
		}
	}
	return nil
}

// HKFinancials 是一只港股的财务报表。Currency、Standard 取最新一期，个别公司历史上换过列报币种或会计准则，以各期的为准。
type HKFinancials struct {
	Code          string      `json:"code"` // 5 位港股代码 00700
	Name          string      `json:"name"`
	OrgType       string      `json:"org_type"`        // general、bank、insurance、financial（券商、交易所等）
	FiscalYearEnd string      `json:"fiscal_year_end"` // 财年截止日，如 12-31、3-31
	Currency      string      `json:"currency"`
	CurrencyName  string      `json:"currency_name"`
	Standard      string      `json:"standard"`
	Statements    []*HKReport `json:"statements"`
}

// Statement 返回一张报表，没有请求时返回 nil。
func (f *HKFinancials) Statement(s HKStatement) *HKReport {
	for _, r := range f.Statements {
		if r.Statement == s {
			return r
		}
	}
	return nil
}

// HKFinancialsReq 是 GetHKFinancials 的参数。
type HKFinancialsReq struct {
	Code       string        // 5 位港股代码，如 00700
	Statements []HKStatement // 留空时三张报表都取
	Period     string        // REPORT 的期间代码（见 HKPeriodFilter），空字符串是全部报告期
	Limit      int           // 最多几期，从新到旧；0 或超过 40 时按 40 期
}

// hkPeriodInfo 是报告期列表里的一期。
type hkPeriodInfo struct {
	HKPeriod
	orgType, fiscalYearEnd, name string
}

// GetHKFinancials 查询港股财务报表：原币利润表、资产负债表，以及从人民币换回原币的现金流量表，并计算利润表和现金流量表的 TTM。
// 没有财务报表时返回 ErrHKNoFinancials。
func GetHKFinancials(ctx context.Context, req *HKFinancialsReq) (*HKFinancials, error) {
	secu := fmt.Sprintf(`(SECUCODE="%s.HK")`, req.Code)
	rows, err := datacenterRows(ctx, hkIncomeReport, hkPeriodColumns, secu+fmt.Sprintf(`(ITEM_NAME="%s")`, hkPeriodItem), "REPORT_DATE", hkPeriodPageSize)
	if err != nil {
		return nil, err
	}
	periods := hkPeriodList(rows)
	if len(periods) == 0 {
		return nil, ErrHKNoFinancials
	}
	statements := req.Statements
	if len(statements) == 0 {
		statements = HKStatements
	}

	limit := req.Limit
	if limit <= 0 || limit > hkMaxPeriods {
		limit = hkMaxPeriods
	}
	selected := make([]*hkPeriodInfo, 0)
	for _, p := range periods {
		if req.Period == "" || p.FiscalPeriod == req.Period {
			selected = append(selected, p)
		}
		if len(selected) == limit {
			break
		}
	}
	dates := map[string]bool{}
	for _, p := range selected {
		dates[p.ReportDate] = true
	}
	needsFlow := false
	for _, s := range statements {
		needsFlow = needsFlow || s != HKBalance
	}
	if needsFlow {
		for _, date := range hkTTMDates(periods) {
			dates[date] = true
		}
	}

	out := &HKFinancials{Code: req.Code, Name: periods[0].name, OrgType: periods[0].orgType, FiscalYearEnd: periods[0].fiscalYearEnd,
		Currency: periods[0].Currency, CurrencyName: periods[0].CurrencyName, Standard: periods[0].Standard}
	if len(dates) == 0 {
		// 所选期间没有数据（比如只发中报和年报的公司没有一季报），照样返回空报表。
		for _, s := range statements {
			out.Statements = append(out.Statements, &HKReport{Statement: s, Lines: []HKLine{}, Periods: []*HKPeriod{}})
		}
		return out, nil
	}
	filter := secu + hkDateFilter(dates)

	// 利润表（原币）、资产负债表、现金流量表（人民币）和人民币利润表（反推汇率）并发查询。
	reports := map[string][]map[string]any{}
	needs := map[string]string{}
	for _, s := range statements {
		switch s {
		case HKIncome:
			needs[hkIncomeReport] = hkItemColumns
		case HKBalance:
			needs[hkBalanceReport] = hkItemColumns
		case HKCashFlow:
			needs[hkCashFlowPCReport] = hkPCColumns
			needs[hkIncomeReport] = hkItemColumns
			needs[hkIncomePCReport] = hkPCColumns
		}
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for report, columns := range needs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := datacenterRows(ctx, report, columns, filter, "REPORT_DATE", hkPageSize)
			if err == nil && len(rows) >= hkPageSize {
				err = fmt.Errorf("返回 %d 行，超过一页，数据可能不完整", len(rows))
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", report, err))
				return
			}
			reports[report] = rows
		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	byDate := map[string]*hkPeriodInfo{}
	for _, p := range periods {
		byDate[p.ReportDate] = p
	}
	for _, s := range statements {
		var report *HKReport
		switch s {
		case HKIncome:
			report = buildHKReport(s, reports[hkIncomeReport], "ITEM_NAME", byDate, nil)
		case HKBalance:
			report = buildHKReport(s, reports[hkBalanceReport], "ITEM_NAME", byDate, nil)
		case HKCashFlow:
			rates := hkRates(reports[hkIncomeReport], reports[hkIncomePCReport])
			report = buildHKReport(s, reports[hkCashFlowPCReport], "STD_ITEM_NAME", byDate, rates)
		}
		if s != HKBalance {
			report.TTM = hkTTM(report)
		}
		// TTM 用到的报告期不一定在所选期间里，只用来计算。
		kept := make([]*HKPeriod, 0, len(selected))
		for _, p := range selected {
			if period := report.Period(p.ReportDate); period != nil {
				kept = append(kept, period)
			}
		}
		report.Periods = kept
		report.Lines = hkUsedLines(report.Lines, kept, report.TTM)
		out.Statements = append(out.Statements, report)
	}
	return out, nil
}

// hkPeriodList 从报告期列表的行整理出报告期，从新到旧，同一报告期末只保留一行。
func hkPeriodList(rows []map[string]any) []*hkPeriodInfo {
	out := make([]*hkPeriodInfo, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		date := rowDate(row, "REPORT_DATE")
		if date == "" || seen[date] {
			continue
		}
		seen[date] = true
		report := rowText(row, "REPORT")
		year, period := parseHKReport(report)
		p := &hkPeriodInfo{
			HKPeriod: HKPeriod{
				ReportDate: date, StartDate: rowDate(row, "START_DATE"), Report: report, FiscalYear: year, FiscalPeriod: period,
				Label: hkPeriodLabel(year, period), Currency: rowText(row, "CURRENCY_CODE"), CurrencyName: rowText(row, "CURRENCY"),
				Standard: rowText(row, "ACCOUNT_STANDARD"),
			},
			orgType: hkOrgTypes[rowText(row, "ORG_TYPE")], fiscalYearEnd: rowText(row, "FISCAL_YEAR"), name: rowText(row, "SECURITY_NAME_ABBR"),
		}
		if p.orgType == "" {
			p.orgType = "general"
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReportDate > out[j].ReportDate })
	return out
}

// parseHKReport 拆开 2027/Q6 这样的期间：年份是财年结束的年份，期间是 Q1、Q6、Q9、FY。
func parseHKReport(report string) (year int, period string) {
	y, p, ok := strings.Cut(report, "/")
	if !ok {
		return 0, report
	}
	year, _ = strconv.Atoi(y)
	return year, p
}

// hkPeriodLabel 是报告期的显示名，如 FY2027 中报；不认识的期间代码原样显示。
func hkPeriodLabel(year int, period string) string {
	name, ok := hkPeriodNames[period]
	if !ok {
		name = period
	}
	if year == 0 {
		return name
	}
	return fmt.Sprintf("FY%d %s", year, name)
}

// hkDateFilter 是 REPORT_DATE in (...) 条件，日期按顺序排列，便于测试匹配。
func hkDateFilter(dates map[string]bool) string {
	list := make([]string, 0, len(dates))
	for date := range dates {
		list = append(list, "'"+date+"'")
	}
	sort.Strings(list)
	return "(REPORT_DATE in (" + strings.Join(list, ",") + "))"
}

// hkRates 用同一报告期的人民币利润表 ÷ 原币利润表反推期末汇率（1 单位列报币种折多少人民币）。
// 取两边都不为 0 的项目中原币绝对值最大的一项，误差最小；没有可比项目时这一期没有汇率。
func hkRates(original, pc []map[string]any) map[string]float64 {
	type key struct{ date, code string }
	orig := map[key]float64{}
	for _, row := range original {
		if v := RowNumber(row, "AMOUNT"); v != nil && *v != 0 {
			orig[key{rowDate(row, "REPORT_DATE"), rowText(row, "STD_ITEM_CODE")}] = *v
		}
	}
	best := map[string]float64{}
	rates := map[string]float64{}
	for _, row := range pc {
		v := RowNumber(row, "AMOUNT")
		k := key{rowDate(row, "REPORT_DATE"), rowText(row, "STD_ITEM_CODE")}
		o, ok := orig[k]
		if v == nil || *v == 0 || !ok || math.Abs(o) <= best[k.date] {
			continue
		}
		best[k.date] = math.Abs(o)
		rates[k.date] = *v / o
	}
	return rates
}

// buildHKReport 把长表整理成报表。rates 不为 nil 时是现金流量表：金额是人民币，按各期汇率换回原币，
// 没有汇率的期保留人民币并标注 CNY；列报币种本来就是人民币的不换算。
func buildHKReport(s HKStatement, rows []map[string]any, nameColumn string, periods map[string]*hkPeriodInfo, rates map[string]float64) *HKReport {
	report := &HKReport{Statement: s, Lines: []HKLine{}, Periods: []*HKPeriod{}}
	byDate := map[string]*HKPeriod{}
	labels := map[string]string{}
	labelDate := map[string]string{}
	for _, row := range rows {
		date := rowDate(row, "REPORT_DATE")
		info := periods[date]
		code := rowText(row, "STD_ITEM_CODE")
		label := rowText(row, nameColumn)
		if info == nil || code == "" || label == "非运算项目" {
			continue
		}
		period := byDate[date]
		if period == nil {
			copied := info.HKPeriod
			period = &copied
			period.Values = map[string]*float64{}
			if s == HKBalance {
				period.StartDate = ""
			}
			if rates != nil && period.Currency != "CNY" {
				if rate, ok := rates[date]; ok {
					period.Rate = &rate
				} else {
					period.CNY, period.Currency, period.CurrencyName = true, "CNY", "人民币"
				}
			}
			byDate[date] = period
		}
		if date >= labelDate[code] {
			labels[code], labelDate[code] = label, date
		}
		value := RowNumber(row, "AMOUNT")
		if value == nil {
			continue
		}
		v := *value
		if period.Rate != nil {
			v = math.Round(v / *period.Rate)
		}
		period.Values[code] = &v
	}
	for _, p := range byDate {
		report.Periods = append(report.Periods, p)
	}
	sort.Slice(report.Periods, func(i, j int) bool { return report.Periods[i].ReportDate > report.Periods[j].ReportDate })
	for code, label := range labels {
		report.Lines = append(report.Lines, HKLine{Key: code, Label: label, PerShare: strings.Contains(label, "每股")})
	}
	sort.Slice(report.Lines, func(i, j int) bool { return report.Lines[i].Key < report.Lines[j].Key })
	return report
}

// hkUsedLines 只保留所选报告期或 TTM 里有数值的行。
func hkUsedLines(lines []HKLine, periods []*HKPeriod, ttm *HKTTM) []HKLine {
	out := make([]HKLine, 0, len(lines))
	for _, line := range lines {
		used := ttm != nil && ttm.Values[line.Key] != nil
		for _, p := range periods {
			used = used || p.Values[line.Key] != nil
		}
		if used {
			out = append(out, line)
		}
	}
	return out
}

// hkTTMDates 是计算 TTM 可能用到的报告期：最近两个财年的全部报告期和最近一期年报。
// 各报表的报告期不一定相同（汇丰、港交所的现金流量表没有一季报、三季报），每张报表按自己有的报告期计算。
func hkTTMDates(periods []*hkPeriodInfo) []string {
	if len(periods) == 0 {
		return nil
	}
	out := []string{}
	annual := false
	for _, p := range periods {
		if p.FiscalYear >= periods[0].FiscalYear-1 || p.FiscalPeriod == "FY" && !annual {
			out = append(out, p.ReportDate)
		}
		annual = annual || p.FiscalPeriod == "FY"
	}
	return out
}

// hkTTM 按报表自己的报告期（从新到旧）计算 TTM：最新一期是年报时就是年报；否则用上一财年年报和同期，
// 只算三期都有数值的项目。缺上年同期、币种不同或现金流量表某一期没能换回原币时，不拼不同口径的期间，退回最近年报。
// 现金流量表的期末现金是时点数，不相加：TTM 的期末现金取最新一期，期初现金取上年同期的期末现金。
func hkTTM(report *HKReport) *HKTTM {
	periods := report.Periods
	if len(periods) == 0 {
		return nil
	}
	latest := periods[0]
	if latest.FiscalPeriod == "FY" {
		return &HKTTM{End: latest.ReportDate, Basis: latest.Label, Values: latest.Values}
	}
	var annual, prior, fallback *HKPeriod
	for _, p := range periods {
		if p.FiscalPeriod == "FY" && fallback == nil {
			fallback = p
		}
		if p.FiscalYear != latest.FiscalYear-1 || p.Currency != latest.Currency {
			continue
		}
		switch p.FiscalPeriod {
		case "FY":
			annual = p
		case latest.FiscalPeriod:
			prior = p
		}
	}
	if annual != nil && prior != nil && !latest.CNY && !annual.CNY && !prior.CNY {
		values := map[string]*float64{}
		for key, v := range latest.Values {
			a, p := annual.Values[key], prior.Values[key]
			if v == nil || a == nil || p == nil {
				continue
			}
			sum := *v + *a - *p
			values[key] = &sum
		}
		var opening, closing string
		for _, line := range report.Lines {
			switch line.Label {
			case "期初现金":
				opening = line.Key
			case "期末现金":
				closing = line.Key
			}
		}
		if closing != "" {
			values[closing] = latest.Values[closing]
			if opening != "" {
				values[opening] = prior.Values[closing]
			}
		}
		return &HKTTM{End: latest.ReportDate, Basis: fmt.Sprintf("%s + %s − %s", latest.Label, annual.Label, prior.Label), Values: values}
	}
	if fallback == nil || fallback.CNY {
		return nil
	}
	return &HKTTM{End: fallback.ReportDate, Basis: fallback.Label, Fallback: true, Values: fallback.Values}
}
