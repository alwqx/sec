package valuation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/stretchr/testify/require"
)

// slowCall 模拟慢的上游请求：ctx 取消时立即返回，否则 5 秒后返回 nil；取消次数记入 canceled。
func slowCall(ctx context.Context, canceled *atomic.Int32) error {
	select {
	case <-ctx.Done():
		canceled.Add(1)
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return nil
	}
}

// 必需请求很快失败时，函数应在远少于慢请求耗时（5 秒）内返回。
const failFastBudget = time.Second

func TestAnalyzeHKRequiredFailureCancelsOthers(t *testing.T) {
	origFin, origHist, origFb, origDiv, origVal, origProf, origSina, origAnn, origFX :=
		getHKFinancials, getHKQuoteHistory, getHKFallbackBars, getHKDividends, getHKValuation, getHKProfile, getHKQuoteProfile, getHKResultsAnns, getHKFXToHKD
	t.Cleanup(func() {
		getHKFinancials, getHKQuoteHistory, getHKFallbackBars, getHKDividends, getHKValuation, getHKProfile, getHKQuoteProfile, getHKResultsAnns, getHKFXToHKD =
			origFin, origHist, origFb, origDiv, origVal, origProf, origSina, origAnn, origFX
	})

	var canceled, fallbackCalls atomic.Int32
	getHKQuoteHistory = func(ctx context.Context, _ *eastmoney.GetQuoteHistoryReq) (*history.Result, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getHKFallbackBars = func(context.Context, string, time.Time, time.Time) ([]*eastmoney.Quote, error) {
		fallbackCalls.Add(1)
		return nil, errors.New("不应在取消后请求腾讯备用日线")
	}
	getHKDividends = func(ctx context.Context, _ string) ([]*eastmoney.HKDividend, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getHKValuation = func(ctx context.Context, _ string) (*float64, *float64, error) {
		return nil, nil, slowCall(ctx, &canceled)
	}
	getHKProfile = func(ctx context.Context, _ string) (*eastmoney.HKProfile, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getHKQuoteProfile = func(ctx context.Context, _ *types.InfoOptions) (*sina.CorpProfile, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getHKResultsAnns = func(ctx context.Context, _, _, _ string) ([]hkResultAnn, error) { return nil, slowCall(ctx, &canceled) }
	getHKFXToHKD = func(context.Context, string, string, string) (*hkFXSeries, error) { return &hkFXSeries{}, nil }

	// 财报失败：日线（含备用日线）和可选请求都被取消，错误文案不变。
	boom := errors.New("finance boom")
	getHKFinancials = func(context.Context, *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) {
		time.Sleep(10 * time.Millisecond)
		return nil, boom
	}
	start := time.Now()
	_, err := AnalyzeHK(context.Background(), "HK00700", DefaultDCFParams())
	require.Less(t, time.Since(start), failFastBudget)
	require.ErrorIs(t, err, boom)
	require.EqualError(t, err, "获取港股财务报表失败: finance boom", "日线被取消不应盖过真正的失败原因")
	require.EqualValues(t, 6, canceled.Load(), "日线、分红、估值、公司资料、新浪行情和公告都应被取消")
	require.Zero(t, fallbackCalls.Load())

	// 港股 ETF 没有财报：ErrNoData 语义不变，同样不等日线。
	canceled.Store(0)
	getHKFinancials = func(context.Context, *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) {
		return nil, eastmoney.ErrHKNoFinancials
	}
	start = time.Now()
	_, err = AnalyzeHK(context.Background(), "HK02800", DefaultDCFParams())
	require.Less(t, time.Since(start), failFastBudget)
	require.ErrorIs(t, err, ErrNoData)

	// 日线失败（东方财富和腾讯备用都失败）时，财报请求被取消，报告日线的错误。
	canceled.Store(0)
	getHKFinancials = func(ctx context.Context, _ *eastmoney.HKFinancialsReq) (*eastmoney.HKFinancials, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getHKQuoteHistory = func(context.Context, *eastmoney.GetQuoteHistoryReq) (*history.Result, error) {
		return nil, errors.New("em boom")
	}
	getHKFallbackBars = func(context.Context, string, time.Time, time.Time) ([]*eastmoney.Quote, error) {
		return nil, errors.New("tencent boom")
	}
	start = time.Now()
	_, err = AnalyzeHK(context.Background(), "HK00700", DefaultDCFParams())
	require.Less(t, time.Since(start), failFastBudget)
	require.EqualError(t, err, "获取港股历史行情失败: 东方财富: em boom；腾讯备用: tencent boom")
	require.EqualValues(t, 6, canceled.Load(), "财报、分红、估值、公司资料、新浪行情和公告都应被取消")
}

func TestAnalyzeRequiredFailureCancelsOthers(t *testing.T) {
	origHistory, origReports, origPlans, origSina, origTreasury := getValuationHistory, getPerformanceReports, getDividendPlans, querySinaDividends, getTreasury10Y
	t.Cleanup(func() {
		getValuationHistory, getPerformanceReports, getDividendPlans, querySinaDividends, getTreasury10Y = origHistory, origReports, origPlans, origSina, origTreasury
	})
	var canceled atomic.Int32
	getTreasury10Y = func(ctx context.Context, _ string, _ time.Time) (*TreasuryYield, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getValuationHistory = func(ctx context.Context, _ string) ([]*eastmoney.ValuationPoint, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getDividendPlans = func(ctx context.Context, _ string) ([]*eastmoney.DividendPlan, error) {
		return nil, slowCall(ctx, &canceled)
	}
	querySinaDividends = func(ctx context.Context, _ string) ([]sina.Dividend, error) { return nil, slowCall(ctx, &canceled) }
	getPerformanceReports = func(context.Context, string) ([]*eastmoney.PerformanceReport, error) {
		time.Sleep(10 * time.Millisecond)
		return nil, errors.New("reports boom")
	}

	start := time.Now()
	_, err := Analyze(context.Background(), "SZ000001", DefaultDCFParams())
	require.Less(t, time.Since(start), failFastBudget)
	require.EqualError(t, err, "获取业绩报表失败: reports boom", "估值历史被取消不应盖过真正的失败原因")
	require.EqualValues(t, 4, canceled.Load(), "国债、估值历史、分红方案和新浪分红都应被取消")
}

func TestAnalyzeUSRequiredFailureCancelsOthers(t *testing.T) {
	origProfile, origQuote, origBars, origTreasury := loadUSProfile, queryUSQuote, queryUSDailyBars, getTreasury10Y
	t.Cleanup(func() {
		loadUSProfile, queryUSQuote, queryUSDailyBars, getTreasury10Y = origProfile, origQuote, origBars, origTreasury
	})
	cacheDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "company_tickers.json"), []byte(`{"0":{"cik_str":1,"ticker":"TEST","title":"Test Corp"}}`), 0600))
	client := &edgar.Client{CacheDir: cacheDir}

	var canceled atomic.Int32
	getTreasury10Y = func(ctx context.Context, _ string, _ time.Time) (*TreasuryYield, error) {
		return nil, slowCall(ctx, &canceled)
	}
	loadUSProfile = func(ctx context.Context, _ *edgar.Client, _ int) (*edgar.Profile, error) {
		return nil, slowCall(ctx, &canceled)
	}
	queryUSQuote = func(ctx context.Context, _ string) (*sina.USQuote, error) { return nil, slowCall(ctx, &canceled) }
	queryUSDailyBars = func(context.Context, string) ([]*sina.Bar, error) {
		time.Sleep(10 * time.Millisecond)
		return nil, errors.New("bars boom")
	}

	// 日线失败时 XBRL 下载被取消，报告日线的错误。
	start := time.Now()
	_, err := AnalyzeUS(context.Background(), client, "$TEST", DefaultDCFParams(), func(ctx context.Context, _ int) (*edgar.Facts, error) {
		return nil, slowCall(ctx, &canceled)
	})
	require.Less(t, time.Since(start), failFastBudget)
	require.EqualError(t, err, "获取美股日线失败: bars boom")
	require.EqualValues(t, 4, canceled.Load(), "国债、XBRL、Profile 和新浪行情都应被取消")

	// XBRL 失败时日线和可选请求被取消，报告 XBRL 的错误。
	canceled.Store(0)
	queryUSDailyBars = func(ctx context.Context, _ string) ([]*sina.Bar, error) { return nil, slowCall(ctx, &canceled) }
	start = time.Now()
	_, err = AnalyzeUS(context.Background(), client, "$TEST", DefaultDCFParams(), func(context.Context, int) (*edgar.Facts, error) {
		time.Sleep(10 * time.Millisecond)
		return nil, errors.New("facts boom")
	})
	require.Less(t, time.Since(start), failFastBudget)
	require.EqualError(t, err, "获取 SEC 财务数据失败: facts boom")
	require.EqualValues(t, 4, canceled.Load(), "国债、日线、Profile 和新浪行情都应被取消")

	// 外国公司：XBRL 一返回就取消其余请求，返回 ErrForeign，不报日线被取消。
	canceled.Store(0)
	foreign := usFacts(t)
	foreign.Standard = edgar.IFRS
	start = time.Now()
	_, err = AnalyzeUS(context.Background(), client, "$TEST", DefaultDCFParams(), func(context.Context, int) (*edgar.Facts, error) {
		time.Sleep(10 * time.Millisecond)
		return foreign, nil
	})
	require.Less(t, time.Since(start), failFastBudget)
	require.ErrorIs(t, err, ErrForeign)
	require.NotErrorIs(t, err, errForeignStop)
	require.ErrorContains(t, err, "国际会计准则")
	require.EqualValues(t, 4, canceled.Load(), "国债、日线、Profile 和新浪行情都应被取消")
}
