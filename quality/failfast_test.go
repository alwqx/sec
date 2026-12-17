package quality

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
	"github.com/alwqx/sec/provider/sina"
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

func TestAnalyzeAStatementFailureCancelsOthers(t *testing.T) {
	fakeA{kind: eastmoney.CompanyGeneral}.install(t)
	var canceled atomic.Int32
	getStatements = func(ctx context.Context, _ string, _ eastmoney.CompanyType, statement eastmoney.Statement, _ bool, _ []string) (map[string]map[string]any, error) {
		if statement == eastmoney.StatementBalance {
			time.Sleep(10 * time.Millisecond)
			return nil, errors.New("balance boom")
		}
		return nil, slowCall(ctx, &canceled)
	}
	getPerformanceReports = func(ctx context.Context, _ string) ([]*eastmoney.PerformanceReport, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getDividendPlans = func(ctx context.Context, _ string) ([]*eastmoney.DividendPlan, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getValuationHistory = func(ctx context.Context, _ string) ([]*eastmoney.ValuationPoint, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getBuybacks = func(ctx context.Context, _ string) ([]*eastmoney.Buyback, error) {
		return nil, slowCall(ctx, &canceled)
	}
	getMonthlyCloses = func(ctx context.Context, _, _ string) ([]closePoint, error) { return nil, slowCall(ctx, &canceled) }
	querySinaDividends = func(ctx context.Context, _ string) ([]sina.Dividend, error) { return nil, slowCall(ctx, &canceled) }

	start := time.Now()
	_, err := AnalyzeA(context.Background(), "SH600519")
	require.Less(t, time.Since(start), failFastBudget)
	require.EqualError(t, err, "获取财务报表失败: balance boom", "被取消的报表不应混进错误")
	require.EqualValues(t, 8, canceled.Load(), "利润表、现金流量表和 6 个可选请求都应被取消")
}

func TestAnalyzeUSFactsFailureCancelsOthers(t *testing.T) {
	origProfile, origBars := loadUSProfile, queryUSDailyBars
	t.Cleanup(func() { loadUSProfile, queryUSDailyBars = origProfile, origBars })
	cacheDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "company_tickers.json"), []byte(`{"0":{"cik_str":1,"ticker":"TEST","title":"Test Corp"}}`), 0600))
	client := &edgar.Client{CacheDir: cacheDir}

	var canceled atomic.Int32
	loadUSProfile = func(ctx context.Context, _ *edgar.Client, _ int) (*edgar.Profile, error) {
		return nil, slowCall(ctx, &canceled)
	}
	queryUSDailyBars = func(ctx context.Context, _ string) ([]*sina.Bar, error) { return nil, slowCall(ctx, &canceled) }

	start := time.Now()
	_, err := AnalyzeUS(context.Background(), client, "$TEST", func(context.Context, int) (*edgar.Facts, error) {
		time.Sleep(10 * time.Millisecond)
		return nil, errors.New("facts boom")
	})
	require.Less(t, time.Since(start), failFastBudget)
	require.EqualError(t, err, "获取 SEC 财务数据失败: facts boom")
	require.EqualValues(t, 2, canceled.Load(), "Profile 和日线都应被取消")

	// 没有 XBRL 时仍返回 ErrNoData。
	_, err = AnalyzeUS(context.Background(), client, "$TEST", func(context.Context, int) (*edgar.Facts, error) {
		return nil, edgar.ErrNoXBRL
	})
	require.ErrorIs(t, err, ErrNoData)
}
