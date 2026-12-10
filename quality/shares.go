package quality

import (
	"fmt"
	"math"
	"strings"
)

// minPercentileYears 是计算估值分位最少需要的年数，太少时分位没有意义。
const minPercentileYears = 5

// flatChange 是可比股数变化在多少个百分点以内算不变，单位 %。
const flatChange = 0.01

// ShareYear 是一个财年的股本与回购。股数单位是股，金额单位是 Currency 的元，比率单位是 %。
type ShareYear struct {
	Year   string   `json:"year"`
	Date   string   `json:"date"`   // 股数统计日
	Shares *float64 `json:"shares"` // 未调整的总股数
	Factor *float64 `json:"factor"` // 之后拆股、送转的累计倍数
	// Adjusted = Shares × Factor，与当前（已知的最近一次拆股、送转之后）的股数同一口径，可以跨年比较。
	Adjusted *float64 `json:"adjusted"`
	// Change 是可比股数相对上一财年的变化；上一财年缺失时为 nil。
	Change *float64 `json:"change"`
	// Direction 是 diluted（增加，稀释）、shrunk（减少，缩股）或 flat（不变），Change 为 nil 时为空。
	Direction    string   `json:"direction,omitempty"`
	Buyback      *float64 `json:"buyback"`
	BuybackPrice *float64 `json:"buyback_price"`
	// PE = 市值 ÷ 归母净利润（利润不为正时为 nil），PB = 市值 ÷ 归母股东权益，市值见 Year.MarketCap。
	PE *float64 `json:"pe"`
	PB *float64 `json:"pb"`
	// PEPercentile、PBPercentile 是这一年的 PE、PB 在面板各年中的分位：不高于它的年份占比。有效年份少于 5 年时为 nil。
	PEPercentile *float64 `json:"pe_percentile"`
	PBPercentile *float64 `json:"pb_percentile"`
}

// ShareEvent 是一次拆股、合股或送转。Ratio 是股数的倍数，比如 1 拆 4 是 4，每 10 股送转 5 股是 1.5。
type ShareEvent struct {
	Date   string  `json:"date"`
	Kind   string  `json:"kind"` // split（拆股）、reverse_split（合股）、bonus（送转）
	Ratio  float64 `json:"ratio"`
	Detail string  `json:"detail"`
}

// BuybackProgram 是一次 A 股回购方案（东方财富回购数据）。金额、股数是截至最新进展的已回购数。
type BuybackProgram struct {
	NoticeDate string   `json:"notice_date"` // 首次公告日
	StartDate  string   `json:"start_date"`
	EndDate    string   `json:"end_date"` // 回购期限截止日
	Date       string   `json:"date"`     // 归属财年所用的日期：完成实施取完成日与最新进展日中较早的一天，停止实施取期限截止日与最新进展日中较早的一天，实施中取最新进展日
	FiscalYear string   `json:"fiscal_year"`
	Status     string   `json:"status"`
	Amount     *float64 `json:"amount"`
	Shares     *float64 `json:"shares"`
	AvgPrice   *float64 `json:"avg_price"` // 回购均价 = 金额 ÷ 股数，回购当时的股本口径
	Purpose    string   `json:"purpose"`   // 注销、股权激励或员工持股、其他
}

// ShareChange 是股本变化与回购（巴菲特 1984、1999、2011 年致股东信：回购只在股价低于内在价值时才对留下的股东有利）。
type ShareChange struct {
	FromYear string      `json:"from_year"` // 可比股数的起止财年
	ToYear   string      `json:"to_year"`
	Years    []ShareYear `json:"years"`
	// CAGR 是 FromYear 到 ToYear 可比股数的年复合变化率，Change 是累计变化，单位 %。
	CAGR    *float64     `json:"cagr"`
	Change  *float64     `json:"change"`
	Diluted []string     `json:"diluted"` // 可比股数增加的财年
	Shrunk  []string     `json:"shrunk"`  // 可比股数减少的财年
	Events  []ShareEvent `json:"events"`
	// BuybackTotal 是面板各年回购金额之和，BuybackYears 是有回购的财年。
	BuybackTotal *float64         `json:"buyback_total"`
	BuybackYears []string         `json:"buyback_years"`
	Programs     []BuybackProgram `json:"programs"`
	Rule         string           `json:"rule"`
	BuybackRule  string           `json:"buyback_rule"`
	Note         string           `json:"note,omitempty"`
	Notes        []string         `json:"notes"`
}

// shareChange 计算股本变化与回购。panel 按财年升序。
func shareChange(panel []Year, in Input) ShareChange {
	s := ShareChange{Years: make([]ShareYear, 0, len(panel)), Diluted: []string{}, Shrunk: []string{}, Events: []ShareEvent{}, Programs: []BuybackProgram{},
		BuybackYears: []string{}, Notes: append([]string{}, in.ShareNotes...)}
	// 只列出影响面板的拆股、送转（第一个财年的统计日之后）和面板财年以来的回购方案。
	firstDate := panel[0].SharesDate
	if firstDate == "" {
		firstDate = panel[0].End
	}
	for _, e := range in.ShareEvents {
		if e.Date > firstDate {
			s.Events = append(s.Events, e)
		}
	}
	for _, p := range in.Programs {
		year := p.FiscalYear
		if year == "" && len(p.NoticeDate) >= 4 {
			year = p.NoticeDate[:4]
		}
		if year >= panel[0].Year {
			s.Programs = append(s.Programs, p)
		}
	}
	for i := range panel {
		y := &panel[i]
		sy := ShareYear{Year: y.Year, Date: y.SharesDate, Shares: y.Shares, Factor: y.ShareFactor, Buyback: y.Buyback, BuybackPrice: y.BuybackPrice}
		if y.Shares != nil && *y.Shares > 0 {
			factor := 1.0
			if y.ShareFactor != nil {
				factor = *y.ShareFactor
			}
			sy.Adjusted = ptr(*y.Shares * factor)
		}
		if y.ParentNetProfit != nil && *y.ParentNetProfit > 0 {
			sy.PE = div(y.MarketCap, y.ParentNetProfit, 1)
		}
		sy.PB = div(y.MarketCap, y.ParentEquity, 1)
		s.Years = append(s.Years, sy)
	}
	for i := 1; i < len(s.Years); i++ {
		prev, cur := s.Years[i-1], &s.Years[i]
		if prev.Adjusted == nil || cur.Adjusted == nil || yearNumber(cur.Year)-yearNumber(prev.Year) != 1 {
			continue
		}
		cur.Change = ptr((*cur.Adjusted / *prev.Adjusted - 1) * 100)
		switch {
		case *cur.Change > flatChange:
			cur.Direction = "diluted"
			s.Diluted = append(s.Diluted, cur.Year)
		case *cur.Change < -flatChange:
			cur.Direction = "shrunk"
			s.Shrunk = append(s.Shrunk, cur.Year)
		default:
			cur.Direction = "flat"
		}
	}
	percentiles(s.Years, func(y *ShareYear) *float64 { return y.PE }, func(y *ShareYear, v *float64) { y.PEPercentile = v })
	percentiles(s.Years, func(y *ShareYear) *float64 { return y.PB }, func(y *ShareYear, v *float64) { y.PBPercentile = v })

	var first, last *ShareYear
	for i := range s.Years {
		if s.Years[i].Adjusted == nil {
			continue
		}
		if first == nil {
			first = &s.Years[i]
		}
		last = &s.Years[i]
	}
	n := 0
	if first != nil {
		n = yearNumber(last.Year) - yearNumber(first.Year)
	}
	if n < 1 {
		s.Note = "可比股数不足 2 个财年，不计算股本变化"
	} else {
		s.FromYear, s.ToYear = first.Year, last.Year
		ratio := *last.Adjusted / *first.Adjusted
		s.Change, s.CAGR = ptr((ratio-1)*100), ptr((math.Pow(ratio, 1/float64(n))-1)*100)
		s.Rule = fmt.Sprintf("%s–%s 可比总股数累计变化 %+.2f%%，年复合 %+.2f%%；股数增加（稀释）的财年：%s；减少（缩股）的财年：%s",
			s.FromYear, s.ToYear, *s.Change, *s.CAGR, listOrNone(s.Diluted), listOrNone(s.Shrunk))
	}

	total, known := 0.0, 0
	for _, y := range s.Years {
		if y.Buyback == nil {
			continue
		}
		known++
		if *y.Buyback > 0 {
			total += *y.Buyback
			s.BuybackYears = append(s.BuybackYears, y.Year)
		}
	}
	if known > 0 {
		s.BuybackTotal = ptr(total)
		parts := []string{}
		for _, y := range s.Years {
			if y.Buyback == nil || *y.Buyback <= 0 {
				continue
			}
			part := y.Year + " 年"
			if y.PEPercentile != nil {
				part += fmt.Sprintf(" PE 分位 %.0f%%", *y.PEPercentile)
			}
			if y.PBPercentile != nil {
				part += fmt.Sprintf(" PB 分位 %.0f%%", *y.PBPercentile)
			}
			if y.PEPercentile == nil && y.PBPercentile == nil {
				part += " 分位缺失"
			}
			parts = append(parts, part)
		}
		s.BuybackRule = fmt.Sprintf("%s 中 %d 个财年有回购", span(panel), len(s.BuybackYears))
		if len(parts) > 0 {
			s.BuybackRule += "：" + strings.Join(parts, "；")
		}
	}
	s.Notes = append(s.Notes, "可比股数 = 未调整股数 × 之后拆股、送转的累计倍数，与当前股本同一口径；增发、配股、可转债转股、股权激励行权和回购注销都会改变可比股数",
		fmt.Sprintf("PE = 市值 ÷ 归母净利润，PB = 市值 ÷ 归母股东权益，市值见逐年数据；分位是这一年的倍数在面板各年中的位置（不高于它的年份占比），有效年份少于 %d 年时不计算。"+
			"这是年末（美股是封面统计日）的时点估值，不是回购期间的平均估值，只作对照", minPercentileYears))
	return s
}

// percentiles 计算各年的倍数在面板中的分位。
func percentiles(years []ShareYear, get func(*ShareYear) *float64, set func(*ShareYear, *float64)) {
	values := []float64{}
	for i := range years {
		if v := get(&years[i]); v != nil {
			values = append(values, *v)
		}
	}
	if len(values) < minPercentileYears {
		return
	}
	for i := range years {
		v := get(&years[i])
		if v == nil {
			continue
		}
		notAbove := 0
		for _, x := range values {
			if x <= *v {
				notAbove++
			}
		}
		set(&years[i], ptr(float64(notAbove)/float64(len(values))*100))
	}
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "无"
	}
	return strings.Join(items, "、")
}

// buybackPurpose 按回购目的的文字归类。
func buybackPurpose(objective string) string {
	switch {
	case strings.Contains(objective, "注销"):
		return "注销"
	case strings.Contains(objective, "激励") || strings.Contains(objective, "员工持股"):
		return "股权激励或员工持股"
	}
	return "其他"
}
