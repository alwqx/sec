package quality

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/usstock"
	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/valuation"
)

// AnalyzeUS 的上游请求函数，测试时替换。
var (
	queryUSDailyBars = sina.QueryUSDailyBars
	loadUSProfile    = func(ctx context.Context, client *edgar.Client, cik int) (*edgar.Profile, error) {
		return client.Profile(ctx, cik)
	}
)

// coverWindow 是 10-K 封面股数统计日距财年末的最多天数：封面股数通常是财年结束后一两个月的。
const coverWindow = 150

// AnalyzeUS 计算美国本土上市美股的质量面板：财务数据来自 SEC XBRL，市值 = 10-K 封面股数 × 封面统计日的不复权收盘价（新浪日线）。
// 外国公司（IFRS、20-F/40-F、非美元列报、ADS）返回 ErrUnsupported。loadFacts 用来复用调用方缓存的 XBRL 数据，为 nil 时直接下载。
func AnalyzeUS(ctx context.Context, client *edgar.Client, exCode string, loadFacts func(context.Context, int) (*edgar.Facts, error)) (*Result, error) {
	code := strings.ToUpper(strings.TrimSpace(exCode))
	company, err := client.Lookup(ctx, code)
	if errors.Is(err, edgar.ErrNotFound) {
		return nil, ErrNoData
	}
	if err != nil {
		return nil, err
	}
	if loadFacts == nil {
		loadFacts = client.CompanyFacts
	}
	var (
		facts             *edgar.Facts
		profile           *edgar.Profile
		bars              []*sina.Bar
		factsErr, barsErr error
		wg                sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		// SIC 只用来识别保险、券商等金融企业，获取失败时只按利润表识别银行。
		_ = utils.Recover(ctx, "edgar.Profile", func() error {
			var err error
			profile, err = loadUSProfile(ctx, client, company.CIK)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		factsErr = utils.Recover(ctx, "quality.loadUSFacts", func() error {
			var err error
			facts, err = loadFacts(ctx, company.CIK)
			return err
		})
	}()
	go func() {
		defer wg.Done()
		barsErr = utils.Recover(ctx, "sina.QueryUSDailyBars", func() error {
			var err error
			bars, err = queryUSDailyBars(ctx, code)
			return err
		})
	}()
	wg.Wait()
	if errors.Is(factsErr, edgar.ErrNoXBRL) {
		return nil, ErrNoData
	}
	if factsErr != nil {
		return nil, fmt.Errorf("获取 SEC 财务数据失败: %w", factsErr)
	}
	if reason := valuation.ForeignReason(facts); reason != "" {
		return nil, fmt.Errorf("%s：%w，外国公司暂不支持", reason, ErrUnsupported)
	}
	sic := ""
	if profile != nil {
		sic = profile.SIC
	}
	return fromFacts(code, facts, sic, bars, barsErr)
}

// financialSIC 判断 SIC 是否是银行、信贷、券商或保险（6000–6499）。房地产和 REIT（65xx、67xx）的资本支出和借款有可比性，按一般企业计算。
func financialSIC(sic string) bool {
	return len(sic) == 4 && sic >= "6000" && sic < "6500"
}

// fromFacts 把 XBRL 年报整理成质量面板的输入。sic 是 SEC 行业代码，用来识别金融企业，未知时为空；bars 获取失败时市值缺失。
func fromFacts(code string, facts *edgar.Facts, sic string, bars []*sina.Bar, barsErr error) (*Result, error) {
	income := facts.Build(edgar.Income, false, 0).Periods // 从新到旧
	if len(income) == 0 {
		return nil, ErrNoData
	}
	income = income[:min(panelYears+1, len(income))]
	balance := map[string]map[string]*float64{}
	for _, p := range facts.Build(edgar.Balance, false, 0).Periods {
		balance[p.End] = p.Values
	}
	cash := map[string]map[string]*float64{}
	for _, p := range facts.Build(edgar.CashFlow, false, 0).Periods {
		cash[p.End] = p.Values
	}
	// 利润率、资产负债率和 financials 的美股图表同一口径。
	metrics := map[string]financials.Metrics{}
	kind := "general"
	if analysis, err := financials.FromSEC(code, facts, false); err == nil {
		kind = analysis.CompanyType
		for _, p := range analysis.Periods {
			metrics[p.Date] = p.Metrics
		}
	}
	// 保险、券商没有净利息收入，利润表识别不出来，按 SIC 识别。
	if kind == "general" && financialSIC(sic) {
		kind = "financial"
	}
	in := Input{Code: code, Name: facts.Name, Market: "us", Currency: "USD", CompanyType: kind, Financial: kind != "general",
		Source: "SEC EDGAR XBRL 年报与新浪美股不复权日线"}
	noDebt, noDividends, noBuyback := []string{}, []string{}, []string{}
	for _, p := range income {
		b, c := balance[p.End], cash[p.End]
		year := strconv.Itoa(p.FiscalYear)
		if p.FiscalYear == 0 {
			year = p.End[:4]
		}
		y := Year{Year: year, End: p.End, Revenue: p.Values["revenue"], NetProfit: p.Values["net_income"], ParentNetProfit: p.Values["net_income"],
			TotalAssets: b["total_assets"], TotalEquity: b["total_equity"], ParentEquity: b["equity"], Capex: c["capex"], OperatingCash: c["operating_cash_flow"]}
		if y.TotalEquity == nil {
			y.TotalEquity = y.ParentEquity
		}
		if m, ok := metrics[p.End]; ok {
			y.GrossMargin, y.NetMargin, y.DebtRatio = m.GrossMargin, m.NetMargin, m.DebtRatio
		} else {
			y.NetMargin = div(y.NetProfit, y.Revenue, 100)
		}
		if b != nil {
			y.InterestDebt = b["long_term_debt"]
			if y.InterestDebt == nil {
				noDebt = append(noDebt, year)
			}
		}
		// 没有申报股息的财年按没有分红计：不分红的公司不会申报这一行。
		if c != nil {
			y.Dividends = c["dividends"]
			if y.Dividends == nil && c["operating_cash_flow"] != nil {
				y.Dividends = ptr(0)
				noDividends = append(noDividends, year)
			}
			y.Buyback = c["buyback"]
			if y.Buyback == nil && c["operating_cash_flow"] != nil {
				y.Buyback = ptr(0)
				noBuyback = append(noBuyback, year)
			}
		}
		in.Years = append(in.Years, y)
	}
	sort.Strings(noDebt)
	sort.Strings(noDividends)
	sort.Strings(noBuyback)
	fillComputedROE(in.Years, func(y Year) *float64 { return y.ParentEquity }, 400)
	if barsErr != nil {
		in.Notes = append(in.Notes, "新浪美股日线获取失败，财年末市值和留存检验缺失")
	} else {
		in.Notes = append(in.Notes, usMarketCaps(in.Years, facts.SharesOutstanding(), bars)...)
	}
	usShares(&in, facts, bars, barsErr)
	if len(noBuyback) > 0 {
		in.ShareNotes = append(in.ShareNotes, fmt.Sprintf("%s 年的现金流量表里没有找到回购普通股的科目（PaymentsForRepurchaseOfCommonStock），按 0 计：可能是没有回购，也可能是公司用了其他科目", strings.Join(noBuyback, "、")))
	}
	in.Notes = append(in.Notes, "ROE = 归母净利润 ÷ 平均（上年末、本年末）归母股东权益，上年末缺失时用本年末；ROA、权益乘数、资产负债率用期末数")
	if !in.Financial {
		in.Notes = append(in.Notes, "有息负债只含 XBRL 的长期债务（LongTermDebt / LongTermDebtNoncurrent），不含短期借款和商业票据")
		if len(noDebt) > 0 {
			in.Notes = append(in.Notes, fmt.Sprintf("%s 年没有申报长期债务，有息负债缺失", strings.Join(noDebt, "、")))
		}
	}
	in.Notes = append(in.Notes, "现金分红是财年内实际支付的普通股股息（现金流量表），不是按财年宣告的股息")
	if len(noDividends) > 0 {
		in.Notes = append(in.Notes, fmt.Sprintf("%s 年的现金流量表里没有找到支付股息的科目（PaymentsOfDividendsCommonStock、PaymentsOfDividends），按 0 计：可能是没有分红，也可能是公司用了其他科目，这时留存收益偏高", strings.Join(noDividends, "、")))
	}
	return Compute(in), nil
}

// usMarketCaps 用 10-K 封面股数和封面统计日的收盘价计算财年末附近的市值：两者是同一天的不复权数，不受拆股影响。
// 只有一类普通股的封面才用，多类普通股之间的折算比例不在封面上。返回说明。
func usMarketCaps(years []Year, covers []edgar.SharePoint, bars []*sina.Bar) []string {
	multiClass := false
	for i := range years {
		var cover *edgar.SharePoint
		for j := range covers {
			if gap := daysBetween(years[i].End, covers[j].Date); gap > 0 && gap <= coverWindow {
				cover = &covers[j]
				break
			}
		}
		if cover == nil {
			continue
		}
		if cover.Classes != 1 {
			multiClass = true
			continue
		}
		years[i].Shares, years[i].SharesDate = ptr(cover.Shares), cover.Date
		var bar *sina.Bar
		for _, b := range bars {
			if b.Date <= cover.Date && daysBetween(b.Date, cover.Date) <= 10 && b.Close > 0 {
				bar = b
			}
		}
		if bar != nil {
			years[i].MarketCap, years[i].MarketCapDate = ptr(bar.Close*cover.Shares), bar.Date
		}
	}
	notes := []string{"市值 = 10-K 封面流通股数 × 封面统计日（财年结束后约 1–2 个月）的不复权收盘价，日期见 market_cap_date"}
	if multiClass {
		notes = append(notes, "部分年份封面按多类普通股分别列示，各类之间的折算比例不在封面上，这些年份的市值缺失")
	}
	return notes
}

// usShares 按日线识别的拆股调整封面股数，并计算回购均价。拆股用封面股数核对（见 usstock.DetectSplits），
// 最近一次封面之后的拆股核对不了，可比股数以最近一次封面为准。
func usShares(in *Input, facts *edgar.Facts, bars []*sina.Bar, barsErr error) {
	in.ShareNotes = append(in.ShareNotes, "美股总股数是 10-K 封面流通股数（只有一类普通股的年份），统计日见 date")
	points, current := []usstock.SharePoint{}, 0.0
	for _, p := range facts.SharesOutstanding() {
		if p.Classes == 1 {
			points = append(points, usstock.SharePoint{Since: p.Date, Shares: p.Shares})
			current = p.Shares // 按统计日升序，最后一个是最近的
		}
	}
	var splits []usstock.Split
	if barsErr != nil {
		in.ShareNotes = append(in.ShareNotes, "新浪美股日线获取失败，无法识别拆股，可比股数没有按拆股调整，回购均价缺失")
	} else {
		splits = usstock.DetectSplits(bars, [][]usstock.SharePoint{points}, current)
	}
	first := ""
	for _, y := range in.Years {
		if first == "" || y.End < first {
			first = y.End
		}
	}
	for _, s := range splits {
		if s.Date <= first {
			continue
		}
		kind, detail := "split", fmt.Sprintf("1 拆 %g", s.Factor)
		if s.Factor < 1 {
			kind, detail = "reverse_split", fmt.Sprintf("%g 合 1", 1/s.Factor)
		}
		in.ShareEvents = append(in.ShareEvents, ShareEvent{Date: s.Date, Kind: kind, Ratio: s.Factor, Detail: detail})
	}
	factor := func(after, until string) float64 {
		f := 1.0
		for _, s := range splits {
			if s.Date > after && (until == "" || s.Date <= until) {
				f *= s.Factor
			}
		}
		return f
	}
	// 面板之前多取的一年只作留存检验的基期，不提示它缺少回购股数。
	baseEnd := ""
	if len(in.Years) > panelYears {
		baseEnd = first
	}
	noShares := []string{}
	for i := range in.Years {
		y := &in.Years[i]
		if y.Shares != nil {
			y.ShareFactor = ptr(factor(y.SharesDate, ""))
		}
		if barsErr != nil || y.Buyback == nil || *y.Buyback <= 0 {
			continue
		}
		rs, ok := facts.AnnualRepurchasedShares(y.End)
		if !ok {
			if y.End != baseEnd {
				noShares = append(noShares, y.Year)
			}
			continue
		}
		// 申报里的股数按申报日的股本口径；财年末到申报日之间拆股时，还原到财年末的口径。
		y.BuybackPrice = ptr(*y.Buyback / (rs.Shares / factor(y.End, rs.Filed)))
	}
	if len(noShares) > 0 {
		sort.Strings(noShares)
		in.ShareNotes = append(in.ShareNotes, fmt.Sprintf("%s 年没有申报回购股数（StockRepurchasedDuringPeriodShares、TreasuryStockSharesAcquired 等），回购均价缺失", strings.Join(noShares, "、")))
	}
	in.ShareNotes = append(in.ShareNotes, "美股回购金额是现金流量表里财年内回购普通股的支出；回购均价 = 回购金额 ÷ 年报申报的回购股数，按财年末的股本口径，"+
		"财年内发生拆股时，年报申报的股数通常已按拆股调整，均价是拆股后的口径；回购支出和股数的统计口径可能略有不同（比如含消费税、按交易日或结算日统计），均价只作参考")
}
