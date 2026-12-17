package macroservice

import (
	"context"
	"fmt"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/pbc"
)

// 人民银行（PBC）指标。月度指标 Begin、End 为 YYYYMM，日期型指标为 YYYYMMDD。

// cnMonths 补全中国月度指标的默认窗口：截至本地时区上个月，开始为截至月份前11个月。
func cnMonths(begin, end string, now time.Time) (string, string, error) {
	return monthsBack(begin, end, lastMonth(now), "")
}

// CNLPRQuery 是 LPR 月度报价查询；Begin、End 为 YYYYMM。
type CNLPRQuery struct{ Common }

// CNLPR 查询1年期、5年期以上LPR月度报价（人民银行授权全国银行间同业拆借中心公布）。
func CNLPR(ctx context.Context, query CNLPRQuery) (*Result[[]pbc.LPRObservation], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := pbc.LPRRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	items, err := client.LPR(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.LPR(items, begin, end) }), nil
}

// CNMoney 查询 M1、M2 余额及同比。
func CNMoney(ctx context.Context, query Common) (*Result[[]pbc.MoneySupplyObservation], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := pbc.MoneySupplyRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	items, err := client.MoneySupply(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.CNMoney(items, begin, end) }), nil
}

// cnMonthsFrom 是 cnMonths，未指定开始月份时不早于 earliest（截至月份更早时保持默认窗口，交给请求校验报错）。
func cnMonthsFrom(query Common, earliest string) (string, string, error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return "", "", err
	}
	if query.Begin == "" && begin < earliest && earliest <= end {
		begin = earliest
	}
	return begin, end, nil
}

// CNFinancing 查询社会融资规模存量、同比、月度增量及融资结构。
func CNFinancing(ctx context.Context, query Common) (*Result[[]pbc.FinancingObservation], error) {
	begin, end, err := cnMonthsFrom(query, "201701")
	if err != nil {
		return nil, invalid(err)
	}
	req := pbc.FinancingRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	items, err := client.SocialFinancing(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.Financing(items, begin, end) }), nil
}

// CNLoans 查询金融机构人民币贷款余额、同比及居民/企业期限结构。
func CNLoans(ctx context.Context, query Common) (*Result[[]pbc.LoanObservation], error) {
	begin, end, err := cnMonthsFrom(query, "202001")
	if err != nil {
		return nil, invalid(err)
	}
	req := pbc.LoanRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	items, err := client.RMBLoans(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(nonNil(items), func() (*macrodata.Dataset, error) { return macrodata.Loans(items, begin, end) }), nil
}

// depositMonths 补全默认窗口：截至北京时间上个月，开始为截至月份前11个月（不早于202101）。
func depositMonths(query Common) (string, string, error) {
	begin, end, err := cstMonths(query.Begin, query.End, query.now(), "202101")
	if err != nil {
		return "", "", err
	}
	return begin, end, (&pbc.DepositRequest{Begin: begin, End: end}).Validate()
}

// CNDeposits 查询住户人民币存款月末余额、计算同比及报告新增。
func CNDeposits(ctx context.Context, query Common) (*Result[*pbc.DepositResult], error) {
	begin, end, err := depositMonths(query)
	if err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	result, err := client.RMBDeposits(ctx, &pbc.DepositRequest{Begin: begin, End: end})
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.Deposits(result) }), nil
}

// sinceDays 补全事件型指标的默认窗口：开始为覆盖起点 start，截至北京时间今天。
func sinceDays(query Common, start string) (string, string) {
	begin, end := query.Begin, query.End
	if begin == "" {
		begin = start
	}
	if end == "" {
		end = query.now().In(beijing).Format("20060102")
	}
	return begin, end
}

// CNReverseRepo 查询七天逆回购政策利率调整公告（自20240722起）；Begin、End 为生效日期。
func CNReverseRepo(ctx context.Context, query Common) (*Result[pbc.ReverseRepoResult], error) {
	begin, end := sinceDays(query, pbc.ReverseRepoCoverageStart)
	req := pbc.ReverseRepoRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	result, err := client.ReverseRepo(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.ReverseRepo(&result) }), nil
}

// CNRRR 查询人民币存款准备金率调整（自2006年起）；Begin、End 为生效日期。
func CNRRR(ctx context.Context, query Common) (*Result[pbc.RRRResult], error) {
	begin, end := sinceDays(query, pbc.RRRCoverageStart)
	req := pbc.RRRRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	result, err := client.RRR(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.RRR(&result) }), nil
}

// CNReverseRepoHistory 查询固定利率机制切换前的七天逆回购中标利率历史；Begin、End 为公告公布日期，
// 默认截至已核验日期、开始为截至日期前12个月。
func CNReverseRepoHistory(ctx context.Context, query Common) (*Result[pbc.ReverseRepoHistoryResult], error) {
	begin, end := query.Begin, query.End
	if end == "" {
		end = pbc.ReverseRepoHistoryVerifiedThrough
	}
	if begin == "" {
		endDate, err := time.Parse("20060102", end)
		if err != nil {
			return nil, invalid(fmt.Errorf("无效截至日期: %s", end))
		}
		begin = endDate.AddDate(-1, 0, 0).Format("20060102")
		if begin < pbc.ReverseRepoHistoryCoverageStart {
			begin = pbc.ReverseRepoHistoryCoverageStart
		}
	}
	req := pbc.ReverseRepoHistoryRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	result, err := client.ReverseRepoHistory(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.ReverseRepoHistory(&result) }), nil
}
