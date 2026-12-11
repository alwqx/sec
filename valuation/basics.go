package valuation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/utils"
)

// basicsValuationDays 是轻量取数读取的最近交易日数：只用最新一天，多取几天防止最新一行缺收盘价。
const basicsValuationDays = 5

// Basics 是单只股票公司层面的盈余、分红和股本数据，供看透盈余（lookthrough 包）按所有权比例汇总。
// 金额都是 Currency 原币、公司层面（不是每股）、税前；无法取得的项为 nil，原因见对应的 Note。
type Basics struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Currency   string  `json:"currency"`
	TradeDate  string  `json:"trade_date"`
	Price      float64 `json:"price"`
	MarketCap  float64 `json:"market_cap"`
	Shares     float64 `json:"shares"` // 当前总股本；美股多类股票时按所查这类股票折算
	SharesNote string  `json:"shares_note,omitempty"`

	Annual     *ProfitPeriod `json:"annual"` // 最近一个年报的归母净利润
	AnnualNote string        `json:"annual_note,omitempty"`
	TTM        *ProfitPeriod `json:"ttm"` // 最近四个季度的归母净利润
	TTMNote    string        `json:"ttm_note,omitempty"`

	// Dividend 是与 Annual 同一财年的税前现金分红，按当前股本口径折成每股。
	Dividend     *FiscalDividend `json:"dividend"`
	DividendNote string          `json:"dividend_note,omitempty"`

	// OwnerYears 是最近至多 3 个财年的所有者收益原始科目（按财年降序，已计算），为空时原因见 OwnerNote。
	OwnerYears []CashFlowYear `json:"owner_years"`
	OwnerNote  string         `json:"owner_note,omitempty"`

	Source string `json:"source"`
}

// ProfitPeriod 是一个期间的归母净利润。FiscalYear 是财年，TTM 时为最近一期报告所属财年。
type ProfitPeriod struct {
	FiscalYear string  `json:"fiscal_year"`
	ReportEnd  string  `json:"report_end"`
	Profit     float64 `json:"profit"`
}

// FiscalDividend 是一个财年的税前现金分红。PerShare 按当前股本口径：持有 N 股当前股份的股东应占 N × PerShare。
type FiscalDividend struct {
	FiscalYear string  `json:"fiscal_year"`
	PerShare   float64 `json:"per_share"`
	Pending    bool    `json:"pending"` // 含已公告、尚未除息的方案
	Note       string  `json:"note,omitempty"`
}

// Basics 取数函数，测试时替换。
var getLatestValuation = eastmoney.GetLatestValuation

// AnalyzeBasics 读取 A 股的轻量数据：只取最近几个交易日的估值、业绩报表、分红方案和最近 3 个年报的现金流量表，
// 不请求同行业估值、10 年估值序列、新浪分红核对和国债收益率。
func AnalyzeBasics(ctx context.Context, exCode string) (*Basics, error) {
	var (
		points  []*eastmoney.ValuationPoint
		reports []*eastmoney.PerformanceReport
		plans   []*eastmoney.DividendPlan
		err1    error
		err2    error
		err3    error
		wg      sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		err1 = utils.Recover(ctx, "eastmoney.GetLatestValuation", func() error {
			var err error
			points, err = getLatestValuation(ctx, exCode, basicsValuationDays)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		err2 = utils.Recover(ctx, "eastmoney.GetPerformanceReports", func() error {
			var err error
			reports, err = getPerformanceReports(ctx, exCode)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		err3 = utils.Recover(ctx, "eastmoney.GetDividendPlans", func() error {
			var err error
			plans, err = getDividendPlans(ctx, exCode)
			return err
		})
	}()
	wg.Wait()
	if errors.Is(err1, eastmoney.ErrUnsupportedCode) {
		return nil, ErrNoData
	}
	if err1 != nil {
		return nil, fmt.Errorf("获取估值数据失败: %w", err1)
	}
	if err2 != nil {
		return nil, fmt.Errorf("获取业绩报表失败: %w", err2)
	}
	if len(points) == 0 {
		return nil, ErrNoData
	}
	latest := points[len(points)-1]
	in := loadAShareCashFlows(ctx, exCode, eastmoney.CompanyTypeOfBoard(latest.Board))
	r := ComputeWith(points, reports, DefaultDCFParams(), in)
	r.Code = strings.ToUpper(exCode)
	b := basicsFromResult(r)
	b.OwnerYears, b.OwnerNote = filledYears(in)
	if err3 != nil {
		b.DividendNote = "分红数据获取失败"
	} else if b.Annual != nil {
		b.Dividend, b.DividendNote = aShareFiscalDividend(plans, b.Annual.FiscalYear, r.TradeDate)
	}
	b.Source = "东方财富：最新一日估值（收盘价、总市值、总股本、PE TTM）、业绩报表、分红送转方案、年报现金流量表"
	return b, nil
}

// AnalyzeBasicsUS 复用美股估值（美股没有同行业估值请求，历史序列由一次日线请求在本地计算），取出公司层面数据。
func AnalyzeBasicsUS(ctx context.Context, client *edgar.Client, exCode string, loadFacts func(context.Context, int) (*edgar.Facts, error)) (*Basics, error) {
	r, err := AnalyzeUS(ctx, client, exCode, DefaultDCFParams(), loadFacts)
	if err != nil {
		return nil, err
	}
	b := basicsFromResult(r)
	b.OwnerYears = append([]CashFlowYear{}, r.DCF.BaseYears...)
	if len(b.OwnerYears) == 0 {
		b.OwnerNote = "SEC 数据中没有年报现金流量表"
		if r.Yields != nil && r.Yields.OwnerYieldNote != "" {
			b.OwnerNote = r.Yields.OwnerYieldNote
		}
	}
	if b.Annual != nil {
		b.Dividend, b.DividendNote = usFiscalDividend(r, b.Annual.FiscalYear)
	}
	b.Source = "SEC XBRL（归母净利润、现金股息、现金流量表、股数）与新浪美股行情"
	return b, nil
}

// AnalyzeBasicsHK 复用港股估值（港股没有同行业估值请求），金额都已按东方财富列报币种折成港元。港股暂不计算所有者收益。
func AnalyzeBasicsHK(ctx context.Context, exCode string) (*Basics, error) {
	r, err := AnalyzeHK(ctx, exCode, DefaultDCFParams())
	if err != nil {
		return nil, err
	}
	b := basicsFromResult(r)
	b.OwnerNote = "港股暂未接入现金流量表的折旧摊销，所有者收益暂不支持"
	if b.Annual != nil {
		b.Dividend, b.DividendNote = hkFiscalDividend(r, b.Annual.FiscalYear)
	}
	b.Source = "东方财富港股财报与分红（折合港元）、新浪港股市值"
	return b, nil
}

// basicsFromResult 取出估值结果中的价格、股本、最近年报和 TTM 归母净利润。
func basicsFromResult(r *Result) *Basics {
	b := &Basics{Code: r.Code, Name: r.Name, Currency: r.Currency, TradeDate: r.TradeDate, Price: r.Price, MarketCap: r.MarketCap,
		Shares: r.Shares, SharesNote: r.SharesNote, OwnerYears: []CashFlowYear{}}
	switch {
	case len(r.Annuals) == 0:
		b.AnnualNote = "没有年报"
	case r.Annuals[0].Profit == nil:
		b.AnnualNote = r.Annuals[0].Year + " 年报缺少归母净利润"
	default:
		a := r.Annuals[0]
		end := a.End
		if end == "" {
			end = a.Year + "-12-31"
		}
		b.Annual = &ProfitPeriod{FiscalYear: a.Year, ReportEnd: end, Profit: *a.Profit}
	}
	if r.ProfitTTM != nil {
		end := r.ProfitTTMEnd
		year := ""
		if len(end) >= 4 {
			year = end[:4]
		}
		b.TTM = &ProfitPeriod{FiscalYear: year, ReportEnd: end, Profit: *r.ProfitTTM}
		if end == "" {
			b.TTMNote = "上游没有给出 TTM 对应的报告期"
		}
	} else {
		b.TTMNote = "PE(TTM) 或市值不可用，无法得到最近四个季度归母净利润"
		if r.PE.Note != "" {
			b.TTMNote = "PE(TTM) " + r.PE.Note
		}
	}
	return b
}

// filledYears 计算各年的所有者收益，返回副本。
func filledYears(in DCFInputs) ([]CashFlowYear, string) {
	if len(in.CashFlows) == 0 {
		note := in.CashFlowsNote
		if note == "" {
			note = "没有年报现金流量表"
		}
		return []CashFlowYear{}, note
	}
	years := make([]CashFlowYear, 0, len(in.CashFlows))
	for _, year := range in.CashFlows {
		year.fill()
		years = append(years, year)
	}
	return years, ""
}

// aShareFiscalDividend 汇总一个财年（报告期在该年）的税前现金分红，按 asOf 当天的股本折算每股：
// 已除息的按之后的送转摊薄；已公告未除息的方案按公告金额计入并标为 pending。
// 该财年没有任何分配记录时按 0 计并说明。
func aShareFiscalDividend(plans []*eastmoney.DividendPlan, year, asOf string) (*FiscalDividend, string) {
	events := dividendEvents(plans)
	d := &FiscalDividend{FiscalYear: year}
	found, annualPlan := false, false
	for _, event := range events {
		if event.report[:4] != year || event.exDate > asOf {
			continue
		}
		found = true
		annualPlan = annualPlan || event.report[5:] == "12-31"
		if event.cash > 0 {
			d.PerShare += adjusted(events, event, asOf)
		}
	}
	for _, plan := range plans {
		if len(plan.ReportDate) < 10 || plan.ReportDate[:4] != year || rejectedPlan(plan.Progress) {
			continue
		}
		if plan.Implemented() && plan.ExDate != "" && plan.ExDate <= asOf {
			continue
		}
		found = true
		annualPlan = annualPlan || plan.ReportDate[5:] == "12-31"
		if plan.CashPerTen > 0 && plan.Current(asOf) {
			d.PerShare += plan.CashPerTen / 10
			d.Pending = true
		}
	}
	switch {
	case !found:
		d.Note = fmt.Sprintf("没有查到 %s 财年的分配方案，按未分红计 0", year)
	case !annualPlan:
		d.Note = fmt.Sprintf("没有查到 %s 年报的分配方案，只计入中期等其他已公告分红", year)
	case d.Pending:
		d.Note = "含已公告、尚未除息的分红方案"
	}
	return d, ""
}

// rejectedPlan 判断分红方案是否已作废：停止实施、股东大会未通过、取消或终止，与 sec quality 的口径一致。
func rejectedPlan(progress string) bool {
	for _, word := range []string{"停止", "未通过", "取消", "终止"} {
		if strings.Contains(progress, word) {
			return true
		}
	}
	return false
}

// usFiscalDividend 取美股最近一个财年支付的现金股息。usDividends 的每股金额 = 支付总额 ÷ 当前股数，持有 N 股应占 N × 每股。
func usFiscalDividend(r *Result, year string) (*FiscalDividend, string) {
	if r.Dividends == nil {
		if strings.Contains(r.DividendsNote, "没有现金股息记录") {
			return &FiscalDividend{FiscalYear: year, Note: r.DividendsNote + "，按未分红计 0"}, ""
		}
		note := r.DividendsNote
		if note == "" {
			note = "现金股息不可用"
		}
		return nil, note
	}
	if r.Dividends.FiscalYear != year {
		return nil, fmt.Sprintf("最近申报的现金股息财年（%s）与年报财年（%s）不一致", r.Dividends.FiscalYear, year)
	}
	return &FiscalDividend{FiscalYear: year, PerShare: r.Dividends.PerShare, Note: "现金流量表中该财年实际支付的普通股股息"}, ""
}

// hkFiscalDividend 汇总港股一个财年已除净和已宣派待除净的每股现金分红（港元）。
func hkFiscalDividend(r *Result, year string) (*FiscalDividend, string) {
	if r.Dividends == nil {
		note := r.DividendsNote
		if strings.HasPrefix(note, "没有分红记录") {
			return &FiscalDividend{FiscalYear: year, Note: "没有分红记录，按未分红计 0"}, ""
		}
		if note == "" {
			note = "分红数据不可用"
		}
		return nil, note
	}
	d := &FiscalDividend{FiscalYear: year}
	found := false
	for _, y := range r.Dividends.Years {
		if y.Year == year {
			d.PerShare += y.PerShare
			found = true
		}
	}
	for _, p := range r.Dividends.Pending {
		if p.Report != year {
			continue
		}
		// 以人民币、美元宣派的股息在港元派息汇率确定前没有港元金额，不能按 0 计，也不能漏计。
		if p.PerShare == nil {
			note := fmt.Sprintf("%s 财年有已宣派但尚未确定港元金额的现金分红", year)
			if plan := strings.TrimSpace(p.Plan); plan != "" {
				note += "（" + plan + "）"
			}
			return nil, note
		}
		d.PerShare += *p.PerShare
		d.Pending, found = true, true
	}
	switch {
	case !found:
		d.Note = fmt.Sprintf("没有查到 %s 财年的现金分红，按未分红计 0", year)
	case d.Pending:
		d.Note = "含已宣派、尚未除净的分红；金额按除净时的股本口径"
	default:
		d.Note = "金额按除净时的股本口径"
	}
	return d, ""
}
