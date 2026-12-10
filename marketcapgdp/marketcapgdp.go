// Package marketcapgdp 计算股票总市值与名义 GDP 之比（常称“巴菲特指标”，出自 2001 年《财富》杂志文章）。
//
// 只做确定性计算并说明口径，不给估值结论或买卖建议。分子、分母的所属期与公布日分别保留：
//   - 中国（月度）：沪深两市月末股票总市值 ÷ 截至该月末已公布的最近四个季度现价 GDP 合计；
//   - 美国（季度）：Z.1 非金融企业公司股票市值（季末）÷ 截至该季度的四个季度名义 GDP 季调折年率均值。
package marketcapgdp

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/nbs"
)

// 缺失原因（Observation.MissingReason）。
const (
	MissingMarketCap = "market_cap_missing"
	MissingGDP       = "gdp_window_incomplete"
)

// 公布日状态，与宏观统一导出 published_date_status 取值一致。
const (
	PublishedConvention = "convention"
	PublishedUnknown    = "unknown"
)

// CNGDPAvailableDay 是季度 GDP 视为已公布的日子：季后第一个月的 25 日。国家统计局在季后首月中旬召开国民经济运行情况
// 新闻发布会首次公布季度 GDP，2023—2026 年官方日程的发布日均不晚于 20 日；取 25 日是保守惯例，避免使用尚未公布的季度。
const CNGDPAvailableDay = 25

// QuarterInput 是 GDP 窗口内的一个季度值。
type QuarterInput struct {
	Period string   `json:"period"`
	Value  *float64 `json:"value"`
}

// GDPWindow 是比值分母：四个连续季度的名义 GDP。
type GDPWindow struct {
	// Begin、End 是窗口首尾季度 YYYYQn。
	Begin string `json:"begin"`
	End   string `json:"end"`
	// Value 是分母：中国为四季现价当季值之和（亿元），美国为四季季调折年率均值（十亿美元）。
	Value    *float64       `json:"value"`
	Quarters []QuarterInput `json:"quarters"`
	// PublishedDate 是窗口最后一季首次公布的日期（按惯例推定，见 PublishedDateStatus、PublishedDateNote）。
	PublishedDate       *string `json:"published_date"`
	PublishedDateStatus string  `json:"published_date_status"`
	PublishedDateNote   string  `json:"published_date_note"`
}

// MarketCap 是比值分子。
type MarketCap struct {
	// Date 是市值对应的日期 YYYY-MM-DD：中国为月末最后一个交易日，美国为季末日。
	Date                string   `json:"date"`
	Value               *float64 `json:"value"`
	PublishedDate       *string  `json:"published_date"`
	PublishedDateStatus string   `json:"published_date_status"`
	PublishedDateNote   string   `json:"published_date_note"`
	Note                string   `json:"note,omitempty"`
}

// Observation 是一期比值。
type Observation struct {
	// Period 是比值所属期：中国 YYYYMM（月末），美国 YYYYQn（季末）。
	Period    string    `json:"period"`
	MarketCap MarketCap `json:"market_cap"`
	GDP       GDPWindow `json:"gdp"`
	// Ratio 是总市值 ÷ GDP × 100（%）；分子或分母缺失时为 null。
	Ratio *float64 `json:"ratio_percent"`
	// PublishedDate 是分子、分母都已公布的日期（取两者较晚者）；任一未知时为 null。
	PublishedDate       *string `json:"published_date"`
	PublishedDateStatus string  `json:"published_date_status"`
	Status              string  `json:"status"`
	MissingReason       string  `json:"missing_reason,omitempty"`
	Note                string  `json:"note,omitempty"`
}

// Source 是一条输入序列的来源说明。
type Source struct {
	Name      string    `json:"name"`
	Publisher string    `json:"publisher"`
	URL       string    `json:"url"`
	FetchedAt time.Time `json:"fetched_at,omitempty"`
}

// Result 是一段所属期的总市值/GDP。
type Result struct {
	Region        string        `json:"region"`
	Frequency     string        `json:"frequency"`
	Begin         string        `json:"begin"`
	End           string        `json:"end"`
	MarketCapUnit string        `json:"market_cap_unit"`
	GDPUnit       string        `json:"gdp_unit"`
	Numerator     string        `json:"numerator"`
	Denominator   string        `json:"denominator"`
	Alignment     string        `json:"alignment"`
	DataVersion   string        `json:"data_version"`
	Sources       []Source      `json:"sources"`
	Observations  []Observation `json:"observations"`
	Note          string        `json:"note"`
}

const (
	cnNumerator   = "上交所、深交所官网公布的月末股票市价总值之和（亿元；含 B 股与存托凭证，北交所暂不计入）"
	cnDenominator = "国家统计局现价 GDP 最近四个季度当季值之和（亿元）"
	cnAlignment   = "按公布日对齐：分子取该月最后一个交易日收盘后的总市值；分母取截至该日已公布的最近四个季度，季度 GDP 视为在季后第一个月 25 日公布（官方首次公布多在 15—20 日），尚未到该日的季度不使用，避免前视偏差"
	usNumerator   = "美联储 Z.1 金融账户非金融企业部门公司股票负债（市值，NCBEILQ027S，季末，百万美元换算为十亿美元）"
	usDenominator = "BEA 名义 GDP（GDP）最近四个季度季调折年率的均值（十亿美元）"
	usAlignment   = "按所属期对齐：分子取季末市值，分母取截至同一季度的四个季度；两者在 FRED 中都没有逐期公布日期，公布日标记为未知，不能直接用于按公布日的回测"
	dataVersion   = "current_visible_revision"
	ratioNote     = "比值只描述股票总市值相对经济规模的事实，不构成估值结论或投资建议。"
	revisionNote  = "均为查询时可见的最新修订值，历史期次可能已被修订，不是当时可知的数值（point-in-time）。"
)

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

func quarterOrdinal(period string) (int, error) {
	if len(period) != 6 || period[4] != 'Q' || period[5] < '1' || period[5] > '4' {
		return 0, fmt.Errorf("无效季度 %q", period)
	}
	year, err := strconv.Atoi(period[:4])
	if err != nil {
		return 0, fmt.Errorf("无效季度 %q", period)
	}
	return year*4 + int(period[5]-'1'), nil
}

func quarterPeriod(ordinal int) string { return fmt.Sprintf("%04dQ%d", ordinal/4, ordinal%4+1) }

// cnLatestAvailableQuarter 返回在 asOf（北京时间日期）时已公布的最近一季：季后第一个月 CNGDPAvailableDay 日起视为已公布。
func cnLatestAvailableQuarter(asOf time.Time) int {
	// 当前日期所在季度的上一季在本季第一个月 25 日后可用；否则再往前一季。
	current := asOf.Year()*4 + (int(asOf.Month())-1)/3
	previous := current - 1
	firstMonth := time.Month((current%4)*3 + 1)
	if asOf.Month() == firstMonth && asOf.Day() < CNGDPAvailableDay {
		return previous - 1
	}
	return previous
}

// CNGDPQuarterRange 返回计算 begin—end 月份比值所需的 GDP 季度范围（含窗口回溯三季）。
func CNGDPQuarterRange(begin, end string) (string, string, error) {
	first, err := time.Parse("200601", begin)
	if err != nil {
		return "", "", fmt.Errorf("无效月份 %q", begin)
	}
	last, err := time.Parse("200601", end)
	if err != nil {
		return "", "", fmt.Errorf("无效月份 %q", end)
	}
	// 月初（窗口最早可能的截至日）和月末（最晚）分别给出最早、最晚的季度。
	lo := cnLatestAvailableQuarter(first) - 3
	hi := cnLatestAvailableQuarter(last.AddDate(0, 1, -1))
	return quarterPeriod(lo), quarterPeriod(hi), nil
}

// CN 用月末总市值和现价 GDP 计算月度比值。gdp 须覆盖 CNGDPQuarterRange 给出的季度范围。
func CN(caps *cnexchange.MarketCapResult, gdp *nbs.NominalGDPResult) (*Result, error) {
	if caps == nil || gdp == nil {
		return nil, fmt.Errorf("缺少总市值或 GDP 数据")
	}
	quarters := map[string]*float64{}
	for _, item := range gdp.Observations {
		quarters[item.Period] = item.Value
	}
	result := &Result{Region: "CN", Frequency: "monthly", Begin: caps.Begin, End: caps.End, MarketCapUnit: "亿元", GDPUnit: "亿元", Numerator: cnNumerator, Denominator: cnDenominator, Alignment: cnAlignment, DataVersion: dataVersion, Observations: []Observation{}, Note: ratioNote + "GDP " + revisionNote + caps.Note,
		Sources: []Source{
			{Name: "月度股票市价总值", Publisher: "上海证券交易所", URL: "https://www.sse.com.cn/market/stockdata/overview/monthly/"},
			{Name: "市场总貌（按日）", Publisher: "深圳证券交易所", URL: "https://www.szse.cn/market/overview/index.html"},
			{Name: "国内生产总值（现价）当季值", Publisher: "国家统计局", URL: "https://data.stats.gov.cn/"},
		}}
	if len(gdp.Series) > 0 {
		result.Sources[2].FetchedAt = gdp.Series[0].FetchedAt
	}
	for _, item := range caps.Observations {
		month, err := time.Parse("200601", item.Period)
		if err != nil {
			return nil, fmt.Errorf("无效月份 %q", item.Period)
		}
		obs := Observation{Period: item.Period, Status: "available"}
		asOf := month.AddDate(0, 1, -1)
		cap := MarketCap{Date: item.TradeDate, Value: item.Total, Note: item.Note}
		if item.TradeDate != "" {
			if day, err := time.Parse("2006-01-02", item.TradeDate); err == nil {
				asOf = day
			}
			date := item.TradeDate
			cap.PublishedDate, cap.PublishedDateStatus = &date, PublishedConvention
			cap.PublishedDateNote = "交易所在交易日收盘后公布当日市场统计，公布日取月末最后一个交易日"
		} else {
			cap.PublishedDateStatus, cap.PublishedDateNote = PublishedUnknown, "未取得月末交易日"
		}
		obs.MarketCap = cap
		obs.GDP = cnWindow(quarters, cnLatestAvailableQuarter(asOf))
		finish(&obs)
		result.Observations = append(result.Observations, obs)
	}
	return result, nil
}

func cnWindow(quarters map[string]*float64, last int) GDPWindow {
	window := GDPWindow{Begin: quarterPeriod(last - 3), End: quarterPeriod(last), Quarters: []QuarterInput{}}
	sum, complete := 0.0, true
	for q := last - 3; q <= last; q++ {
		value := quarters[quarterPeriod(q)]
		window.Quarters = append(window.Quarters, QuarterInput{Period: quarterPeriod(q), Value: value})
		if value == nil {
			complete = false
			continue
		}
		sum += *value
	}
	if complete {
		v := round(sum, 1)
		window.Value = &v
	}
	// 窗口最后一季的首次公布日按惯例取季后第一个月 25 日。
	year, quarter := last/4, last%4
	release := time.Date(year, time.Month(quarter*3+4), CNGDPAvailableDay, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	window.PublishedDate, window.PublishedDateStatus = &release, PublishedConvention
	window.PublishedDateNote = "季度 GDP 首次公布日按惯例取季后第一个月 25 日（国家统计局 2023—2026 年日程均不晚于 20 日）；数值为当前可见修订值，年度核实修订可能晚于该日"
	return window
}

// finish 计算比值、公布日与状态。
func finish(obs *Observation) {
	switch {
	case obs.MarketCap.Value == nil:
		obs.Status, obs.MissingReason = "missing", MissingMarketCap
		obs.Note = "总市值缺失，不计算比值"
		if obs.MarketCap.Note != "" {
			obs.Note += "：" + obs.MarketCap.Note
		}
	case obs.GDP.Value == nil:
		obs.Status, obs.MissingReason = "missing", MissingGDP
		obs.Note = fmt.Sprintf("%s—%s 四个季度的 GDP 不全，不计算比值", obs.GDP.Begin, obs.GDP.End)
	default:
		ratio := round(*obs.MarketCap.Value / *obs.GDP.Value * 100, 2)
		obs.Ratio = &ratio
	}
	obs.PublishedDateStatus = PublishedUnknown
	if obs.MarketCap.PublishedDate != nil && obs.GDP.PublishedDate != nil && obs.MarketCap.PublishedDateStatus != PublishedUnknown && obs.GDP.PublishedDateStatus != PublishedUnknown {
		date := *obs.MarketCap.PublishedDate
		if *obs.GDP.PublishedDate > date {
			date = *obs.GDP.PublishedDate
		}
		obs.PublishedDate, obs.PublishedDateStatus = &date, PublishedConvention
	}
}

// USQuarterRange 返回计算 begin—end 季度比值所需的 GDP 季度范围（窗口回溯三季）。
func USQuarterRange(begin, end string) (string, string, error) {
	lo, err := quarterOrdinal(begin)
	if err != nil {
		return "", "", err
	}
	if _, err := quarterOrdinal(end); err != nil {
		return "", "", err
	}
	return quarterPeriod(lo - 3), end, nil
}

// US 用 Z.1 非金融企业股票市值与名义 GDP 计算季度比值，所属期 begin—end（YYYYQn，含端点）。
func US(data *fred.EquityGDPResult, begin, end string) (*Result, error) {
	if data == nil {
		return nil, fmt.Errorf("缺少 FRED 数据")
	}
	lo, err := quarterOrdinal(begin)
	if err != nil {
		return nil, err
	}
	hi, err := quarterOrdinal(end)
	if err != nil {
		return nil, err
	}
	if lo > hi {
		return nil, fmt.Errorf("开始季度不能晚于截至季度")
	}
	equity, gdp := map[string]*float64{}, map[string]*float64{}
	for _, row := range data.EquityRows {
		equity[row.Period] = row.Value
	}
	for _, row := range data.GDPRows {
		gdp[row.Period] = row.Value
	}
	result := &Result{Region: "US", Frequency: "quarterly", Begin: begin, End: end, MarketCapUnit: "十亿美元", GDPUnit: "十亿美元（季调折年率四季均值）", Numerator: usNumerator, Denominator: usDenominator, Alignment: usAlignment, DataVersion: dataVersion, Observations: []Observation{},
		Note: ratioNote + "Z.1 与 GDP " + revisionNote + "分子只含美国非金融企业（不含银行、保险等金融企业），按市值计入上市与非上市股权，与交易所上市公司总市值口径不同；在美上市的外国公司不计入。",
		Sources: []Source{
			{Name: data.Equity.ID + " " + data.Equity.Title, Publisher: data.Equity.Publisher, URL: "https://fred.stlouisfed.org/series/" + data.Equity.ID, FetchedAt: data.Equity.FetchedAt},
			{Name: data.GDP.ID + " " + data.GDP.Title, Publisher: data.GDP.Publisher, URL: "https://fred.stlouisfed.org/series/" + data.GDP.ID, FetchedAt: data.GDP.FetchedAt},
		}}
	for q := lo; q <= hi; q++ {
		period := quarterPeriod(q)
		year, quarter := q/4, q%4
		obs := Observation{Period: period, Status: "available"}
		cap := MarketCap{Date: time.Date(year, time.Month(quarter*3+4), 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), PublishedDateStatus: PublishedUnknown,
			PublishedDateNote: "Z.1 金融账户按季发布（通常在季后约 10 周），FRED CSV 不含逐期公布日期，不估算"}
		if v := equity[period]; v != nil {
			billion := round(*v/1000, 3)
			cap.Value = &billion
		} else {
			cap.Note = "Z.1 尚未发布该季的非金融企业股票市值（通常在季后约 10 周发布）"
			if period < "1951Q4" {
				cap.Note = "Z.1 该季没有非金融企业股票市值（1951 年第四季度以前只有年末值）"
			}
		}
		obs.MarketCap = cap
		window := GDPWindow{Begin: quarterPeriod(q - 3), End: period, Quarters: []QuarterInput{}, PublishedDateStatus: PublishedUnknown,
			PublishedDateNote: "BEA 名义 GDP 为当前可见修订值，FRED CSV 不含逐期公布日期，不估算"}
		sum, complete := 0.0, true
		for k := q - 3; k <= q; k++ {
			value := gdp[quarterPeriod(k)]
			window.Quarters = append(window.Quarters, QuarterInput{Period: quarterPeriod(k), Value: value})
			if value == nil {
				complete = false
				continue
			}
			sum += *value
		}
		if complete {
			v := round(sum/4, 3)
			window.Value = &v
		}
		obs.GDP = window
		finish(&obs)
		result.Observations = append(result.Observations, obs)
	}
	return result, nil
}
