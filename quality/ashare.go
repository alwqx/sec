package quality

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
)

// AnalyzeA 的上游请求函数，测试时替换。
var (
	companyTypeOf         = eastmoney.CompanyTypeOf
	statementDates        = eastmoney.StatementDates
	getStatements         = eastmoney.GetStatements
	getPerformanceReports = eastmoney.GetPerformanceReports
	getDividendPlans      = eastmoney.GetDividendPlans
	getValuationHistory   = eastmoney.GetValuationHistory
	getMonthlyCloses      = monthlyCloses
	querySinaDividends    = sina.QueryDividends
	getBuybacks           = eastmoney.GetBuybacks
	now                   = time.Now
)

// sinaTimeout 是核对分红用的新浪请求的超时时间，失败或超时只少一条说明。
var sinaTimeout = 5 * time.Second

// closePoint 是一个收盘价。
type closePoint struct {
	Date  string
	Close float64
}

// monthlyCloses 返回 begin（YYYYMMDD）以来的不复权月线收盘价，日期是当月最后一个交易日。
func monthlyCloses(ctx context.Context, exCode, begin string) ([]closePoint, error) {
	market := int(eastmoney.MarketTypeSzSe) // 深市和北交所在东方财富都是 0
	if strings.HasPrefix(exCode, "SH") {
		market = int(eastmoney.MarketTypeSse)
	}
	result, err := history.Get(ctx, &eastmoney.GetQuoteHistoryReq{Code: exCode[2:], MarketCode: market, FQT: eastmoney.QuoteFQTDefault, Freq: eastmoney.FreqMonth, Begin: begin, End: "20500101"})
	if err != nil {
		return nil, err
	}
	points := make([]closePoint, 0, len(result.Quotes))
	for _, q := range result.Quotes {
		points = append(points, closePoint{q.Date.Format(time.DateOnly), q.Close})
	}
	return points, nil
}

// debtKeys 是有息负债的科目：短期借款、长期借款、应付债券、一年内到期的非流动负债（主要是一年内到期的借款和债券）。
var debtKeys = []string{"SHORT_LOAN", "LONG_LOAN", "BOND_PAYABLE", "NONCURRENT_LIAB_1YEAR"}

// parValues 是 A 股常见的每股面值，用来把资产负债表的股本（元）换算成股数。
var parValues = []float64{1, 0.5, 0.25, 0.2, 0.1}

// AnalyzeA 计算沪深北 A 股的质量面板：三张报表来自东方财富 F10，ROE 是业绩报表披露的加权平均 ROE，
// 现金分红来自东方财富分红送转记录，市值 = 财年末不复权收盘价 × 期末股本。年报和业绩报表失败时返回错误；
// 分红、行情或估值历史失败时只让对应指标为 nil，并在说明里写明。
func AnalyzeA(ctx context.Context, exCode string) (*Result, error) {
	exCode = strings.ToUpper(strings.TrimSpace(exCode))
	kind, err := companyTypeOf(ctx, exCode)
	if errors.Is(err, eastmoney.ErrUnsupportedCode) {
		return nil, ErrNoData
	}
	if err != nil {
		return nil, err
	}
	dates, err := statementDates(ctx, exCode, kind, true)
	if err != nil {
		return nil, fmt.Errorf("获取年报日期失败: %w", err)
	}
	if len(dates) == 0 {
		return nil, ErrNoData
	}
	// 多取一年作为留存检验的基期。
	dates = dates[:min(panelYears+1, len(dates))]
	earliest := dates[len(dates)-1]

	statements := []eastmoney.Statement{eastmoney.StatementIncome, eastmoney.StatementBalance, eastmoney.StatementCash}
	rows := make([]map[string]map[string]any, len(statements))
	errs := make([]error, len(statements))
	var (
		reports                         []*eastmoney.PerformanceReport
		plans                           []*eastmoney.DividendPlan
		points                          []*eastmoney.ValuationPoint
		closes                          []closePoint
		reportsErr, plansErr, pointsErr error
		closesErr                       error
		wg                              sync.WaitGroup
	)
	for i, statement := range statements {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = utils.Recover(ctx, "eastmoney.GetStatements", func() error {
				var err error
				rows[i], err = getStatements(ctx, exCode, kind, statement, false, dates)
				return err
			})
		}()
	}
	var (
		sinaDividends []sina.Dividend
		sinaErr       error
		buybacks      []*eastmoney.Buyback
		buybacksErr   error
	)
	wg.Add(6)
	go func() {
		defer wg.Done()
		buybacksErr = utils.Recover(ctx, "eastmoney.GetBuybacks", func() error {
			var err error
			buybacks, err = getBuybacks(ctx, exCode)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		sinaCtx, cancel := context.WithTimeout(ctx, sinaTimeout)
		defer cancel()
		sinaErr = utils.Recover(sinaCtx, "sina.QueryDividends", func() error {
			var err error
			sinaDividends, err = querySinaDividends(sinaCtx, exCode[2:])
			return err
		})
	}()
	go func() {
		defer wg.Done()
		reportsErr = utils.Recover(ctx, "eastmoney.GetPerformanceReports", func() error {
			var err error
			reports, err = getPerformanceReports(ctx, exCode)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		plansErr = utils.Recover(ctx, "eastmoney.GetDividendPlans", func() error {
			var err error
			plans, err = getDividendPlans(ctx, exCode)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		pointsErr = utils.Recover(ctx, "eastmoney.GetValuationHistory", func() error {
			var err error
			points, err = getValuationHistory(ctx, exCode)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		closesErr = utils.Recover(ctx, "quality.monthlyCloses", func() error {
			var err error
			closes, err = getMonthlyCloses(ctx, exCode, strings.ReplaceAll(earliest[:7], "-", "")+"01")
			return err
		})
	}()
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("获取财务报表失败: %w", err)
	}

	in := Input{Code: exCode, Market: "cn", Currency: "CNY", CompanyType: companyTypeName(kind), Financial: kind != eastmoney.CompanyGeneral,
		Source: "东方财富 F10 财务报表、业绩报表、分红送转与不复权月线"}
	if pointsErr == nil && len(points) > 0 {
		in.Name, in.Industry = points[len(points)-1].Name, points[len(points)-1].Board
	}
	roe := map[string]*float64{}
	if reportsErr != nil {
		slog.WarnContext(ctx, "获取业绩报表失败", "code", exCode, "error", reportsErr)
		in.Notes = append(in.Notes, "业绩报表获取失败，ROE 改用归母净利润 ÷ 平均归母股东权益计算")
	}
	for _, r := range reports {
		if r.IsAnnual() && r.ROE != nil {
			roe[r.Date] = r.ROE
		}
	}

	for _, date := range dates {
		income := rows[0][date]
		if income == nil {
			continue
		}
		balance, cash := rows[1][date], rows[2][date]
		m := financials.Build(date, kind, income, balance, cash).Metrics
		y := Year{Year: date[:4], End: date, Revenue: m.Revenue, NetProfit: m.NetProfit, ParentNetProfit: m.ParentNetProfit, DeductNetProfit: m.DeductNetProfit,
			GrossMargin: m.GrossMargin, NetMargin: m.NetMargin, CostIncomeRatio: m.CostIncomeRatio, DebtRatio: m.DebtRatio, OperatingCash: m.OperatingCash,
			TotalAssets: eastmoney.RowNumber(balance, "TOTAL_ASSETS"), TotalEquity: eastmoney.RowNumber(balance, "TOTAL_EQUITY"),
			ParentEquity: eastmoney.RowNumber(balance, "TOTAL_PARENT_EQUITY"), Capex: eastmoney.RowNumber(cash, "CONSTRUCT_LONG_ASSET")}
		if kind == eastmoney.CompanyGeneral && balance != nil {
			total := 0.0
			for _, key := range debtKeys {
				if v := eastmoney.RowNumber(balance, key); v != nil {
					total += *v
				}
			}
			y.InterestDebt = ptr(total)
		}
		if v := roe[date]; v != nil {
			y.ROE, y.ROESource = v, "reported"
		}
		in.Years = append(in.Years, y)
	}
	if len(in.Years) == 0 {
		return nil, ErrNoData
	}
	fillComputedROE(in.Years, func(y Year) *float64 { return y.ParentEquity }, 400)

	shares := shareCounts(ctx, exCode, rows[1], points, pointsErr, &in)
	if sinaErr == nil && len(sinaDividends) == 0 {
		sinaErr = errors.New("新浪没有分红记录")
	}
	if sinaErr != nil {
		slog.WarnContext(ctx, "没有拿到新浪分红记录，不核对", "code", exCode, "error", sinaErr)
	}
	applyDividends(in.Years, plans, plansErr, sinaDividends, sinaErr == nil, shares, &in)
	applyShares(in.Years, shares, plans, plansErr, &in)
	if buybacksErr != nil {
		slog.WarnContext(ctx, "获取回购记录失败", "code", exCode, "error", buybacksErr)
	}
	applyBuybacks(in.Years, buybacks, buybacksErr, &in)
	if closesErr != nil {
		slog.WarnContext(ctx, "获取月线失败", "code", exCode, "error", closesErr)
		in.Notes = append(in.Notes, "不复权月线获取失败，财年末市值和留存检验缺失")
	} else {
		applyMarketCaps(in.Years, closes, shares)
	}
	if !in.Financial {
		in.Notes = append(in.Notes, "有息负债 = 短期借款 + 长期借款 + 应付债券 + 一年内到期的非流动负债，不含租赁负债；报表没有列出的科目按 0 计")
	}
	in.Notes = append(in.Notes,
		"ROE 是年报披露的加权平均净资产收益率；ROA、权益乘数、资产负债率用期末数",
		"现金分红按归属财年的分红方案（含年度和中期；已实施、股东大会或董事会决议通过的计入，停止实施、未通过的不计）计算：每 10 股派息 ÷ 10 × 当年末总股本；实际派息按股权登记日股本，期间有回购注销、转增或转股时略有偏差",
		"市值 = 财年最后一个交易日的不复权收盘价 × 期末总股本")
	return Compute(in), nil
}

func companyTypeName(kind eastmoney.CompanyType) string {
	switch kind {
	case eastmoney.CompanyBank:
		return "bank"
	case eastmoney.CompanySecurities:
		return "securities"
	case eastmoney.CompanyInsurance:
		return "insurance"
	}
	return "general"
}

// fillComputedROE 给没有披露 ROE 的年份计算 ROE：归母净利润 ÷ 平均（上年末和本年末）归母股东权益，上年末缺失时用本年末。
// maxGap 是两个财年末相隔的最多天数，超过时不算相邻年份。
func fillComputedROE(years []Year, equity func(Year) *float64, maxGap float64) {
	byEnd := map[string]Year{}
	for _, y := range years {
		byEnd[y.End] = y
	}
	for i := range years {
		y := &years[i]
		if y.ROE != nil || y.ParentNetProfit == nil {
			continue
		}
		end := equity(*y)
		if end == nil || *end <= 0 {
			continue
		}
		avg := *end
		for _, prev := range years {
			if gap := daysBetween(prev.End, y.End); gap > 300 && gap < maxGap {
				if begin := equity(prev); begin != nil && *begin > 0 {
					avg = (*begin + *end) / 2
				}
			}
		}
		y.ROE, y.ROESource = ptr(*y.ParentNetProfit/avg*100), "computed"
	}
}

func daysBetween(a, b string) float64 {
	x, err1 := time.Parse(time.DateOnly, a)
	y, err2 := time.Parse(time.DateOnly, b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return y.Sub(x).Hours() / 24
}

// shareCounts 把各财年末的股本（元）换算成股数。每股面值用最近一个财年末的股本和东方财富估值历史的总股数核对得出；
// 估值历史不可用时按 1 元面值计，并写明。
func shareCounts(ctx context.Context, exCode string, balance map[string]map[string]any, points []*eastmoney.ValuationPoint, pointsErr error, in *Input) map[string]float64 {
	capital := map[string]float64{}
	latest := ""
	for _, y := range in.Years {
		if v := eastmoney.RowNumber(balance[y.End], "SHARE_CAPITAL"); v != nil && *v > 0 {
			capital[y.End] = *v
			latest = max(latest, y.End)
		}
	}
	if latest == "" {
		in.Notes = append(in.Notes, "资产负债表没有股本，无法计算分红总额和市值")
		return nil
	}
	par, ok := 1.0, false
	if pointsErr == nil {
		// 取财年末前最后一个交易日的总股数；估值历史从 2018 年开始，最近财年末一定在范围内。
		var shares float64
		for _, p := range points {
			if p.Date <= latest && p.Shares > 0 && daysBetween(p.Date, latest) <= 40 {
				shares = p.Shares
			}
		}
		if shares > 0 {
			ratio := capital[latest] / shares
			for _, candidate := range parValues {
				if math.Abs(ratio/candidate-1) <= 0.02 {
					par, ok = candidate, true
					break
				}
			}
			if !ok {
				slog.WarnContext(ctx, "股本和总股数对不上", "code", exCode, "capital", capital[latest], "shares", shares)
				in.Notes = append(in.Notes, fmt.Sprintf("%s 年末股本（%.0f 元）和总股数（%.0f 股）对不上，无法确定每股面值，分红总额和市值缺失", latest[:4], capital[latest], shares))
				return nil
			}
		}
	}
	if !ok {
		in.Notes = append(in.Notes, "未能和东方财富估值历史的总股数核对每股面值，按 1 元面值把股本换算成股数")
	} else if par != 1 {
		in.Notes = append(in.Notes, fmt.Sprintf("每股面值 %g 元，股数 = 股本 ÷ %g", par, par))
	}
	shares := map[string]float64{}
	for end, v := range capital {
		shares[end] = v / par
	}
	return shares
}

// applyDividends 按归属财年汇总现金分红：已实施或已通过决议的方案，每 10 股派息 ÷ 10 × 当年末总股数。
// 送转股在派息之后才登记，派息按送转前的股数计算。东方财富每个报告期基本只有一条记录，特别分红可能缺失（比如茅台
// 2022、2023 年 12 月的特别分红），checked 时用新浪的除息记录补上东方财富没有的除息日，按 sinaFiscalYear 归属财年。
func applyDividends(years []Year, plans []*eastmoney.DividendPlan, plansErr error, check []sina.Dividend, checked bool, shares map[string]float64, in *Input) {
	if plansErr != nil {
		in.Notes = append(in.Notes, "分红送转记录获取失败，现金分红、留存收益和留存检验缺失")
		return
	}
	if shares == nil {
		return
	}
	perShare := map[string]float64{}
	// annual 记录有年度方案记录（任何进度）的财年，pending 记录有现金分红但还没有决议的财年。
	annual, pending := map[string]bool{}, map[string]bool{}
	for _, p := range plans {
		if len(p.ReportDate) < 10 {
			continue
		}
		year := p.ReportDate[:4]
		if strings.HasSuffix(p.ReportDate, "-12-31") {
			annual[year] = true
		}
		if p.CashPerTen <= 0 {
			continue
		}
		if p.Implemented() || strings.Contains(p.Progress, "决议通过") {
			perShare[year] += p.CashPerTen / 10
		} else if !rejectedPlan(p.Progress) {
			pending[year] = true
		}
	}
	if checked {
		known := map[string]bool{}
		for _, p := range plans {
			if p.ExDate != "" {
				known[p.ExDate] = true
			}
		}
		added := map[string]float64{}
		for _, item := range check {
			if date := strings.TrimSpace(item.DividendedDate); item.Bonus > 0 && len(date) == 10 && !known[date] {
				added[date] += item.Bonus / 10
			}
		}
		dates := []string{}
		inPanel := map[string]bool{}
		for _, y := range years {
			inPanel[y.Year] = true
		}
		for date, value := range added {
			perShare[sinaFiscalYear(date)] += value
			if inPanel[sinaFiscalYear(date)] {
				dates = append(dates, date)
			}
		}
		if len(dates) > 0 {
			sort.Strings(dates)
			in.Notes = append(in.Notes, fmt.Sprintf("东方财富缺少 %s 除息的现金分红，已按新浪记录补上：1–8 月除息的归入上一财年（年度分红），9–12 月除息的归入当年（中期或特别分红）", strings.Join(dates, "、")))
		}
	} else {
		in.Notes = append(in.Notes, "未能和新浪的分红记录核对，东方财富可能缺少特别分红，现金分红可能偏低、留存收益偏高")
	}
	for i := range years {
		count, ok := shares[years[i].End]
		if !ok {
			continue
		}
		years[i].Dividends = ptr(perShare[years[i].Year] * count)
	}
	// 最新财年的年度分红方案可能还没有决议，甚至还没有披露：按 0 计会把全部利润算成留存，所以置空并说明。
	// 之前的年份早已决议，没有方案就是没有分红。
	// years 的顺序不限，按截止日找最新和上一财年。
	last, prev := -1, -1
	for i := range years {
		if last < 0 || years[i].End > years[last].End {
			last, prev = i, last
		} else if prev < 0 || years[i].End > years[prev].End {
			prev = i
		}
	}
	if last >= 0 && years[last].Dividends != nil {
		latest := years[last].Year
		switch {
		case pending[latest]:
			years[last].Dividends = nil
			in.Notes = append(in.Notes, fmt.Sprintf("%s 财年的分红方案还没有通过决议，现金分红和留存收益暂缺，留存检验和增量 ROE 不含这一年", latest))
		// A 股年报和年度分红方案最晚在次年 4 月 30 日披露，过了这一天还没有方案就是不分红。
		case !annual[latest] && prev >= 0 && years[prev].Dividends != nil && *years[prev].Dividends > 0 &&
			now().Format(time.DateOnly) <= fmt.Sprintf("%d-04-30", yearNumber(latest)+1):
			years[last].Dividends = nil
			in.Notes = append(in.Notes, fmt.Sprintf("%s 财年的年度分红方案还没有披露（上一财年有现金分红），现金分红和留存收益暂缺，留存检验和增量 ROE 不含这一年", latest))
		}
	}
}

// rejectedPlan 判断方案是否已经放弃：停止实施、股东大会未通过、取消。
func rejectedPlan(progress string) bool {
	for _, word := range []string{"停止", "未通过", "取消", "终止"} {
		if strings.Contains(progress, word) {
			return true
		}
	}
	return false
}

// applyMarketCaps 用财年末前最后一个月线收盘价（相隔不超过 40 天）乘以期末股数。
func applyMarketCaps(years []Year, closes []closePoint, shares map[string]float64) {
	for i := range years {
		count, ok := shares[years[i].End]
		if !ok {
			continue
		}
		var best *closePoint
		for j := range closes {
			if closes[j].Date <= years[i].End && daysBetween(closes[j].Date, years[i].End) <= 40 && closes[j].Close > 0 {
				best = &closes[j]
			}
		}
		if best != nil {
			years[i].MarketCap, years[i].MarketCapDate = ptr(best.Close*count), best.Date
		}
	}
}

// sinaFiscalYear 推断新浪除息记录归属的财年：A 股年度分红在次年上半年除息，中期和特别分红在当年下半年除息。
func sinaFiscalYear(exDate string) string {
	year := yearNumber(exDate[:4])
	if exDate[5:7] <= "08" {
		year--
	}
	return strconv.Itoa(year)
}

// applyShares 填入各财年末的总股数和之后送转的累计倍数。送转股在除权日登记，财年末的股本还不含之后的送转。
func applyShares(years []Year, shares map[string]float64, plans []*eastmoney.DividendPlan, plansErr error, in *Input) {
	if shares == nil {
		in.ShareNotes = append(in.ShareNotes, "没有可用的总股数，不计算股本变化")
		return
	}
	in.ShareNotes = append(in.ShareNotes, "A 股总股数 = 财年末资产负债表的股本 ÷ 每股面值")
	first := ""
	for _, y := range years {
		if first == "" || y.End < first {
			first = y.End
		}
	}
	type bonus struct {
		date  string
		ratio float64
	}
	bonuses := []bonus{}
	if plansErr != nil {
		in.ShareNotes = append(in.ShareNotes, "分红送转记录获取失败，可比股数没有按送转调整，送转年份会显示为股数增加")
	} else {
		today := now().Format(time.DateOnly)
		seen := map[string]bool{}
		for _, p := range plans {
			// 同一除权日只算一次：东方财富偶尔把同一方案记成多条。
			if p.StockPerTen <= 0 || !p.Implemented() || p.ExDate == "" || p.ExDate > today || seen[p.ExDate] {
				continue
			}
			seen[p.ExDate] = true
			b := bonus{p.ExDate, 1 + p.StockPerTen/10}
			bonuses = append(bonuses, b)
			if p.ExDate > first {
				in.ShareEvents = append(in.ShareEvents, ShareEvent{Date: p.ExDate, Kind: "bonus", Ratio: b.ratio,
					Detail: fmt.Sprintf("%s 财年方案每 10 股送转 %g 股", p.ReportDate[:min(4, len(p.ReportDate))], p.StockPerTen)})
			}
		}
		sort.Slice(in.ShareEvents, func(i, j int) bool { return in.ShareEvents[i].Date < in.ShareEvents[j].Date })
		in.ShareNotes = append(in.ShareNotes, "送转按东方财富分红送转记录中已实施方案的除权日调整：除权日在财年末之后的送转，乘到这一年的股数上")
	}
	for i := range years {
		count, ok := shares[years[i].End]
		if !ok {
			continue
		}
		factor := 1.0
		for _, b := range bonuses {
			if b.date > years[i].End {
				factor *= b.ratio
			}
		}
		years[i].Shares, years[i].SharesDate, years[i].ShareFactor = ptr(count), years[i].End, ptr(factor)
	}
}

// applyBuybacks 整理 A 股回购方案，并把已回购金额按归属日期计入财年。一次方案常常跨两个财年，东方财富只有累计数，
// 所以完成实施的方案整笔计入完成日与最新进展日中较早的一天所在财年；停止实施且已部分回购的方案取期限截止日与最新进展日中较早的一天；
// 实施中的方案按最新进展日计入已回购的部分。
func applyBuybacks(years []Year, list []*eastmoney.Buyback, err error, in *Input) {
	if err != nil {
		in.ShareNotes = append(in.ShareNotes, "回购记录获取失败，回购金额缺失")
		return
	}
	first := ""
	for _, y := range years {
		if first == "" || y.Year < first {
			first = y.Year
		}
	}
	amounts, counts := map[string]float64{}, map[string]float64{}
	for _, b := range list {
		if b.NoticeDate == "" || b.NoticeDate[:4] < first {
			continue
		}
		p := BuybackProgram{NoticeDate: b.NoticeDate, StartDate: b.StartDate, EndDate: b.EndDate, Status: eastmoney.BuybackProgress(b.Progress),
			Purpose: buybackPurpose(b.Objective)}
		if b.Executed() {
			p.Amount, p.Shares = b.Amount, b.Shares
			p.AvgPrice = div(b.Amount, b.Shares, 1)
			p.Date = b.UpdateDate
			switch b.Progress {
			case "006":
				if b.FinishDate != "" && (p.Date == "" || b.FinishDate < p.Date) {
					p.Date = b.FinishDate
				}
			case "005":
				if b.EndDate != "" && (p.Date == "" || b.EndDate < p.Date) {
					p.Date = b.EndDate
				}
			}
			if p.Date == "" {
				p.Date = b.StartDate
			}
			if len(p.Date) >= 4 {
				p.FiscalYear = p.Date[:4]
				amounts[p.FiscalYear] += *b.Amount
				if b.Shares != nil && *b.Shares > 0 {
					counts[p.FiscalYear] += *b.Shares
				}
			}
		}
		in.Programs = append(in.Programs, p)
	}
	sort.Slice(in.Programs, func(i, j int) bool { return in.Programs[i].NoticeDate < in.Programs[j].NoticeDate })
	for i := range years {
		amount := amounts[years[i].Year]
		years[i].Buyback = ptr(amount)
		if amount > 0 && counts[years[i].Year] > 0 {
			years[i].BuybackPrice = ptr(amount / counts[years[i].Year])
		}
	}
	in.ShareNotes = append(in.ShareNotes, "A 股回购来自东方财富回购数据，金额是截至最新进展的已回购金额；完成实施的方案整笔计入完成日与最新进展日中较早的一天所在财年，"+
		"停止实施但已部分回购的方案按期限截止日与最新进展日中较早的一天计入，实施中的方案按最新进展日计入已回购部分；跨财年的方案不拆分，没有回购记录的财年按 0 计")
}
