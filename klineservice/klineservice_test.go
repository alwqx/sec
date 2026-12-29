package klineservice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/stretchr/testify/require"
)

func day(text string) time.Time {
	parsed, err := time.Parse("2006-01-02", text)
	if err != nil {
		panic(err)
	}
	return parsed
}

// stub 替换两个取数函数，记录调用的是哪个以及 required 参数。
func stub(t *testing.T, quotes []*eastmoney.Quote, fallback string, err error) *[]string {
	t.Helper()
	origFrom, origRatio := getFrom, getPreferRatio
	t.Cleanup(func() { getFrom, getPreferRatio = origFrom, origRatio })
	calls := []string{}
	getFrom = func(_ context.Context, _ *eastmoney.GetQuoteHistoryReq, required string) (*history.Result, error) {
		calls = append(calls, "from:"+required)
		if err != nil {
			return nil, err
		}
		return &history.Result{Quotes: quotes, Note: "note"}, nil
	}
	getPreferRatio = func(_ context.Context, _ *eastmoney.GetQuoteHistoryReq, required string) (*history.Result, string, error) {
		calls = append(calls, "ratio:"+required)
		if err != nil {
			return nil, "", err
		}
		return &history.Result{Quotes: quotes}, fallback, nil
	}
	return &calls
}

func TestFetchSplitsWarmup(t *testing.T) {
	quotes := []*eastmoney.Quote{{Date: day("2026-01-02")}, nil, {Date: day("2026-01-05")}, {Date: day("2026-01-06")}}
	calls := stub(t, quotes, "", nil)
	series, err := Fetch(context.Background(), Query{Req: &eastmoney.GetQuoteHistoryReq{Begin: "20250101"}, Begin: day("2026-01-05")})
	require.NoError(t, err)
	require.Equal(t, []string{"from:20260105"}, *calls, "备用数据须覆盖到结果区间第一天")
	require.Len(t, series.Quotes, 3, "去掉空记录")
	require.Equal(t, 1, series.First)
	require.Equal(t, day("2026-01-05"), series.InRange()[0].Date)
	require.Len(t, series.InRange(), 2)
	require.Equal(t, "note", series.Result.Note)
	require.Empty(t, series.Fallback)
}

func TestFetchBeginOnNonTradingDay(t *testing.T) {
	stub(t, []*eastmoney.Quote{{Date: day("2026-01-02")}, {Date: day("2026-01-05")}}, "", nil)
	series, err := Fetch(context.Background(), Query{Req: &eastmoney.GetQuoteHistoryReq{}, Begin: day("2026-01-03")})
	require.NoError(t, err)
	require.Equal(t, 1, series.First, "开始日休市时从下一交易日开始")
}

func TestFetchNoQuotesInRange(t *testing.T) {
	stub(t, []*eastmoney.Quote{{Date: day("2026-01-02")}}, "", nil)
	series, err := Fetch(context.Background(), Query{Req: &eastmoney.GetQuoteHistoryReq{}, Begin: day("2026-02-01")})
	require.NoError(t, err)
	require.Equal(t, len(series.Quotes), series.First)
	require.Empty(t, series.InRange())
}

func TestFetchPreferRatio(t *testing.T) {
	calls := stub(t, []*eastmoney.Quote{{Date: day("2026-01-05")}}, "新浪复权因子不可用，改用前复权", nil)
	series, err := Fetch(context.Background(), Query{Req: &eastmoney.GetQuoteHistoryReq{}, Begin: day("2026-01-05"), PreferRatio: true})
	require.NoError(t, err)
	require.Equal(t, []string{"ratio:20260105"}, *calls)
	require.Equal(t, "新浪复权因子不可用，改用前复权", series.Fallback)
	require.Equal(t, 0, series.First)
}

func TestFetchErrors(t *testing.T) {
	stub(t, nil, "", history.ErrRangeNotCovered)
	_, err := Fetch(context.Background(), Query{Req: &eastmoney.GetQuoteHistoryReq{}, Begin: day("2026-01-05")})
	require.ErrorIs(t, err, history.ErrRangeNotCovered, "保留错误链，调用方按错误类型给出提示")

	_, err = Fetch(context.Background(), Query{Begin: day("2026-01-05")})
	require.Error(t, err)
	require.False(t, errors.Is(err, history.ErrRangeNotCovered))
}

// Begin 带时分秒或不是 UTC 时，按它的日期定位，不会跳过当天。
func TestFetchNormalizesBegin(t *testing.T) {
	quotes := []*eastmoney.Quote{{Date: day("2026-01-02")}, {Date: day("2026-01-05")}, {Date: day("2026-01-06")}}
	for _, begin := range []time.Time{
		time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 5, 23, 30, 0, 0, time.FixedZone("CST", 8*3600)),
	} {
		calls := stub(t, quotes, "", nil)
		series, err := Fetch(context.Background(), Query{Req: &eastmoney.GetQuoteHistoryReq{}, Begin: begin})
		require.NoError(t, err)
		require.Equal(t, []string{"from:20260105"}, *calls)
		require.Equal(t, 1, series.First, begin.String())
	}
}
