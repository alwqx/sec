// Package corpaction 合并东方财富和新浪的 A 股分红送转记录。valuation 用它核对股息率的数据来源，
// holding 用它生成持有模拟的权益事件。
package corpaction

import (
	"math"
	"sort"
	"strings"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
)

// Event 是东方财富一次已实施、已确定除权除息日的分红送转。每 10 股的现金和送转股数都是当时的股本口径。
type Event struct {
	Report string // 报告期 YYYY-MM-DD
	ExDate string // 除权除息日 YYYY-MM-DD
	Cash   float64
	Ratio  float64
}

// Events 从东方财富的分红记录里取出已实施、有除权除息日的事件，顺序不变。
func Events(plans []*eastmoney.DividendPlan) []Event {
	events := []Event{}
	for _, plan := range plans {
		if plan != nil && plan.Implemented() && plan.ExDate != "" && len(plan.ReportDate) >= 10 {
			events = append(events, Event{plan.ReportDate, plan.ExDate, plan.CashPerTen, plan.StockPerTen})
		}
	}
	return events
}

// CashByDate 按除息日合计东方财富的税前每股现金分红，没有现金的事件不计入。
func CashByDate(events []Event) map[string]float64 {
	cash := map[string]float64{}
	for _, event := range events {
		if event.Cash > 0 {
			cash[event.ExDate] += event.Cash / 10
		}
	}
	return cash
}

// SinaCash 按除息日合计新浪的税前每股现金分红，只取 since（不含）到 until（含）之间已除息的记录；since 为空时不限开始。
// 两边都可能把同一天的常规分红和特别分红分成几行，按除息日合计后再比较。
func SinaCash(check []sina.Dividend, since, until string) map[string]float64 {
	cash := map[string]float64{}
	for _, item := range check {
		if date := strings.TrimSpace(item.DividendedDate); item.Bonus > 0 && len(date) == 10 && date > since && date <= until {
			cash[date] += item.Bonus / 10
		}
	}
	return cash
}

// Mismatch 是新浪有、东方财富缺少或金额不同的一次现金分红，金额是税前每股，当时的股本口径。
type Mismatch struct {
	ExDate    string   `json:"ex_date"`
	Sina      float64  `json:"sina"`
	EastMoney *float64 `json:"east_money"` // 东方财富没有这次分红时为 nil
}

// Mismatches 比较两边按除息日合计的每股现金，列出新浪有、东方财富缺少或相差 0.0005 元以上的除息日，按日期降序。
// 东方财富每个报告期基本只有一条记录，特别分红可能缺失。
func Mismatches(eastMoney, sinaCash map[string]float64) []Mismatch {
	mismatches := []Mismatch{}
	for date, sinaValue := range sinaCash {
		value, ok := eastMoney[date]
		if ok && math.Abs(value-sinaValue) < 0.0005 {
			continue
		}
		mismatch := Mismatch{ExDate: date, Sina: sinaValue}
		if ok {
			v := value
			mismatch.EastMoney = &v
		}
		mismatches = append(mismatches, mismatch)
	}
	sort.Slice(mismatches, func(i, j int) bool { return mismatches[i].ExDate > mismatches[j].ExDate })
	return mismatches
}
