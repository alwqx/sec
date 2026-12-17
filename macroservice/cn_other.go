package macroservice

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/marketcapgdp"
	"github.com/alwqx/sec/provider/chinabond"
	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/mof"
	"github.com/alwqx/sec/provider/mofcom"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/provider/pbc"
)

// 国家能源局、财政部、商务部、中债、交易所等来源的中国指标，以及克强指数合成视图。

func (c Common) neaClient() (*nea.Client, error) {
	dir, err := c.cacheDir("nea")
	if err != nil {
		return nil, err
	}
	client := nea.NewClient(dir)
	client.Refresh = c.Refresh
	return client, nil
}

// ElectricityQuery 是全社会用电量查询；Sectors 同时输出分产业与城乡居民拆分。
type ElectricityQuery struct {
	Common
	Sectors bool
}

// CNElectricity 查询全社会用电量（国家能源局）；默认截至北京时间上个月，最早 nea.EarliestMonth。
func CNElectricity(ctx context.Context, query ElectricityQuery) (*Result[*nea.ElectricityResult], error) {
	begin, end, err := cstMonths(query.Begin, query.End, query.now(), nea.EarliestMonth)
	if err != nil {
		return nil, invalid(err)
	}
	req := &nea.ElectricityRequest{Begin: begin, End: end, Sectors: query.Sectors}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.neaClient()
	if err != nil {
		return nil, err
	}
	result, err := client.ElectricityConsumption(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.ElectricityConsumption(result) }), nil
}

// KeqiangQuery 是克强指数查询；PowerProxy 为 keqiang.PowerConsumption 或 keqiang.PowerGeneration。
type KeqiangQuery struct {
	Common
	PowerProxy string
}

// KeqiangInputs 是克强指数三个分项的输入数据。
type KeqiangInputs struct {
	Rail, Power []keqiang.Point
	Loans       []pbc.LoanObservation
}

// keqiangFetch 便于测试替换分项取数（见 StubKeqiangInputs）。
var keqiangFetch = fetchKeqiangInputs

// StubKeqiangInputs 在测试中替换克强指数的分项取数，返回恢复原实现的函数。仅供测试使用；它修改包级变量，调用它的测试不能并行运行。
func StubKeqiangInputs(fetch func(ctx context.Context, query Common, begin, end, proxy string) (*KeqiangInputs, error)) (restore func()) {
	original := keqiangFetch
	keqiangFetch = fetch
	return func() { keqiangFetch = original }
}

func fetchKeqiangInputs(ctx context.Context, query Common, begin, end, proxy string) (*KeqiangInputs, error) {
	stats, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	in := &KeqiangInputs{}
	rail, err := stats.RailFreight(ctx, nbs.VolumeRequest{Begin: begin, End: end})
	if err != nil {
		return nil, fmt.Errorf("铁路货运量: %w", err)
	}
	in.Rail = keqiang.FromVolume(rail)
	if proxy == keqiang.PowerGeneration {
		power, err := stats.PowerGeneration(ctx, nbs.VolumeRequest{Begin: begin, End: end})
		if err != nil {
			return nil, fmt.Errorf("发电量: %w", err)
		}
		in.Power = keqiang.FromVolume(power)
	} else {
		client, err := query.neaClient()
		if err != nil {
			return nil, err
		}
		result, err := client.ElectricityConsumption(ctx, &nea.ElectricityRequest{Begin: begin, End: end})
		if err != nil {
			return nil, fmt.Errorf("全社会用电量: %w", err)
		}
		in.Power = keqiang.FromElectricity(result)
	}
	client, err := query.pbcClient()
	if err != nil {
		return nil, err
	}
	in.Loans, err = client.RMBLoanBalances(ctx, pbc.LoanRequest{Begin: keqiang.LoansBegin(begin), End: end})
	if err != nil {
		return nil, fmt.Errorf("人民币贷款: %w", err)
	}
	return in, nil
}

// keqiangMonths 补全默认窗口：截至北京时间上个月，开始为最早可算月份 keqiang.EarliestMonth。
func keqiangMonths(begin, end string, now time.Time) (string, string, error) {
	if end == "" {
		end = lastMonth(now.In(beijing))
	}
	if begin == "" {
		begin = keqiang.EarliestMonth
	}
	if err := keqiang.ValidateMonths(begin, end); err != nil {
		return "", "", err
	}
	return begin, end, nil
}

// CNKeqiang 计算克强指数合成视图（权重为市场惯例，不是官方定义）。
func CNKeqiang(ctx context.Context, query KeqiangQuery) (*Result[*keqiang.Result], error) {
	begin, end, err := keqiangMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	if err := keqiang.ValidateProxy(query.PowerProxy); err != nil {
		return nil, invalid(err)
	}
	in, err := keqiangFetch(ctx, query.Common, begin, end, query.PowerProxy)
	if err != nil {
		return nil, err
	}
	result, err := keqiang.Compute(begin, end, query.PowerProxy, in.Rail, in.Power, in.Loans)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.Keqiang(result) }), nil
}

// cnTreasuryDates 补全默认窗口：截至北京时间今天，开始为截至日前29天（不早于中债覆盖起点），并校验区间。
func cnTreasuryDates(begin, end string, now time.Time) (string, string, error) {
	today := now.In(beijing).Format("20060102")
	if end == "" {
		end = today
	}
	if begin == "" {
		date, err := time.Parse("20060102", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至日期: %s", end)
		}
		begin = date.AddDate(0, 0, -29).Format("20060102")
		if begin < chinabond.CoverageStart {
			begin = chinabond.CoverageStart
		}
	}
	for _, date := range []string{begin, end} {
		if _, err := time.Parse("20060102", date); err != nil || len(date) != 8 {
			return "", "", fmt.Errorf("无效日期 %q，请使用 YYYYMMDD", date)
		}
	}
	if begin > end {
		return "", "", fmt.Errorf("开始日期不能晚于截至日期")
	}
	if begin < chinabond.CoverageStart {
		return "", "", fmt.Errorf("国债收益率曲线查询支持自20060301起")
	}
	if end > today {
		return "", "", fmt.Errorf("截至日期不能晚于北京时间今天")
	}
	// 与中债 provider 的校验一致：单次区间小于一年，在这里校验以便作为参数错误返回。
	start, _ := time.Parse("20060102", begin)
	finish, _ := time.Parse("20060102", end)
	if !finish.Before(start.AddDate(1, 0, 0)) {
		return "", "", fmt.Errorf("单次国债查询区间需按日期升序且小于一年")
	}
	return begin, end, nil
}

// CNTreasury 查询中债国债到期收益率曲线；Begin、End 为 YYYYMMDD，单次区间需小于一年。
func CNTreasury(ctx context.Context, query Common) (*Result[*chinabond.GetChinaBondResp], error) {
	begin, end, err := cnTreasuryDates(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	cacheDir, err := query.cacheDir("chinabond")
	if err != nil {
		slog.Warn("创建中债缓存目录失败，降级为无缓存模式", "error", err)
		cacheDir = ""
	}
	client := chinabond.NewClient(cacheDir)
	client.Refresh = query.Refresh
	start, _ := time.Parse("20060102", begin)
	finish, _ := time.Parse("20060102", end)
	result, err := client.GetChinaBond(ctx, &chinabond.GetChinaBondReq{Start: start.Format("2006-01-02"), End: finish.Format("2006-01-02")})
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) {
		source := result.SourceURL
		if source == "" {
			source = chinabond.HistoryQueryURL
		}
		return macrodata.CNTreasury(result, source, result.FetchedAt, begin, end)
	}), nil
}

// FiscalQuery 是中国财政收支查询；Budget 为 all、general 或 fund。
type FiscalQuery struct {
	Common
	Budget string
}

// CNFiscal 查询全国一般公共预算、政府性基金累计收支；默认截至北京时间上个月，最早201501。
func CNFiscal(ctx context.Context, query FiscalQuery) (*Result[*mof.FiscalResult], error) {
	begin, end, err := cstMonths(query.Begin, query.End, query.now(), "201501")
	if err != nil {
		return nil, invalid(err)
	}
	req := &mof.FiscalRequest{Begin: begin, End: end, Budget: query.Budget}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	dir, err := query.cacheDir("mof")
	if err != nil {
		return nil, err
	}
	client := mof.NewClient(dir)
	client.Refresh = query.Refresh
	result, err := client.Fiscal(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.CNFiscal(result) }), nil
}

// cnTradeMonths 补全商务部贸易指标的默认窗口：截至北京时间上个月，开始为截至月份前11个月。
func cnTradeMonths(begin, end string, now time.Time) (string, string, error) {
	now = now.In(beijing)
	if end == "" {
		end = lastMonth(now)
	}
	if begin == "" {
		date, err := time.ParseInLocation("200601", end, beijing)
		if err != nil {
			return "", "", fmt.Errorf("无效截至月份：%s", end)
		}
		begin = date.AddDate(0, -11, 0).Format("200601")
	}
	return begin, end, nil
}

func (c Common) mofcomClient() (*mofcom.Client, error) {
	dir, err := c.cacheDir("mofcom")
	if err != nil {
		return nil, err
	}
	client := mofcom.NewClient(dir)
	client.Refresh = c.Refresh
	return client, nil
}

// TradeQuery 是中国货物贸易查询；PartnersCurrency 为伙伴统计币种 usd 或 cny。
type TradeQuery struct {
	Common
	PartnersCurrency string
}

// CNTrade 查询中国货物进出口、贸易差额及主要伙伴结构。
func CNTrade(ctx context.Context, query TradeQuery) (*Result[*mofcom.TradeResult], error) {
	begin, end, err := cnTradeMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := &mofcom.TradeRequest{Begin: begin, End: end, PartnerCurrency: query.PartnersCurrency}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.mofcomClient()
	if err != nil {
		return nil, err
	}
	result, err := client.Trade(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.CNTrade(result) }), nil
}

// CNServicesTrade 查询中国服务贸易月度进出口与差额。
func CNServicesTrade(ctx context.Context, query Common) (*Result[*mofcom.ServicesResult], error) {
	begin, end, err := cnTradeMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := &mofcom.ServicesRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	client, err := query.mofcomClient()
	if err != nil {
		return nil, err
	}
	result, err := client.Services(ctx, req)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.CNServices(result) }), nil
}

// marketCapGDPMonths 补全默认窗口：截至上一个已结束月份，开始为截至月份前11个月（不早于交易所数据起点），并校验区间。
func marketCapGDPMonths(begin, end string, now time.Time) (string, string, error) {
	if end == "" {
		end = cnexchange.LastCompletedMonth(now)
	}
	if begin == "" {
		date, err := time.Parse("200601", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至月份: %s", end)
		}
		begin = date.AddDate(0, -11, 0).Format("200601")
		if begin < cnexchange.EarliestMonth {
			begin = cnexchange.EarliestMonth
		}
	}
	if err := (&cnexchange.MarketCapRequest{Begin: begin, End: end}).Validate(now); err != nil {
		return "", "", err
	}
	return begin, end, nil
}

// CNMarketCapGDP 计算沪深股票总市值 / 名义GDP（月度）。
func CNMarketCapGDP(ctx context.Context, query Common) (*Result[*marketcapgdp.Result], error) {
	now := query.now()
	begin, end, err := marketCapGDPMonths(query.Begin, query.End, now)
	if err != nil {
		return nil, invalid(err)
	}
	dir, err := query.cacheDir("cnexchange")
	if err != nil {
		return nil, err
	}
	exchange := cnexchange.NewClient(dir)
	exchange.Refresh = query.Refresh
	stats, err := query.nbsClient()
	if err != nil {
		return nil, err
	}
	caps, err := exchange.MarketCap(ctx, &cnexchange.MarketCapRequest{Begin: begin, End: end})
	if err != nil {
		return nil, err
	}
	gdpBegin, gdpEnd, err := marketcapgdp.CNGDPQuarterRange(begin, end)
	if err != nil {
		return nil, err
	}
	gdp, err := stats.NominalGDP(ctx, &nbs.GDPRequest{Begin: gdpBegin, End: gdpEnd})
	if err != nil {
		return nil, err
	}
	result, err := marketcapgdp.CN(caps, gdp)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return macrodata.MarketCapGDP(result) }), nil
}
