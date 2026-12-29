package commodityservice

import (
	"context"
	"errors"
	"testing"

	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

func stubQuotes(t *testing.T, fn func(context.Context, []sina.Commodity) ([]*sina.CommodityQuote, []string, error)) {
	t.Helper()
	orig := queryCommodities
	t.Cleanup(func() { queryCommodities = orig })
	queryCommodities = fn
}

// stubHistory 替换全部日行情查询并清空缓存，返回调用次数。
func stubHistory(t *testing.T, fn func(context.Context, sina.Commodity) ([]sina.CommodityBar, error)) *int {
	t.Helper()
	orig := queryHistoryAll
	calls := 0
	ResetCache()
	t.Cleanup(func() { queryHistoryAll = orig; ResetCache() })
	queryHistoryAll = func(ctx context.Context, item sina.Commodity) ([]sina.CommodityBar, error) {
		calls++
		return fn(ctx, item)
	}
	return &calls
}

func TestItems(t *testing.T) {
	all, err := Items("")
	require.NoError(t, err)
	require.Equal(t, sina.Commodities, all)
	all[0].ID = "changed"
	require.NotEqual(t, "changed", sina.Commodities[0].ID, "返回的品种列表是副本")

	one, err := Items("cu")
	require.NoError(t, err)
	require.Len(t, one, 1)
	require.Equal(t, "铜", one[0].Name)

	_, err = Items("nope")
	require.Error(t, err)
}

func TestQuotes(t *testing.T) {
	items, err := Items("")
	require.NoError(t, err)
	stubQuotes(t, func(context.Context, []sina.Commodity) ([]*sina.CommodityQuote, []string, error) {
		return []*sina.CommodityQuote{{}}, []string{"原油：新浪没有返回行情"}, nil
	})
	quotes, failed, err := Quotes(context.Background(), items)
	require.NoError(t, err, "个别品种失败时其余照常返回")
	require.Len(t, quotes, 1)
	require.Equal(t, []string{"原油：新浪没有返回行情"}, failed)

	stubQuotes(t, func(context.Context, []sina.Commodity) ([]*sina.CommodityQuote, []string, error) {
		return nil, []string{"A：x", "B：y"}, nil
	})
	_, failed, err = Quotes(context.Background(), items)
	require.EqualError(t, err, "查询失败：A：x；B：y")
	require.Len(t, failed, 2)

	stubQuotes(t, func(context.Context, []sina.Commodity) ([]*sina.CommodityQuote, []string, error) {
		return nil, nil, errors.New("boom")
	})
	_, _, err = Quotes(context.Background(), items)
	require.EqualError(t, err, "boom")
}

func TestHistoryFiltersAndCaches(t *testing.T) {
	items, err := Items("cu")
	require.NoError(t, err)
	bars := []sina.CommodityBar{{Date: "2026-11-02", Close: 1}, {Date: "2026-11-03", Close: 2}, {Date: "2026-11-04", Close: 3}}
	calls := stubHistory(t, func(context.Context, sina.Commodity) ([]sina.CommodityBar, error) { return bars, nil })

	got, err := History(context.Background(), items[0], "2026-11-03", "2026-11-03")
	require.NoError(t, err)
	require.Equal(t, []sina.CommodityBar{{Date: "2026-11-03", Close: 2}}, got)

	got, err = History(context.Background(), items[0], "2026-11-01", "2026-11-30")
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, 1, *calls, "同一品种 10 分钟内复用全部日行情")

	ResetCache()
	_, err = History(context.Background(), items[0], "2026-11-01", "2026-11-30")
	require.NoError(t, err)
	require.Equal(t, 2, *calls)
}

func TestHistoryErrorNotCached(t *testing.T) {
	items, err := Items("cl")
	require.NoError(t, err)
	fail := true
	calls := stubHistory(t, func(context.Context, sina.Commodity) ([]sina.CommodityBar, error) {
		if fail {
			return nil, errors.New("boom")
		}
		return []sina.CommodityBar{{Date: "2026-11-03"}}, nil
	})
	_, err = History(context.Background(), items[0], "2026-11-01", "2026-11-30")
	require.EqualError(t, err, "boom")
	fail = false
	got, err := History(context.Background(), items[0], "2026-11-01", "2026-11-30")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, 2, *calls, "失败不写缓存，下次重新请求")
}
