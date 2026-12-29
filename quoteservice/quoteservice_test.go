package quoteservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

// stubQuotes 替换 queryQuoteList，返回 respond 的结果，并记录每次请求的代码。
func stubQuotes(t *testing.T, respond func(codes []string) ([]*sina.SecurityQuote, error)) *[][]string {
	t.Helper()
	orig := queryQuoteList
	t.Cleanup(func() { queryQuoteList = orig })
	var (
		mu    sync.Mutex
		calls [][]string
	)
	queryQuoteList = func(_ context.Context, codes []string) ([]*sina.SecurityQuote, error) {
		mu.Lock()
		calls = append(calls, append([]string(nil), codes...))
		mu.Unlock()
		return respond(codes)
	}
	return &calls
}

func TestFetchFillsCodes(t *testing.T) {
	calls := stubQuotes(t, func([]string) ([]*sina.SecurityQuote, error) {
		// 新浪返回小写代码，且多出一只不在请求里的证券。
		return []*sina.SecurityQuote{{ExCode: "sh600036", Name: "招商银行"}, {ExCode: "hk00700"}}, nil
	})
	secs := []*sina.BasicSecurity{{ExCode: "SH600036", Code: "600036"}, {ExCode: "SH600519", Code: "600519"}}
	quotes, err := Fetch(context.Background(), secs)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"SH600036", "SH600519"}}, *calls)
	require.Len(t, quotes, 2)
	require.Equal(t, "SH600036", quotes[0].ExCode)
	require.Equal(t, "600036", quotes[0].Code)
	require.Equal(t, "hk00700", quotes[1].ExCode, "不在请求里的行情保持原样")
	require.Empty(t, quotes[1].Code)
}

func TestFetchEmpty(t *testing.T) {
	calls := stubQuotes(t, func([]string) ([]*sina.SecurityQuote, error) { return nil, errors.New("不应请求") })
	quotes, err := Fetch(context.Background(), nil)
	require.NoError(t, err)
	require.NotNil(t, quotes)
	require.Empty(t, quotes)
	require.Empty(t, *calls, "没有证券时不发请求")
}

func TestFetchError(t *testing.T) {
	stubQuotes(t, func([]string) ([]*sina.SecurityQuote, error) { return nil, errors.New("boom") })
	_, err := Fetch(context.Background(), []*sina.BasicSecurity{{ExCode: "SH600036"}})
	require.EqualError(t, err, "boom")
}

func TestMatch(t *testing.T) {
	secs := []*sina.BasicSecurity{{ExCode: "SH600519"}, {ExCode: "SH600036"}, {ExCode: "$AAPL"}}
	quotes := []*sina.SecurityQuote{{ExCode: "sh600036"}, {ExCode: "SH600519"}}
	matched, missing := Match(secs, quotes)
	require.Len(t, matched, 3)
	require.Equal(t, "SH600519", matched[0].ExCode)
	require.Equal(t, "sh600036", matched[1].ExCode, "代码不区分大小写")
	require.Nil(t, matched[2])
	require.Equal(t, []*sina.BasicSecurity{{ExCode: "$AAPL"}}, missing)

	_, missing = Match(nil, nil)
	require.NotNil(t, missing)
	require.Empty(t, missing)
}

func TestNewSnapshot(t *testing.T) {
	traded := NewSnapshot(&sina.SecurityQuote{ExCode: "SH600036", Code: "600036", Name: "招商银行", Current: 41, YClose: 40, Open: 40.5, TurnOver: 100, Volume: 4100})
	require.Equal(t, 41.0, *traded.Price)
	require.False(t, traded.PriceIsYClose)
	require.Equal(t, 1.0, *traded.Change)
	require.Equal(t, 2.5, *traded.ChangePct)
	require.Equal(t, int64(100), *traded.Volume)
	require.Equal(t, 4100.0, *traded.Amount)
	require.Nil(t, traded.High, "没有的价格是 null，不是 0")

	beforeOpen := NewSnapshot(&sina.SecurityQuote{ExCode: "SH600036", YClose: 40})
	require.Equal(t, 40.0, *beforeOpen.Price)
	require.True(t, beforeOpen.PriceIsYClose)
	require.Nil(t, beforeOpen.Change)
	require.Nil(t, beforeOpen.ChangePct)

	nav := NewSnapshot(&sina.SecurityQuote{ExCode: "OF005827", Current: 1.4, YClose: 1.39, NAV: true})
	require.True(t, nav.NAV)
	require.Nil(t, nav.Volume)
	require.Nil(t, nav.Amount)
}

// sec quote --json 的字段名和顺序不能变。
func TestSnapshotJSONFields(t *testing.T) {
	raw, err := json.Marshal(NewSnapshot(&sina.SecurityQuote{ExCode: "SH600036"}))
	require.NoError(t, err)
	keys := []string{}
	for _, part := range strings.Split(strings.Trim(string(raw), "{}"), ",") {
		keys = append(keys, strings.Trim(strings.SplitN(part, ":", 2)[0], `"`))
	}
	require.Equal(t, []string{"ex_code", "code", "name", "trade_date", "time", "timezone", "price", "price_is_yclose", "yclose",
		"open", "high", "low", "change", "change_pct", "volume", "amount", "nav"}, keys)
}

// 可能上市的基金占两个 key，每批 key 数不超过 BatchKeys。
func TestBatches(t *testing.T) {
	codes := []string{}
	for i := 0; i < 60; i++ {
		codes = append(codes, fmt.Sprintf("OF51%04d", i))
	}
	codes = append(codes, "SH600519", "OF005827")
	batches := Batches(codes)
	require.Len(t, batches, 2)
	require.Len(t, batches[0], 50, "50 只场内基金正好 100 个 key")
	require.Equal(t, []string{"OF510050", "OF510051", "OF510052", "OF510053", "OF510054", "OF510055", "OF510056", "OF510057", "OF510058", "OF510059", "SH600519", "OF005827"}, batches[1])
	require.Len(t, Batches([]string{"SH600519"}), 1)
	require.Empty(t, Batches(nil))
}

func TestBatchPartialFailure(t *testing.T) {
	codes := []string{}
	for i := 0; i < 150; i++ {
		codes = append(codes, fmt.Sprintf("SH6%05d", i))
	}
	calls := stubQuotes(t, func(batch []string) ([]*sina.SecurityQuote, error) {
		if batch[0] == "SH600100" {
			return nil, errors.New("boom")
		}
		quotes := make([]*sina.SecurityQuote, 0, len(batch))
		for _, code := range batch {
			quotes = append(quotes, &sina.SecurityQuote{ExCode: strings.ToLower(code)})
		}
		return quotes, nil
	})
	found, failed := Batch(context.Background(), codes)
	require.True(t, failed)
	require.Len(t, *calls, 2)
	require.Len(t, found, 100, "失败批次之外的行情照常返回")
	require.NotNil(t, found["SH600000"], "结果以大写代码为键")
	require.Nil(t, found["SH600100"])

	found, failed = Batch(context.Background(), codes[:3])
	require.False(t, failed)
	require.Len(t, found, 3)
}

func TestBatchCanceledSkipsRequests(t *testing.T) {
	codes := []string{}
	for i := 0; i < 1000; i++ {
		codes = append(codes, fmt.Sprintf("SH6%05d", i))
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls := stubQuotes(t, func(batch []string) ([]*sina.SecurityQuote, error) {
		// 第一个批次请求时取消，其余排队的批次不应再请求。
		cancel()
		return nil, context.Canceled
	})
	found, failed := Batch(ctx, codes)
	require.True(t, failed)
	require.Empty(t, found)
	// 已经拿到并发名额的批次（最多 batchConcurrency 个）可能在取消前发出请求，其余不再请求。
	require.LessOrEqual(t, len(*calls), batchConcurrency)

	*calls = nil
	found, failed = Batch(ctx, codes[:3])
	require.True(t, failed, "已取消的 ctx 不发请求，记为失败")
	require.Empty(t, found)
	require.Empty(t, *calls)
}
