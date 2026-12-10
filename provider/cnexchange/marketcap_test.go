package cnexchange

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 样本按官网接口格式手写，数值取自 2026-12 实测（上交所 2026-11、2021-10，深交所 2026-11-30、2021-10-29）。
const (
	sseNew202611 = `jsonpCallback({"result":[{"PRODUCT_CODE":"01","PRODUCT_CODE_B":"01","TOTAL_VALUE":"560000.00","TRADE_DATE":"20261130"},{"PRODUCT_CODE":"17","PRODUCT_CODE_B":"17","TOTAL_VALUE":"644901.06","TRADE_DATE":"20261130","DATA_DATE":"20261130"},{"PRODUCT_CODE":"11","TOTAL_VALUE":"0.0","TRADE_DATE":"20261130"}],"success":"true"})`
	sseOld202110 = `jsonpCallback({"result":[{"PRODUCT_TYPE":"40","MKT_VALUE":"498060.6"},{"PRODUCT_TYPE":"1","MKT_VALUE":"447744.14"},{"PRODUCT_TYPE":"12","MKT_VALUE":"498060.6"},{"PRODUCT_TYPE":"12","MKT_VALUE":"498060.6"}]})`
	sseEmpty     = `jsonpCallback({"result":[]})`
	sseError     = `jsonpCallback({"success":"false","error":"System Error, Please try again later...","errorType":"ExceptionInterceptor"})`
)

func szseBody(date, value string) string {
	data := "[]"
	if value != "" {
		data = fmt.Sprintf(`[{"lbmc":"股票","zqsl":"2941","sjzz":%q},{"lbmc":"&nbsp;&nbsp;主板A股","sjzz":"1.00"}]`, value)
	}
	return fmt.Sprintf(`[{"metadata":{"catalogid":"1803_sczm","subname":%q},"data":%s}]`, date, data)
}

type fakeExchanges struct {
	mu       sync.Mutex
	sse      map[string][]string // 月份 → 依次返回的响应（最后一个重复）
	szse     map[string]string   // 日期 → sjzz，缺失为非交易日
	sseCalls map[string]int
	sseTotal int
	szseHits []string
}

func (f *fakeExchanges) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query()
		switch r.URL.Path {
		case "/sse":
			require.Equal(t, "https://www.sse.com.cn/", r.Header.Get("Referer"))
			month := q.Get("SEARCH_DATE") + q.Get("inYear")
			key := q.Get("sqlId") + " " + month
			f.sseTotal++
			responses := f.sse[key]
			if len(responses) == 0 {
				w.Write([]byte(sseEmpty))
				return
			}
			i := f.sseCalls[key]
			f.sseCalls[key]++
			if i >= len(responses) {
				i = len(responses) - 1
			}
			w.Write([]byte(responses[i]))
		case "/szse":
			require.Equal(t, "1803_sczm", q.Get("CATALOGID"))
			date := q.Get("txtQueryDate")
			f.szseHits = append(f.szseHits, date)
			w.Write([]byte(szseBody(date, f.szse[date])))
		default:
			http.NotFound(w, r)
		}
	})
}

func newTestClient(t *testing.T, f *fakeExchanges, cacheDir string) *Client {
	t.Helper()
	server := httptest.NewServer(f.handler(t))
	t.Cleanup(server.Close)
	client := NewClient(cacheDir)
	client.sseURL, client.szseURL = server.URL+"/sse", server.URL+"/szse"
	client.now = func() time.Time { return time.Date(2026, 12, 10, 9, 0, 0, 0, cst) }
	client.sleep = func(context.Context, time.Duration) error { return nil }
	return client
}

func TestMarketCapNewAndOldEndpoints(t *testing.T) {
	f := &fakeExchanges{
		sse: map[string][]string{
			sseNewSQL + " 2026-11": {"", sseError, sseNew202611}, // 空响应和 System Error 重试后成功
			sseOldSQL + " 2021-10": {sseOld202110},
		},
		szse:     map[string]string{"2026-11-30": "371,225.17", "2021-10-29": "369,195.89"},
		sseCalls: map[string]int{},
	}
	cacheDir := t.TempDir()
	client := newTestClient(t, f, cacheDir)
	result, err := client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202611", End: "202611"})
	require.NoError(t, err)
	item := result.Observations[0]
	require.Equal(t, "2026-11-30", item.TradeDate)
	require.Equal(t, 644901.06, *item.SSE.Value)
	require.Equal(t, "2026-11-30", item.SSE.TradeDate)
	require.Equal(t, 371225.17, *item.SZSE.Value)
	require.Equal(t, 1016126.23, *item.Total)
	require.Equal(t, "complete", item.Status)
	require.Equal(t, []string{"2026-11-30"}, f.szseHits, "已知上交所统计日时直接查询该日")
	require.Equal(t, 3, f.sseCalls[sseNewSQL+" 2026-11"])

	// 历史接口：从月末向前逐日查找深交所交易日；重复的同值行不报错。
	result, err = client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202110", End: "202110"})
	require.NoError(t, err)
	item = result.Observations[0]
	require.Equal(t, 498060.6, *item.SSE.Value)
	require.Empty(t, item.SSE.TradeDate)
	require.Equal(t, "2021-10-29", item.TradeDate)
	require.Equal(t, []string{"2026-11-30", "2021-10-31", "2021-10-30", "2021-10-29"}, f.szseHits)
	require.Equal(t, 867256.49, *item.Total)

	// 已结束月份命中缓存，不再请求。
	_, err = client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202110", End: "202110"})
	require.NoError(t, err)
	require.Len(t, f.szseHits, 4)
	client.Refresh = true
	_, err = client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202110", End: "202110"})
	require.NoError(t, err)
	require.Len(t, f.szseHits, 7)
}

func TestMarketCapMissingSide(t *testing.T) {
	f := &fakeExchanges{sse: map[string][]string{}, szse: map[string]string{"2021-12-31": "396,389.84"}, sseCalls: map[string]int{}}
	client := newTestClient(t, f, "")
	result, err := client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202112", End: "202112"})
	require.NoError(t, err)
	item := result.Observations[0]
	require.Nil(t, item.SSE.Value)
	require.Nil(t, item.Total, "不用单边值代替合计")
	require.Equal(t, "missing-values", item.Status)
	require.Contains(t, item.Note, "上交所该月没有股票合计统计")
}

func TestMarketCapMissingCachedBriefly(t *testing.T) {
	f := &fakeExchanges{sse: map[string][]string{}, szse: map[string]string{"2021-12-31": "396,389.84"}, sseCalls: map[string]int{}}
	client := newTestClient(t, f, t.TempDir())
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, cst)
	client.now = func() time.Time { return now }
	req := &MarketCapRequest{Begin: "202112", End: "202112"}
	_, err := client.MarketCap(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, 2, f.sseTotal, "新接口为空后再查历史接口")

	// 确认缺失的月份 24 小时内读缓存，不再请求上交所。
	now = now.Add(23 * time.Hour)
	result, err := client.MarketCap(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, 2, f.sseTotal)
	require.Nil(t, result.Observations[0].Total)
	require.Contains(t, result.Observations[0].Note, "上交所该月没有股票合计统计")

	// 过期后重新确认，交易所补发的数据可以取到。
	now = now.Add(2 * time.Hour)
	f.sse[sseNewSQL+" 2021-12"] = []string{`jsonpCallback({"result":[{"PRODUCT_CODE":"17","TOTAL_VALUE":"500000.00","TRADE_DATE":"20211231"}]})`}
	result, err = client.MarketCap(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, 3, f.sseTotal)
	require.Equal(t, 896389.84, *result.Observations[0].Total)
}

func TestMarketCapConcurrentMonthsKeepOrder(t *testing.T) {
	f := &fakeExchanges{sse: map[string][]string{}, szse: map[string]string{}, sseCalls: map[string]int{}}
	for i, period := range []string{"2021-01", "2021-02", "2021-03", "2021-04", "2021-05", "2021-06"} {
		f.sse[sseOldSQL+" "+period] = []string{fmt.Sprintf(`jsonpCallback({"result":[{"PRODUCT_TYPE":"12","MKT_VALUE":"%d"}]})`, 100+i)}
		month, _ := time.Parse("2006-01", period)
		f.szse[month.AddDate(0, 1, -1).Format("2006-01-02")] = fmt.Sprintf("%d", 200+i)
	}
	client := newTestClient(t, f, "")
	result, err := client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202101", End: "202106"})
	require.NoError(t, err)
	require.Len(t, result.Observations, 6)
	for i, item := range result.Observations {
		require.Equal(t, fmt.Sprintf("2021%02d", i+1), item.Period)
		require.Equal(t, float64(300+2*i), *item.Total)
	}

	// 任一月份失败时整次查询失败，报告真实错误而不是其他月份的取消。
	f.sse[sseOldSQL+" 2021-04"] = []string{`jsonpCallback({"result":[{"PRODUCT_TYPE":"12","MKT_VALUE":"abc"}]})`}
	_, err = client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202101", End: "202106"})
	require.ErrorContains(t, err, "上交所 202104")
	require.NotErrorIs(t, err, context.Canceled)
}

func TestMarketCapErrors(t *testing.T) {
	f := &fakeExchanges{sse: map[string][]string{
		sseOldSQL + " 2021-10": {`jsonpCallback({"result":[{"PRODUCT_TYPE":"12","MKT_VALUE":"1"},{"PRODUCT_TYPE":"12","MKT_VALUE":"2"}]})`},
		sseOldSQL + " 2021-09": {sseError},
		sseOldSQL + " 2021-08": {`jsonpCallback({"result":[{"PRODUCT_TYPE":"12","MKT_VALUE":"abc"}]})`},
	}, szse: map[string]string{}, sseCalls: map[string]int{}}
	client := newTestClient(t, f, "")
	_, err := client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202110", End: "202110"})
	require.ErrorContains(t, err, "重复")
	_, err = client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202109", End: "202109"})
	require.ErrorContains(t, err, "System Error")
	require.Equal(t, maxAttempts, f.sseCalls[sseOldSQL+" 2021-09"])
	_, err = client.MarketCap(context.Background(), &MarketCapRequest{Begin: "202108", End: "202108"})
	require.ErrorContains(t, err, "无效金额")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.MarketCap(ctx, &MarketCapRequest{Begin: "202107", End: "202107"})
	require.ErrorIs(t, err, context.Canceled)
}

func TestMarketCapRequestValidate(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 30, 0, 0, cst)
	require.Equal(t, "202611", LastCompletedMonth(now))
	require.Equal(t, "202610", LastCompletedMonth(time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)), "按北京时间判断月份")
	for _, req := range []MarketCapRequest{{"200712", "200801"}, {"202612", "202612"}, {"202611", "202610"}, {"2026-1", "202611"}} {
		require.Error(t, req.Validate(now), "%+v", req)
	}
	require.NoError(t, (&MarketCapRequest{"200801", "202611"}).Validate(now))
}

func TestParseAmount(t *testing.T) {
	for raw, want := range map[string]any{"1,016,126.23": 1016126.23, "0": nil, "0.0": nil, "-": nil, "": nil} {
		got, err := parseAmount(raw)
		require.NoError(t, err)
		if want == nil {
			require.Nil(t, got, raw)
		} else {
			require.Equal(t, want, *got)
		}
	}
	for _, raw := range []string{"-1", "NaN", "x"} {
		_, err := parseAmount(raw)
		require.Error(t, err, raw)
	}
	payload, err := unwrapJSONP([]byte(`cb({"a":1})`))
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(payload), "{"))
	_, err = unwrapJSONP([]byte("<html>"))
	require.Error(t, err)
}
