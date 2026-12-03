package chinabond

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestGetChinaBondOfficialSamples(t *testing.T) {
	defer gock.Off()
	for _, tc := range []struct {
		name, start, end string
		count            int
	}{
		{"treasury-20060301-20060307", "2006-03-01", "2006-03-07", 5},
		{"treasury-20261019-20261026", "2026-10-19", "2026-10-26", 6},
	} {
		raw, err := os.ReadFile("testdata/" + tc.name + ".json")
		require.NoError(t, err)
		gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", tc.start).MatchParam("endDate", tc.end).Reply(200).BodyString(string(raw))
		result, err := GetChinaBond(context.Background(), &GetChinaBondReq{tc.start, tc.end})
		require.NoError(t, err)
		require.Len(t, result.HeList, tc.count)
		require.Equal(t, tc.end, result.HeList[0].Date)
		require.Equal(t, tc.start, result.HeList[tc.count-1].Date)
	}
	require.True(t, gock.IsDone())
}

func TestGetChinaBondInvalidResponses(t *testing.T) {
	defer gock.Off()
	valid := `{"flag":"0","heList":[{"workTime":"2023-06-01","oneYear":"0","twoYear":null,"fiveYear":"","tenYear":"2.70"}]}`
	for _, body := range []string{"<html>busy</html>", "null", "{}", `{"flag":"1","heList":[]}`, `{"flag":"0","heList":[null]}`,
		strings.Replace(valid, "2023-06-01", "2023-02-30", 1), strings.Replace(valid, "2023-06-01", "2023-06-03", 1),
		`{"flag":"0","heList":[{"workTime":"2023-06-01"},{"workTime":"2023-06-01"}]}`,
	} {
		gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").Reply(200).BodyString(body)
		result, err := GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
		require.Error(t, err)
		require.Nil(t, result)
	}
	for _, body := range []string{valid, `{"flag":"0","heList":[]}`} {
		gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").Reply(200).BodyString(body)
		_, err := GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
		require.NoError(t, err)
	}
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").Reply(503)
	_, err := GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
	require.ErrorContains(t, err, "503")
	require.True(t, gock.IsDone())
}

func TestGetChinaBond(t *testing.T) {
	defer gock.Off()
	response, err := GetChinaBond(context.Background(), nil)
	require.Error(t, err)
	require.Nil(t, response)
	for _, req := range []*GetChinaBondReq{{"invalid", "2023-06-02"}, {"2023-06-01", "invalid"}, {"2023-06-02", "2023-06-01"}, {"2023-01-01", "2024-01-01"}} {
		_, err := GetChinaBond(context.Background(), req)
		require.Error(t, err)
	}
	// 恢复PR #66原测试的请求日期、参数和字符串收益率。
	body := `{"heList":[{"workTime":"2023-06-02","oneYear":"1.97","twoYear":"2.19","fiveYear":"2.45","tenYear":"2.70","fifteenYear":"","twentyYear":null,"qxmc":"中债国债收益率曲线"}],"flag":"0"}`
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParams(map[string]string{"startDate": "2023-06-01", "endDate": "2023-06-02", "gjqx": "0", "locale": "cn_ZH", "qxmc": "1"}).MatchHeader("Accept", `application/json, text/javascript, \*/\*; q=0.01`).Reply(200).BodyString(body)
	response, err = GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
	require.NoError(t, err)
	require.Equal(t, "0", response.Flag)
	require.Len(t, response.HeList, 1)
	require.Equal(t, "1.97", response.HeList[0].OneYear)
	require.Empty(t, response.HeList[0].FifteenYear)
	require.Empty(t, response.HeList[0].TwentyYear)
	require.True(t, gock.IsDone())
}

func TestGetChinaBondKeepsNonNumericMarkers(t *testing.T) {
	defer gock.Off()
	body := `{"flag":"0","heList":[{"workTime":"2023-06-01","oneYear":"1.97","tenYear":"--","twentyYear":"--"}]}`
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").Reply(200).BodyString(body)
	result, err := GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
	require.NoError(t, err, "provider不校验收益率数值，原文交给调用方处理")
	require.Equal(t, "--", result.HeList[0].TenYear)
	require.ErrorContains(t, ValidateTableYields(result), "--")
	require.True(t, gock.IsDone())
}

func TestValidateTableYields(t *testing.T) {
	require.Error(t, ValidateTableYields(nil))
	require.Error(t, ValidateTableYields(&GetChinaBondResp{HeList: []*ChinaBondItem{nil}}))
	require.NoError(t, ValidateTableYields(&GetChinaBondResp{}))
	require.NoError(t, ValidateTableYields(&GetChinaBondResp{HeList: []*ChinaBondItem{
		{Date: "2023-06-01", OneYear: "0", TwoYear: "", FiveYear: " ", TenYear: " 2.70 ", TwentyYear: "--", ThirtyYear: "invalid"},
	}}), "只校验表格显示的六个期限")
	for _, set := range []func(*ChinaBondItem){
		func(i *ChinaBondItem) { i.ThreeMonth = "--" },
		func(i *ChinaBondItem) { i.SixMonth = "NaN" },
		func(i *ChinaBondItem) { i.OneYear = "Inf" },
		func(i *ChinaBondItem) { i.TwoYear = "invalid" },
		func(i *ChinaBondItem) { i.FiveYear = "--" },
		func(i *ChinaBondItem) { i.TenYear = "--" },
	} {
		item := &ChinaBondItem{Date: "2023-06-01", OneYear: "1.97"}
		set(item)
		require.Error(t, ValidateTableYields(&GetChinaBondResp{HeList: []*ChinaBondItem{item}}))
	}
}

func TestClientCacheTTLRefreshAndProvenance(t *testing.T) {
	defer gock.Off()
	cacheDir := t.TempDir()
	now := time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)
	client := NewClient(cacheDir)
	client.Now = func() time.Time { return now }

	// 1. 当年查询：首次写入缓存并记录真实抓取时间与原始响应；6小时内命中缓存并保留原抓取时间。
	currentBody := `{"flag":"0","heList":[{"workTime":"2026-10-20","oneYear":" 1.40 ","tenYear":"2.12"}]}`
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", "2026-10-20").MatchParam("endDate", "2026-10-20").Reply(200).BodyString(currentBody)
	first, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2026-10-20", "2026-10-20"})
	require.NoError(t, err)
	require.Equal(t, now, first.FetchedAt)
	require.Equal(t, currentBody, first.RawBody)
	require.Contains(t, first.SourceURL, "startDate=2026-10-20")

	now = now.Add(3 * time.Hour)
	cached, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2026-10-20", "2026-10-20"})
	require.NoError(t, err)
	require.Equal(t, first.FetchedAt, cached.FetchedAt, "命中缓存应保留首次抓取时间")
	require.Equal(t, currentBody, cached.RawBody)

	// 超过6小时常规TTL后重新请求；上游失败不覆盖原缓存。
	now = first.FetchedAt.Add(7 * time.Hour)
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", "2026-10-20").MatchParam("endDate", "2026-10-20").Reply(503)
	_, err = client.GetChinaBond(context.Background(), &GetChinaBondReq{"2026-10-20", "2026-10-20"})
	require.ErrorContains(t, err, "503")

	// 2. 已封账历史年份（如2023年，且在2024-01-08后抓取）：超过6小时、30天内仍命中长TTL缓存。
	histBody := `{"flag":"0","heList":[{"workTime":"2023-06-01","oneYear":"1.97","tenYear":"2.70"}]}`
	now = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", "2023-06-01").MatchParam("endDate", "2023-06-02").Reply(200).BodyString(histBody)
	histFirst, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
	require.NoError(t, err)

	now = histFirst.FetchedAt.Add(15 * 24 * time.Hour)
	histCached, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
	require.NoError(t, err)
	require.Equal(t, histFirst.FetchedAt, histCached.FetchedAt, "历史已封账年份在30天内命中缓存")

	// Refresh 跳过缓存并更新抓取时间。
	client.Refresh = true
	now = histFirst.FetchedAt.Add(16 * 24 * time.Hour)
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", "2023-06-01").MatchParam("endDate", "2023-06-02").Reply(200).BodyString(histBody)
	refreshed, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
	require.NoError(t, err)
	require.Equal(t, now, refreshed.FetchedAt)
	client.Refresh = false

	// 损坏缓存自动重新请求并修复。
	entries, err := os.ReadDir(cacheDir)
	require.NoError(t, err)
	for _, entry := range entries {
		require.NoError(t, os.WriteFile(filepath.Join(cacheDir, entry.Name()), []byte("corrupt"), 0644))
	}
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", "2023-06-01").MatchParam("endDate", "2023-06-02").Reply(200).BodyString(histBody)
	recovered, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-02"})
	require.NoError(t, err)
	require.Len(t, recovered.HeList, 1)

	// 3. 覆盖区间复用：已缓存更宽区间时，子区间直接命中切片结果，无需重复请求上游。
	wideBody := `{"flag":"0","heList":[{"workTime":"2023-06-10","oneYear":"1.95","tenYear":"2.68"},{"workTime":"2023-06-05","oneYear":"1.96","tenYear":"2.69"},{"workTime":"2023-06-01","oneYear":"1.97","tenYear":"2.70"}]}`
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", "2023-06-01").MatchParam("endDate", "2023-06-15").Reply(200).BodyString(wideBody)
	wideResp, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-01", "2023-06-15"})
	require.NoError(t, err)
	require.Len(t, wideResp.HeList, 3)

	subResp, err := client.GetChinaBond(context.Background(), &GetChinaBondReq{"2023-06-04", "2023-06-12"})
	require.NoError(t, err)
	require.Len(t, subResp.HeList, 2)
	require.Equal(t, "2023-06-10", subResp.HeList[0].Date)
	require.Equal(t, "2023-06-05", subResp.HeList[1].Date)
	require.Equal(t, wideResp.FetchedAt, subResp.FetchedAt)
	require.Equal(t, wideResp.SourceURL, subResp.SourceURL)

	// 4. 缓存目录不可写（例如文件阻塞目录创建或只读文件系统）时仅告警，已抓取的有效数据照常返回。
	blockerFile := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(blockerFile, []byte("x"), 0644))
	roClient := NewClient(filepath.Join(blockerFile, "chinabond"))
	roClient.Now = func() time.Time { return now }
	gock.New("https://yield.chinabond.com.cn").Get("/cbweb-czb-web/czb/historyQuery").MatchParam("startDate", "2023-07-01").MatchParam("endDate", "2023-07-02").Reply(200).BodyString(`{"flag":"0","heList":[{"workTime":"2023-07-01","oneYear":"1.90","tenYear":"2.64"}]}`)
	roResp, err := roClient.GetChinaBond(context.Background(), &GetChinaBondReq{"2023-07-01", "2023-07-02"})
	require.NoError(t, err, "缓存写入失败不应阻断已成功抓取的数据返回")
	require.Len(t, roResp.HeList, 1)
	require.True(t, gock.IsDone())
}
