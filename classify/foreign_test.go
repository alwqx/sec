package classify

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/stretchr/testify/require"
)

func TestNormalizeHKCode(t *testing.T) {
	for in, want := range map[string]string{"700": "00700", "00700": "00700", "HK00700": "00700", "00700.HK": "00700", "hk9988": "09988"} {
		got, ok := NormalizeHKCode(in)
		require.True(t, ok, in)
		require.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "600519", "AAPL", "HK", "123456"} {
		_, ok := NormalizeHKCode(in)
		require.False(t, ok, in)
	}
}

func TestHoldingMarket(t *testing.T) {
	require.Equal(t, HoldingMarketA, HoldingMarket("600519"))
	require.Equal(t, HoldingMarketHK, HoldingMarket("00700"))
	require.Equal(t, HoldingMarketUS, HoldingMarket("NVDA"))
	require.Equal(t, HoldingMarketUS, HoldingMarket("brk.b"))
	require.Equal(t, "", HoldingMarket(""))
	require.Equal(t, "", HoldingMarket("贵州茅台"))
}

func TestLoadHK(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	calls := 0
	var fetchErr error
	store := &Store{Dir: t.TempDir(), Now: func() time.Time { return now }, FetchHK: func(context.Context) ([]eastmoney.HKIndustry, error) {
		calls++
		if fetchErr != nil {
			return nil, fetchErr
		}
		return []eastmoney.HKIndustry{{Code: "00700", Name: "腾讯控股", Industry: "软件服务"}, {Code: "00005", Name: "汇丰控股", Industry: "银行"}}, nil
	}}
	ctx := context.Background()
	list, err := store.LoadHK(ctx)
	require.NoError(t, err)
	item, ok := list.Lookup("700")
	require.True(t, ok)
	require.Equal(t, "软件服务", item.Industry)
	_, ok = list.Lookup("09988")
	require.False(t, ok)

	// 有效期内用本地文件。
	_, err = store.LoadHK(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, calls)

	// 过期后重新获取，失败时退回本地旧数据。
	now = now.Add(8 * 24 * time.Hour)
	fetchErr = errors.New("超时")
	list, err = store.LoadHK(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	require.Len(t, list.Items, 2)

	// 没有本地数据时报错。
	empty := &Store{Dir: t.TempDir(), FetchHK: store.FetchHK}
	_, err = empty.LoadHK(ctx)
	require.ErrorContains(t, err, "超时")
}

func TestLookupUSSIC(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	var fetched []string
	fetch := func(_ context.Context, ticker string) (USCompany, error) {
		fetched = append(fetched, ticker)
		switch ticker {
		case "AAPL":
			return USCompany{CIK: 320193, Name: "Apple Inc.", SIC: "3571", SICDescription: "Electronic Computers"}, nil
		case "MSFT":
			return USCompany{CIK: 789019, Name: "MICROSOFT CORP", SIC: "7372", SICDescription: "Services-Prepackaged Software"}, nil
		case "TIMEOUT":
			return USCompany{}, errors.New("网络超时")
		}
		return USCompany{}, fmt.Errorf("%w：%s", ErrUSNotFound, ticker)
	}
	store := &Store{Dir: dir, Now: func() time.Time { return now }, FetchUS: fetch}
	ctx := context.Background()
	res, err := store.LookupUSSIC(ctx, []string{"aapl", "MSFT", "AAPL", "ZZZZ"}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"AAPL", "MSFT", "ZZZZ"}, fetched, "重复的代码只查一次")
	require.Equal(t, "3571", res.Companies["AAPL"].SIC)
	require.ErrorIs(t, res.Errors["ZZZZ"], ErrUSNotFound)

	// 查不到的代码负缓存 7 天：不再访问网络，也不算进缓存的股票列表；网络错误不缓存。
	fetched = nil
	res, err = store.LookupUSSIC(ctx, []string{"ZZZZ", "TIMEOUT"}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"TIMEOUT"}, fetched)
	require.ErrorIs(t, res.Errors["ZZZZ"], ErrUSNotFound)
	require.NotErrorIs(t, res.Errors["TIMEOUT"], ErrUSNotFound)
	fetched = nil
	_, err = store.LookupUSSIC(ctx, []string{"TIMEOUT"}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"TIMEOUT"}, fetched, "网络错误下次重查")
	now = now.Add(8 * 24 * time.Hour)
	fetched = nil
	_, err = store.LookupUSSIC(ctx, []string{"ZZZZ"}, true)
	require.NoError(t, err)
	require.Equal(t, []string{"ZZZZ"}, fetched, "负缓存过期后重查，allowStale 不延长负缓存")
	now = now.Add(-8 * 24 * time.Hour)
	fetched = nil

	// 缓存命中，不再访问网络；没有 FetchUS 时也能读缓存。
	fetched = nil
	res, err = store.LookupUSSIC(ctx, []string{"AAPL"}, false)
	require.NoError(t, err)
	require.Empty(t, fetched)
	require.Equal(t, "Apple Inc.", res.Companies["AAPL"].Name)
	offline := &Store{Dir: dir}
	res, err = offline.LookupUSSIC(ctx, []string{"MSFT", "NVDA"}, false)
	require.NoError(t, err)
	require.Equal(t, "7372", res.Companies["MSFT"].SIC)
	require.ErrorIs(t, res.Errors["NVDA"], ErrNoUSFetcher)
	cache, err := offline.ReadUSSIC()
	require.NoError(t, err)
	require.Equal(t, []string{"AAPL", "MSFT"}, cache.SortedTickers())

	// 过期后重新查询；allowStale 时直接用过期缓存。
	now = now.Add(100 * 24 * time.Hour)
	_, err = store.LookupUSSIC(ctx, []string{"AAPL"}, true)
	require.NoError(t, err)
	require.Empty(t, fetched)
	_, err = store.LookupUSSIC(ctx, []string{"AAPL"}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"AAPL"}, fetched)

	// ctx 已取消：没查的记入 Skipped，缓存里有的照常返回。
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	fetched = nil
	res, err = (&Store{Dir: dir, Now: store.Now, FetchUS: fetch}).LookupUSSIC(cancelled, []string{"MSFT", "NVDA", "AMD"}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"NVDA", "AMD"}, res.Skipped)
	require.Contains(t, res.Companies, "MSFT")
}

func TestClassifyCrossBorderETF(t *testing.T) {
	in := ETFInput{Code: "513100", Name: "纳指ETF", FullName: "国泰纳斯达克100交易型开放式指数证券投资基金", Type: "指数型-海外股票", Tracking: "纳斯达克100指数", Listed: true}
	report := &eastmoney.FundHoldingsReport{Code: "513100", ReportDate: "2026-06-30", Full: true, Holdings: []eastmoney.FundHolding{
		{Code: "NVDA", Name: "英伟达", Weight: 30},
		{Code: "AAPL", Name: "苹果", Weight: 20},
		{Code: "AMZN", Name: "亚马逊", Weight: 10},
		{Code: "00700", Name: "腾讯控股", Weight: 10},
		{Code: "600519", Name: "贵州茅台", Weight: 5},
		{Code: "SPAC", Name: "空白支票", Weight: 5},
		{Code: "ZZZZ", Name: "没查到", Weight: 5},
	}}
	sw := &Dataset{Scheme: SW2021, Since: SW2021Since,
		Industries:  []Industry{{Code: "340000", Name: "食品饮料", Level: 1}},
		Memberships: []Membership{{Security: "600519", Code: "340000", StartDate: "2021-07-30"}}}
	src := GICSHoldingSources{
		SW: sw,
		HK: &HKIndustryList{Items: map[string]eastmoney.HKIndustry{"00700": {Code: "00700", Industry: "软件服务"}}},
		US: map[string]USCompany{
			"NVDA": {SIC: "3674"}, "AAPL": {SIC: "3571"}, "AMZN": {SIC: "5961"}, "SPAC": {SIC: "6770"},
		},
	}
	res := ClassifyCrossBorderETF(in, report, nil, src, "1 只美股持仓在 30s 内没来得及查询 SIC")
	require.NotNil(t, res)
	require.Equal(t, ETFCategoryCrossBorder, res.Category)
	exp := res.Exposure
	require.NotNil(t, exp)
	require.Equal(t, GICS, exp.Scheme)
	require.Equal(t, ETFReportScopeFull, exp.ReportScope)
	require.Equal(t, 85.0, exp.TotalWeight)
	require.Equal(t, 75.0, exp.CoveredWeight)
	require.Equal(t, 2, exp.UnmatchedCount, "空白支票公司和没查到的")
	require.Equal(t, "信息技术", exp.PrimaryL1)
	require.Equal(t, "45", exp.PrimaryL1Code)
	require.Equal(t, "信息技术", exp.Level1[0].Name)
	require.InDelta(t, 80.0, exp.Level1[0].Weight, 0.01, "(30+20+10)/75")
	require.Empty(t, exp.Level2)
	require.Contains(t, exp.Note, "2 只持仓股票未查到行业")
	require.Contains(t, exp.Note, "没来得及查询")

	// 没有持仓、持仓获取失败、全部未匹配、非跨境。
	res = ClassifyCrossBorderETF(in, nil, nil, src, "")
	require.Nil(t, res.Exposure)
	require.Contains(t, res.ExposureNote, "未获取到股票持仓明细")
	res = ClassifyCrossBorderETF(in, nil, errors.New("超时"), src, "")
	require.Contains(t, res.ExposureNote, "持仓获取失败")
	res = ClassifyCrossBorderETF(in, report, nil, GICSHoldingSources{}, "SEC 不可用")
	require.Equal(t, "持仓股票均未匹配到 GICS 一级板块（SEC 不可用）", res.ExposureNote)
	require.Nil(t, ClassifyCrossBorderETF(ETFInput{Code: "510300", Name: "沪深300ETF", Type: "指数型-股票", Tracking: "沪深300指数", Listed: true}, report, nil, src, ""))

	require.Equal(t, []string{"NVDA", "AAPL", "AMZN", "SPAC", "ZZZZ"}, CrossBorderHoldingCodes(report, HoldingMarketUS))
	require.Equal(t, []string{"00700"}, CrossBorderHoldingCodes(report, HoldingMarketHK))
}
