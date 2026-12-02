package eastmoney

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// hkDividendColumns 是港股 F10 分红派息（RPT_HKF10_MAIN_DIVBASIC）用到的列。
const hkDividendColumns = "SECURITY_CODE,NOTICE_DATE,YEAR,REPORT_TYPE,PLAN_EXPLAIN,EX_DIVIDEND_DATE,DIVIDEND_DATE,TRANSFER_END_DATE,IS_BFP"

// hkDividendPageSize 一次取完：抽查的公司（汇丰从 1999 年起、按季派息）不到 100 条。
const hkDividendPageSize = 500

// HKDividend 是一次港股分配，来自东方财富港股 F10 的分红派息。
// 每股金额只在方案文字里，由 Plan 解析：实物分派、送股、红利认股权证等非现金分配没有金额，Amount 为 nil。
type HKDividend struct {
	NoticeDate   string   `json:"notice_date"`          // 公告日期 2026-08-19
	FiscalYear   string   `json:"fiscal_year"`          // 所属财年，如 2026；非 12 月财年按财年结束的年份
	Type         string   `json:"type"`                 // 分配类型：年度分配、中期分配、特别分配、一季度分配等
	Plan         string   `json:"plan"`                 // 方案原文，如 每股派美元0.1元(相当于港币0.784812元(计算值))
	Currency     string   `json:"currency,omitempty"`   // 派息币种：HKD、CNY、USD 等，非现金分配为空
	Amount       *float64 `json:"amount"`               // 每股派息，派息币种
	HKDAmount    *float64 `json:"hkd_amount"`           // 每股派息折合港币；派息币种是港币时等于 Amount
	HKDEstimated bool     `json:"hkd_estimated"`        // 港币金额是东方财富按汇率折算的（计算值），不是公司公告的派息汇率
	Scrip        bool     `json:"scrip"`                // 可选择以股代息
	ExDate       string   `json:"ex_date,omitempty"`    // 除净日，宣派后可能还没确定
	PayDate      string   `json:"pay_date,omitempty"`   // 派息日
	BookClose    string   `json:"book_close,omitempty"` // 截止过户日
}

// hkCurrencies 是方案文字里的币种名称。
var hkCurrencies = map[string]string{
	"港币": "HKD", "港元": "HKD", "人民币": "CNY", "美元": "USD", "英镑": "GBP", "欧元": "EUR",
	"新加坡元": "SGD", "澳元": "AUD", "日元": "JPY", "加元": "CAD",
}

var (
	// hkCashPlan 匹配方案开头的每股现金：每股派美元0.1元。
	hkCashPlan = regexp.MustCompile(`^每股派(港币|港元|人民币|美元|英镑|欧元|新加坡元|澳元|日元|加元)([0-9]+(?:\.[0-9]+)?)元`)
	// hkHKDAmount 匹配折合的港币：相当于港币0.784812元、相等於每股0.3149港元、相当于港币股0.1834元。
	// 要以「相当于」开头，不能匹配汇率说明里的港币（如 汇率港币1.00元:人民币0.81419元）。
	// 第二个分组是紧跟港币金额的「(计算值)」，只有它才表示港币金额是东方财富折算的：
	// 同一方案里其他币种（如英镑）后面的计算值不算。
	hkHKDAmount = []*regexp.Regexp{
		regexp.MustCompile(`相[当等][于於](?:每股)?港币股?([0-9]+(?:\.[0-9]+)?)(?:元|港元)?(\(计算值\))?`),
		regexp.MustCompile(`相[当等][于於](?:每股)?([0-9]+(?:\.[0-9]+)?)港元(\(计算值\))?`),
	}
)

// parseHKDividendPlan 从方案文字解析派息币种、每股金额和折合港币，非现金分配返回空币种。
func parseHKDividendPlan(plan string) (currency string, amount, hkd *float64, estimated, scrip bool) {
	scrip = strings.Contains(plan, "以股代息")
	m := hkCashPlan.FindStringSubmatch(plan)
	if m == nil {
		return "", nil, nil, false, scrip
	}
	currency = hkCurrencies[m[1]]
	value, err := strconv.ParseFloat(m[2], 64)
	if err != nil {
		return "", nil, nil, false, scrip
	}
	amount = &value
	if currency == "HKD" {
		return currency, amount, amount, false, scrip
	}
	rest := plan[len(m[0]):]
	for _, re := range hkHKDAmount {
		if hm := re.FindStringSubmatch(rest); hm != nil {
			if v, err := strconv.ParseFloat(hm[1], 64); err == nil {
				hkd = &v
				estimated = hm[2] != ""
				break
			}
		}
	}
	return currency, amount, hkd, estimated, scrip
}

// GetHKDividends 查询港股的已宣派分配，code 是 5 位港股代码，如 00700，按公告日期从新到旧。
// 「未派发或宣派股息」（IS_BFP=1）的记录不返回；没有记录（如港股 ETF）时返回空列表。
func GetHKDividends(ctx context.Context, code string) ([]*HKDividend, error) {
	filter := fmt.Sprintf(`(SECURITY_CODE="%s")(IS_BFP="0")`, code)
	rows, err := datacenterRows(ctx, "RPT_HKF10_MAIN_DIVBASIC", hkDividendColumns, filter, "NOTICE_DATE", hkDividendPageSize)
	if err != nil {
		return nil, err
	}
	out := make([]*HKDividend, 0, len(rows))
	for _, row := range rows {
		plan := rowText(row, "PLAN_EXPLAIN")
		d := &HKDividend{
			NoticeDate: rowDate(row, "NOTICE_DATE"),
			FiscalYear: rowText(row, "YEAR"),
			Type:       rowText(row, "REPORT_TYPE"),
			Plan:       plan,
			ExDate:     hkDate(rowText(row, "EX_DIVIDEND_DATE")),
			PayDate:    hkDate(rowText(row, "DIVIDEND_DATE")),
			BookClose:  hkDate(rowText(row, "TRANSFER_END_DATE")),
		}
		d.Currency, d.Amount, d.HKDAmount, d.HKDEstimated, d.Scrip = parseHKDividendPlan(plan)
		out = append(out, d)
	}
	sortHKDividends(out)
	return out, nil
}

// sortHKDividends 按公告日期从新到旧排序。上游只按公告日期排序，同一天宣派的几条分配（如年度分配和特别分配）
// 顺序不固定，再依次按除净日从新到旧、类型排序，保证每次输出顺序相同。
func sortHKDividends(dividends []*HKDividend) {
	sort.SliceStable(dividends, func(i, j int) bool {
		a, b := dividends[i], dividends[j]
		if a.NoticeDate != b.NoticeDate {
			return a.NoticeDate > b.NoticeDate
		}
		if a.ExDate != b.ExDate {
			return a.ExDate > b.ExDate
		}
		return a.Type < b.Type
	})
}

// hkDate 把分红派息里的日期统一成 2006-01-02：上游混用 2026/09/14 和 2026-09-14 00:00:00。
func hkDate(text string) string {
	if len(text) < 10 {
		return text
	}
	return strings.ReplaceAll(text[:10], "/", "-")
}
