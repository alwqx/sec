package aitool

import (
	"context"
	"errors"
	"fmt"

	"github.com/alwqx/sec/financials"
	"github.com/alwqx/sec/provider/eastmoney"
)

// queryHKFinancials 在测试中替换。
var queryHKFinancials = eastmoney.GetHKFinancials

// 港股各类公司的项目名不同：营业收入在一般企业叫营运收入，在银行、保险叫经营收入总额，在港交所等叫经营收入。
var (
	hkRevenue     = []string{"营运收入", "经营收入总额", "经营收入"}
	hkEquityLines = []string{"股东权益", "归属于母公司股东权益"}
)

// hkFinancials 查询港股最近几个财年的年报（多取 1 期算同比），整理成和 A 股、美股相同的关键项，另给 TTM。
// 港股按财年内累计披露，多数公司只有中报和年报，不提供单季数据。
func hkFinancials(ctx context.Context, code string, data *financialsData) (*financials.Analysis, *financialPeriod, *eastmoney.HKTTM, error) {
	f, err := queryHKFinancials(ctx, &eastmoney.HKFinancialsReq{Code: code, Period: "FY", Limit: annualFinancials + 1})
	if errors.Is(err, eastmoney.ErrHKNoFinancials) {
		return nil, nil, nil, Inputf("东方财富没有 %s 的财务报表，港股 ETF、房地产投资信托等可能没有", securityLabel(data.ExCode, data.Name))
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("港股财报获取失败：%w", err)
	}
	income, balance, cash := f.Statement(eastmoney.HKIncome), f.Statement(eastmoney.HKBalance), f.Statement(eastmoney.HKCashFlow)
	if len(income.Periods) == 0 {
		return nil, nil, nil, Inputf("%s 没有年报数据", securityLabel(data.ExCode, data.Name))
	}
	data.Currency, data.Standard = f.Currency, f.Standard
	if data.Name == "" {
		data.Name = f.Name
	}
	analysis := &financials.Analysis{Code: data.ExCode, CompanyType: f.OrgType}
	// income.Periods 从新到旧，Analysis 要按日期升序。
	for i := len(income.Periods) - 1; i >= 0; i-- {
		p := income.Periods[i]
		m := hkMetrics(income, p.Values)
		if b := balance.Period(p.ReportDate); b != nil {
			m.DebtRatio = hkRatio(balance.Value(b.Values, "总负债"), balance.Value(b.Values, "总资产"), 100)
		}
		if c := cash.Period(p.ReportDate); c != nil && !c.CNY {
			m.OperatingCash = cash.Value(c.Values, "经营业务现金净额")
			m.CashToProfit = hkRatio(m.OperatingCash, m.NetProfit, 1)
		}
		analysis.Periods = append(analysis.Periods, financials.Period{Date: p.ReportDate, Label: fmt.Sprintf("FY%d", p.FiscalYear), Metrics: m})
	}

	var ttm *financialPeriod
	if income.TTM != nil && !income.TTM.Fallback && income.TTM.End != income.Periods[0].ReportDate {
		m := hkMetrics(income, income.TTM.Values)
		if cash.TTM != nil && cash.TTM.End == income.TTM.End && !cash.TTM.Fallback {
			m.OperatingCash = cash.Value(cash.TTM.Values, "经营业务现金净额")
			m.CashToProfit = hkRatio(m.OperatingCash, m.NetProfit, 1)
		}
		ttm = &financialPeriod{Date: income.TTM.End, Label: "TTM", Revenue: yi(m.Revenue), NetProfit: yi(m.ParentNetProfit),
			GrossMargin: rounded(m.GrossMargin, 2), NetMargin: rounded(m.NetMargin, 2), OperatingCash: yi(m.OperatingCash), CashToProfit: rounded(m.CashToProfit, 2)}
	}
	return analysis, ttm, income.TTM, nil
}

// hkMetrics 从利润表整理关键项：净利率用除税后溢利（含少数股东），和 A 股、美股相同。
func hkMetrics(income *eastmoney.HKReport, values map[string]*float64) financials.Metrics {
	m := financials.Metrics{
		Revenue:         income.Value(values, hkRevenue...),
		NetProfit:       income.Value(values, "除税后溢利"),
		ParentNetProfit: income.Value(values, "股东应占溢利"),
	}
	m.GrossMargin = hkRatio(income.Value(values, "毛利"), m.Revenue, 100)
	m.NetMargin = hkRatio(m.NetProfit, m.Revenue, 100)
	return m
}

// hkRatio 是 a ÷ b × scale，b 缺失或不大于 0 时为 nil。
func hkRatio(a, b *float64, scale float64) *float64 {
	if a == nil || b == nil || *b <= 0 {
		return nil
	}
	return ptrTo(*a / *b * scale)
}

// hkNotes 是港股结果的说明。
func hkNotes(data *financialsData, ttm *eastmoney.HKTTM) []string {
	notes := []string{
		fmt.Sprintf("港股来自东方财富港股 F10 的原币报表（%s，%s），和公司公告一致；label 是财年，按财年结束的年份标注，财年不一定和自然年一致", currencyLabel(data.Currency), data.Standard),
		"港股的营业收入在银行、保险是经营收入总额；没有扣非净利润；现金流量表由人民币版本按期末汇率换回原币",
	}
	if data.TTM != nil && ttm != nil {
		notes = append(notes, "ttm 是最近十二个月："+ttm.Basis+"，没有同比；资产负债率是时点数，ttm 里为 null，用最近一期年报的")
	}
	return notes
}
