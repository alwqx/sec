package hkma

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/types"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/er-eeri-daily.json")
	require.NoError(t, err)
	return raw
}

func TestParsePageOfficialFields(t *testing.T) {
	items, err := parsePage(fixture(t), "2024-01-01", "2024-01-31", "")
	require.NoError(t, err)
	require.Len(t, items, 6)
	first := items[0]
	require.Equal(t, "2024-01-02", first.Date)
	require.Equal(t, "USD/HKD", first.Pair)
	require.Equal(t, "USD", first.BaseCurrency)
	require.Equal(t, "HKD", first.QuoteCurrency)
	require.Equal(t, "foreign-exchange", first.Market)
	require.Equal(t, 7.814, *first.Value)
	require.Equal(t, "7.814", first.RawValues["usd"])
	require.NotContains(t, first.RawValues, "cny", "人民币字段口径未核实，不输出")
	// 来源公布的周六记录原样保留。
	require.Equal(t, "2024-01-06", items[4].Date)

	empty, err := parsePage([]byte(`{"header":{"success":true,"err_code":"1001","err_msg":"No result found"},"result":{"datasize":0,"records":[]}}`), "2024-01-01", "2024-01-31", "")
	require.NoError(t, err)
	require.Empty(t, empty)

	nullValue, err := parsePage([]byte(`{"header":{"success":true,"err_code":"0000"},"result":{"datasize":1,"records":[{"end_of_day":"2024-01-02","usd":null}]}}`), "2024-01-01", "2024-01-31", "")
	require.NoError(t, err)
	require.Nil(t, nullValue[0].Value)
	require.Equal(t, "来源当日无观测值", nullValue[0].Note)
}

func TestParsePageRejectsInvalidResponses(t *testing.T) {
	page := func(code string, size int, records string) []byte {
		return []byte(fmt.Sprintf(`{"header":{"success":true,"err_code":%q},"result":{"datasize":%d,"records":[%s]}}`, code, size, records))
	}
	row := func(date, usd string) string { return fmt.Sprintf(`{"end_of_day":%q,"usd":%s}`, date, usd) }
	for name, raw := range map[string][]byte{
		"not json":          []byte("<html>405</html>"),
		"failure":           []byte(`{"header":{"success":false,"err_code":"0002","err_msg":"bad"},"result":{"datasize":0,"records":[]}}`),
		"unknown code":      page("0003", 1, row("2024-01-02", "7.8")),
		"size mismatch":     page("0000", 2, row("2024-01-02", "7.8")),
		"empty with 0000":   page("0000", 0, ""),
		"before range":      page("0000", 1, row("2023-12-29", "7.8")),
		"after range":       page("0000", 1, row("2024-02-01", "7.8")),
		"bad date":          page("0000", 1, row("2024-02-30", "7.8")),
		"unsorted":          page("0000", 2, row("2024-01-03", "7.8")+","+row("2024-01-02", "7.8")),
		"duplicate":         page("0000", 2, row("2024-01-02", "7.8")+","+row("2024-01-02", "7.8")),
		"overlaps previous": page("0000", 1, row("2024-01-05", "7.8")),
		"missing usd":       page("0000", 1, `{"end_of_day":"2024-01-02"}`),
		"string usd":        page("0000", 1, row("2024-01-02", `"7.8"`)),
		"zero usd":          page("0000", 1, row("2024-01-02", "0")),
		"negative usd":      page("0000", 1, row("2024-01-02", "-7.8")),
		"trailing data":     append(page("0000", 1, row("2024-01-02", "7.8")), []byte(`{}`)...),
	} {
		after := ""
		if name == "overlaps previous" {
			after = "2024-01-05"
		}
		_, err := parsePage(raw, "2024-01-01", "2024-01-31", after)
		require.Error(t, err, name)
	}
}

func TestForexHistoryPagination(t *testing.T) {
	defer gock.Off()
	rows := make([]string, 0, pageSize)
	day := 0
	for len(rows) < pageSize {
		rows = append(rows, fmt.Sprintf(`{"end_of_day":"%s","usd":7.8}`, dateAfter("2020-01-01", day)))
		day++
	}
	first := fmt.Sprintf(`{"header":{"success":true,"err_code":"0000"},"result":{"datasize":%d,"records":[%s]}}`, pageSize, strings.Join(rows, ","))
	last := fmt.Sprintf(`{"header":{"success":true,"err_code":"0000"},"result":{"datasize":1,"records":[{"end_of_day":"%s","usd":7.81}]}}`, dateAfter("2020-01-01", day))
	path := "/public/market-data-and-statistics/monthly-statistical-bulletin/er-ir/er-eeri-daily"
	gock.New("https://api.hkma.gov.hk").Get(path).MatchParam("offset", "^0$").MatchParam("choose", "end_of_day").MatchParam("from", "2020-01-01").MatchParam("to", "2024-12-31").MatchParam("sortorder", "asc").Reply(200).BodyString(first)
	gock.New("https://api.hkma.gov.hk").Get(path).MatchParam("offset", "^1000$").Reply(200).BodyString(last)
	result, err := NewClient("").ForexHistory(context.Background(), &forex.Request{Pairs: Pairs, Begin: "20200101", End: "20241231"})
	require.NoError(t, err)
	require.True(t, gock.IsDone())
	require.Len(t, result.Observations, pageSize+1)
	require.Equal(t, "HKMA", result.Provider)
	require.Equal(t, "closing-middle-rate", result.PriceType)
	require.Equal(t, types.TimezoneHongKong, result.Timezone)
	require.Empty(t, result.ObservationTime, "来源未公布具体收市时刻")
	require.Equal(t, [2]string{"2020-01-01", dateAfter("2020-01-01", day)}, result.SnapshotCoverage["USD/HKD"])
	require.Contains(t, result.Observations[pageSize].Source, "offset=1000")
	require.False(t, result.Observations[0].FetchedAt.IsZero())
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"price_type":"closing-middle-rate"`)
}

func TestForexHistoryRejectsInvalidRequestsAndPageOverlap(t *testing.T) {
	client := NewClient("")
	for _, req := range []*forex.Request{
		{Pairs: []string{"HKD/CNY"}, Begin: "20240101", End: "20240102"},
		{Pairs: []string{"USD/CNH"}, Begin: "20240101", End: "20240102"},
		{Pairs: Pairs, Begin: "19801231", End: "20240102"},
	} {
		_, err := client.ForexHistory(context.Background(), req)
		require.Error(t, err)
	}

	defer gock.Off()
	rows := make([]string, 0, pageSize)
	for i := 0; i < pageSize; i++ {
		rows = append(rows, fmt.Sprintf(`{"end_of_day":"%s","usd":7.8}`, dateAfter("2020-01-01", i)))
	}
	full := fmt.Sprintf(`{"header":{"success":true,"err_code":"0000"},"result":{"datasize":%d,"records":[%s]}}`, pageSize, strings.Join(rows, ","))
	gock.New("https://api.hkma.gov.hk").Get("/").MatchParam("offset", "^0$").Reply(200).BodyString(full)
	// 第二页重复第一页最后一天，说明上游分页在两次请求之间发生变化。
	gock.New("https://api.hkma.gov.hk").Get("/").MatchParam("offset", "^1000$").Reply(200).BodyString(fmt.Sprintf(`{"header":{"success":true,"err_code":"0000"},"result":{"datasize":1,"records":[{"end_of_day":"%s","usd":7.8}]}}`, dateAfter("2020-01-01", pageSize-1)))
	_, err := client.ForexHistory(context.Background(), &forex.Request{Pairs: Pairs, Begin: "20200101", End: "20241231"})
	require.Error(t, err)
}

func dateAfter(start string, days int) string {
	d, _ := time.Parse("2006-01-02", start)
	return d.AddDate(0, 0, days).Format("2006-01-02")
}

// 第0页命中旧缓存、第1页为新抓取时，上游若删除了记录会导致漏掉一条且无法从日期发现；
// 此时应全部重新抓取，结果只来自新数据。
func TestForexHistoryRefetchesMixedCachePages(t *testing.T) {
	defer gock.Off()
	body := func(start, count int, usd string) string {
		rows := make([]string, 0, count)
		for i := 0; i < count; i++ {
			rows = append(rows, fmt.Sprintf(`{"end_of_day":"%s","usd":%s}`, dateAfter("2020-01-01", start+i), usd))
		}
		return fmt.Sprintf(`{"header":{"success":true,"err_code":"0000"},"result":{"datasize":%d,"records":[%s]}}`, count, strings.Join(rows, ","))
	}
	client := NewClient(t.TempDir())
	req := &forex.Request{Pairs: Pairs, Begin: "20200101", End: "20241231"}
	// 首次只成功缓存第0页。
	gock.New("https://api.hkma.gov.hk").Get("/").MatchParam("offset", "^0$").Reply(200).BodyString(body(0, pageSize, "7.8"))
	gock.New("https://api.hkma.gov.hk").Get("/").MatchParam("offset", "^1000$").Reply(500)
	_, err := client.ForexHistory(context.Background(), req)
	require.Error(t, err)
	require.True(t, gock.IsDone())

	// 第二次：第0页读缓存，第1页新抓取，触发整体重新抓取；新数据中上游已删除一条记录。
	gock.New("https://api.hkma.gov.hk").Get("/").MatchParam("offset", "^1000$").Reply(200).BodyString(body(pageSize+1, 1, "7.8"))
	gock.New("https://api.hkma.gov.hk").Get("/").MatchParam("offset", "^0$").Reply(200).BodyString(body(1, pageSize, "7.9"))
	gock.New("https://api.hkma.gov.hk").Get("/").MatchParam("offset", "^1000$").Reply(200).BodyString(body(pageSize+1, 1, "7.9"))
	result, err := client.ForexHistory(context.Background(), req)
	require.NoError(t, err)
	require.True(t, gock.IsDone())
	require.Len(t, result.Observations, pageSize+1)
	require.Equal(t, dateAfter("2020-01-01", 1), result.Observations[0].Date)
	for _, item := range result.Observations {
		require.Equal(t, 7.9, *item.Value)
	}

	// 第三次：全部命中缓存，不再请求上游。
	again, err := client.ForexHistory(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, result.Observations[0].FetchedAt, again.Observations[0].FetchedAt)
}
