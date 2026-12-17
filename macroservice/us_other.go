package macroservice

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/alwqx/sec/provider/bls"
	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/provider/federalreserve"
	"github.com/alwqx/sec/provider/fiscaldata"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nyfed"
)

// 劳工统计局（BLS）、纽约联储、美联储、美国财政部来源的美国指标。

// USCPI 查询 CPI-U（Indicator 为 cpi）或核心 CPI-U（core-cpi）。
func USCPI(ctx context.Context, query IndicatorQuery) (*Result[*bls.CPIResult], error) {
	request := func(begin, end string) *bls.CPIRequest {
		return &bls.CPIRequest{Indicator: query.Indicator, Begin: begin, End: end}
	}
	return monthly(ctx, query.Common, "191301", func(begin, end string) error { return request(begin, end).Validate() }, Common.blsClient,
		func(c *bls.Client, ctx context.Context, begin, end string) (*bls.CPIResult, error) {
			return c.CPI(ctx, request(begin, end))
		},
		macrodata.CPI)
}

// PayrollsQuery 是非农就业查询；Releases 附带官方首次、第二次、第三次新增公布值。
type PayrollsQuery struct {
	Common
	Releases bool
}

// USPayrolls 查询非农就业岗位总数及月度变化。
func USPayrolls(ctx context.Context, query PayrollsQuery) (*Result[*bls.PayrollResult], error) {
	request := func(begin, end string) *bls.PayrollRequest {
		return &bls.PayrollRequest{Begin: begin, End: end, Releases: query.Releases}
	}
	return monthly(ctx, query.Common, "193901", func(begin, end string) error { return request(begin, end).Validate() }, Common.blsClient,
		func(c *bls.Client, ctx context.Context, begin, end string) (*bls.PayrollResult, error) {
			return c.Payrolls(ctx, request(begin, end))
		},
		macrodata.Payrolls)
}

// USEarningsHours 查询平均时薪（Indicator 为 earnings）或平均每周工时（weekly-hours）。
func USEarningsHours(ctx context.Context, query IndicatorQuery) (*Result[*bls.EarningsHoursResult], error) {
	request := func(begin, end string) *bls.EarningsHoursRequest {
		return &bls.EarningsHoursRequest{Indicator: query.Indicator, Begin: begin, End: end}
	}
	return monthly(ctx, query.Common, "200603", func(begin, end string) error { return request(begin, end).Validate() }, Common.blsClient,
		func(c *bls.Client, ctx context.Context, begin, end string) (*bls.EarningsHoursResult, error) {
			return c.EarningsHours(ctx, request(begin, end))
		},
		macrodata.EarningsHours)
}

// USLaborForce 查询失业率（Indicator 为 unemployment）或劳动参与率（participation）。
func USLaborForce(ctx context.Context, query IndicatorQuery) (*Result[*bls.LaborForceResult], error) {
	request := func(begin, end string) *bls.LaborForceRequest {
		return &bls.LaborForceRequest{Indicator: query.Indicator, Begin: begin, End: end}
	}
	return monthly(ctx, query.Common, "194801", func(begin, end string) error { return request(begin, end).Validate() }, Common.blsClient,
		func(c *bls.Client, ctx context.Context, begin, end string) (*bls.LaborForceResult, error) {
			return c.LaborForce(ctx, request(begin, end))
		},
		macrodata.LaborForce)
}

// USEFFR 查询纽约联储有效联邦基金利率；Begin、End 为所属日期 YYYYMMDD。
func USEFFR(ctx context.Context, query Common) (*Result[*nyfed.EFFRResult], error) {
	begin, end, err := usDays(query.Begin, query.End, query.now(), "20000703")
	if err != nil {
		return nil, invalid(err)
	}
	request := func(begin, end string) *nyfed.EFFRRequest { return &nyfed.EFFRRequest{Begin: begin, End: end} }
	client := func(c Common) (*nyfed.Client, error) {
		dir, err := c.cacheDir("nyfed")
		if err != nil {
			return nil, err
		}
		client := nyfed.NewClient(dir)
		client.Refresh = c.Refresh
		return client, nil
	}
	return fetchRange(ctx, query, begin, end, func(begin, end string) error { return request(begin, end).Validate() }, client,
		func(c *nyfed.Client, ctx context.Context, begin, end string) (*nyfed.EFFRResult, error) {
			return c.EFFR(ctx, request(begin, end))
		},
		macrodata.EFFR)
}

// USTargetRate 查询联邦基金目标区间及调整事件；Begin、End 为生效日期 YYYYMMDD。
func USTargetRate(ctx context.Context, query Common) (*Result[*federalreserve.TargetRateResult], error) {
	begin, end, err := usDays(query.Begin, query.End, query.now(), federalreserve.EarliestDate)
	if err != nil {
		return nil, invalid(err)
	}
	request := func(begin, end string) *federalreserve.TargetRateRequest {
		return &federalreserve.TargetRateRequest{Begin: begin, End: end}
	}
	client := func(c Common) (*federalreserve.Client, error) {
		dir, err := c.cacheDir("federalreserve")
		if err != nil {
			return nil, err
		}
		client := federalreserve.NewClient(dir)
		client.Refresh = c.Refresh
		return client, nil
	}
	return fetchRange(ctx, query, begin, end, func(begin, end string) error { return request(begin, end).Validate() }, client,
		func(c *federalreserve.Client, ctx context.Context, begin, end string) (*federalreserve.TargetRateResult, error) {
			return c.TargetRate(ctx, request(begin, end))
		},
		macrodata.TargetRate)
}

// USTreasuryCoverageStart 是美国国债平价收益率曲线的最早日期。
const USTreasuryCoverageStart = "19900102"

// usTreasuryDates 补全默认窗口：截至 UTC 今天，开始为截至日前29天（不早于覆盖起点），并校验区间。
func usTreasuryDates(begin, end string, now time.Time) (string, string, error) {
	today := now.UTC().Format("20060102")
	if end == "" {
		end = today
	}
	date, err := time.Parse("20060102", end)
	if err != nil || date.Format("20060102") != end {
		return "", "", fmt.Errorf("无效截至日期 %q，请使用 YYYYMMDD", end)
	}
	if end < USTreasuryCoverageStart {
		return "", "", fmt.Errorf("美国国债收益率曲线查询支持自%s起", USTreasuryCoverageStart)
	}
	if begin == "" {
		begin = date.AddDate(0, 0, -29).Format("20060102")
		if begin < USTreasuryCoverageStart {
			begin = USTreasuryCoverageStart
		}
	}
	if parsed, err := time.Parse("20060102", begin); err != nil || parsed.Format("20060102") != begin {
		return "", "", fmt.Errorf("无效开始日期 %q，请使用 YYYYMMDD", begin)
	}
	if begin > end {
		return "", "", fmt.Errorf("开始日期不能晚于截至日期")
	}
	if begin < USTreasuryCoverageStart {
		return "", "", fmt.Errorf("美国国债收益率曲线查询支持自%s起", USTreasuryCoverageStart)
	}
	if end > today {
		return "", "", fmt.Errorf("截至日期不能晚于UTC今天")
	}
	return begin, end, nil
}

// USTreasury 查询美国国债平价收益率曲线（1个月至30年期）；Begin、End 为 YYYYMMDD。
func USTreasury(ctx context.Context, query Common) (*Result[*bond.QueryBondResp], error) {
	begin, end, err := usTreasuryDates(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	cacheDir, err := query.cacheDir("bond")
	if err != nil {
		slog.Warn("创建美债缓存目录失败，降级为无缓存模式", "error", err)
		cacheDir = ""
	}
	start, _ := time.Parse("20060102", begin)
	finish, _ := time.Parse("20060102", end)
	result, err := bond.QueryBond(ctx, &bond.QueryBondReq{
		Start: start.Format("2006-01-02"), End: finish.Format("2006-01-02"), Strict: true, CacheDir: cacheDir, Refresh: query.Refresh,
	})
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.USTreasury(result, result.FetchedAt, begin, end) }), nil
}

// fiscalDays 补全美国财政部日度指标的默认窗口：截至 UTC 今天，开始为截至日前 days 天。
func fiscalDays(begin, end string, now time.Time, days int) (string, string, error) {
	if end == "" {
		end = now.UTC().Format("20060102")
	}
	if begin == "" {
		date, err := time.Parse("20060102", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至日期：%s", end)
		}
		begin = date.AddDate(0, 0, -days).Format("20060102")
	}
	return begin, end, nil
}

func fiscaldataClient(c Common) (*fiscaldata.Client, error) {
	dir, err := c.cacheDir("fiscaldata")
	if err != nil {
		return nil, err
	}
	client := fiscaldata.NewClient(dir)
	client.Refresh = c.Refresh
	return client, nil
}

// USDebt 查询国债每日记账发行、赎回及计算净额（DTS）；默认截至 UTC 今天，开始为截至日前6天。
func USDebt(ctx context.Context, query Common) (*Result[*fiscaldata.DebtResult], error) {
	begin, end, err := fiscalDays(query.Begin, query.End, query.now(), 6)
	if err != nil {
		return nil, invalid(err)
	}
	request := func(begin, end string) *fiscaldata.DebtRequest {
		return &fiscaldata.DebtRequest{Begin: begin, End: end}
	}
	return fetchRange(ctx, query, begin, end, func(begin, end string) error { return request(begin, end).Validate() }, fiscaldataClient,
		func(c *fiscaldata.Client, ctx context.Context, begin, end string) (*fiscaldata.DebtResult, error) {
			return c.Debt(ctx, request(begin, end))
		},
		macrodata.Debt)
}

// USDebtCash 查询国债官方现金发行、现金赎回及现金口径调整明细；默认截至 UTC 今天，开始为截至日前6天。
func USDebtCash(ctx context.Context, query Common) (*Result[*fiscaldata.CashResult], error) {
	begin, end, err := fiscalDays(query.Begin, query.End, query.now(), 6)
	if err != nil {
		return nil, invalid(err)
	}
	request := func(begin, end string) *fiscaldata.DebtRequest {
		return &fiscaldata.DebtRequest{Begin: begin, End: end}
	}
	return fetchRange(ctx, query, begin, end, func(begin, end string) error { return request(begin, end).Validate() }, fiscaldataClient,
		func(c *fiscaldata.Client, ctx context.Context, begin, end string) (*fiscaldata.CashResult, error) {
			return c.DebtCash(ctx, request(begin, end))
		},
		macrodata.DebtCash)
}

// AuctionsQuery 是国债拍卖查询；DateBasis 为 issue（发行日）或 auction（拍卖日）。
type AuctionsQuery struct {
	Common
	DateBasis string
}

// USAuctions 查询国债逐券发行日期、拍卖结果与再发行；默认截至 UTC 今天，开始为截至日前29天。
func USAuctions(ctx context.Context, query AuctionsQuery) (*Result[*fiscaldata.AuctionsResult], error) {
	begin, end, err := fiscalDays(query.Begin, query.End, query.now(), 29)
	if err != nil {
		return nil, invalid(err)
	}
	request := func(begin, end string) *fiscaldata.AuctionsRequest {
		return &fiscaldata.AuctionsRequest{Begin: begin, End: end, DateBasis: query.DateBasis}
	}
	return fetchRange(ctx, query.Common, begin, end, func(begin, end string) error { return request(begin, end).Validate() }, fiscaldataClient,
		func(c *fiscaldata.Client, ctx context.Context, begin, end string) (*fiscaldata.AuctionsResult, error) {
			return c.Auctions(ctx, request(begin, end))
		},
		macrodata.Auctions)
}
