package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/cninfo"
	"github.com/alwqx/sec/provider/eastmoney"
	quotehistory "github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestResearchEndpointsValidateParameters(t *testing.T) {
	srv := &desktopServer{dev: true}
	for _, path := range []string{
		"/api/v1/ipo?page=0", "/api/v1/ipo?page=no", "/api/v1/ipo?page=10001",
		"/api/v1/announcements?page=-1", "/api/v1/announcements?code=HK0070", "/api/v1/announcements?code=HK00700&type=q1",
		"/api/v1/financials?code=SH600036&report=unknown", "/api/v1/financials?code=SH600036&period=unknown",
		"/api/v1/history?code=AAPL", "/api/v1/history?code=SH600036other",
	} {
		t.Run(path, func(t *testing.T) {
			rr := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusBadRequest, rr.Code)
		})
	}
	for _, endpoint := range []string{"ipo", "announcements", "financials", "history"} {
		rr := httptest.NewRecorder()
		(&desktopServer{token: "secret"}).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/"+endpoint, nil))
		require.Equal(t, http.StatusForbidden, rr.Code)
	}
}

func TestFinancialsMapping(t *testing.T) {
	defer gock.Off()
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").
		MatchParam("filter", regexp.QuoteMeta(`(SECURITY_CODE="600036")(DATE_TYPE_CODE="001")`)).
		Reply(200).BodyString(`{"success":true,"result":{"data":[{"REPORT_DATE":"2025-12-31 00:00:00","TOTAL_ASSETS":12000000000}]}}`)
	rr := httptest.NewRecorder()
	(&desktopServer{dev: true}).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/financials?code=SH600036&period=annual", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"date":"2025-12-31"`)
	require.Contains(t, rr.Body.String(), `"label":"资产总计"`)
	require.Contains(t, rr.Body.String(), `"TOTAL_ASSETS":12000000000`)
	require.True(t, gock.IsDone())
}

func TestAnnouncementsSanitizeTitlesNamesAndLinks(t *testing.T) {
	defer gock.Off()
	gock.New("https://www.cninfo.com.cn").Post("/new/hisAnnouncement/query").Reply(200).
		BodyString(`{"totalAnnouncement":3,"totalpages":2,"announcements":[{"announcementId":"a1","announcementTitle":"<em>年度</em>报告 &amp; 摘要","announcementTime":1767225600000,"adjunctUrl":"finalpage/2026-01-01/a1.PDF","secCode":"600036","secName":"<em>招商银行</em>"},{"announcementId":"a2","announcementTitle":"已失效","invalidationFlag":1}]}`)
	rr := httptest.NewRecorder()
	(&desktopServer{dev: true}).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/announcements?key=%E6%8B%9B%E5%95%86%E9%93%B6%E8%A1%8C", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `年度报告`)
	require.Contains(t, rr.Body.String(), `"name":"招商银行"`)
	require.NotContains(t, rr.Body.String(), `\u003cem\u003e`)
	require.NotContains(t, rr.Body.String(), `<em>`)
	require.NotContains(t, rr.Body.String(), `已失效`)
	require.Contains(t, rr.Body.String(), `https://static.cninfo.com.cn/finalpage/2026-01-01/a1.PDF`)
	require.Contains(t, rr.Body.String(), `"has_more":true`)
	require.True(t, gock.IsDone())
	for _, unsafe := range []string{"javascript:alert(1)", "https://evil.example/a.pdf", "//evil.example/a.pdf"} {
		require.Contains(t, cninfo.AnnouncementURL(&cninfo.Announcement{ID: "a1", AdjunctURL: unsafe}), "https://www.cninfo.com.cn/new/disclosure/detail?")
	}
}

func TestAnnouncementItemSummarizable(t *testing.T) {
	require.Equal(t, true, announcementItem(&cninfo.Announcement{ID: "1", AdjunctURL: "finalpage/2026-11-01/123456.PDF"})["summarizable"])
	require.Equal(t, false, announcementItem(&cninfo.Announcement{ID: "1", SecCode: "600036"})["summarizable"], "没有 PDF 附件时只有详情页链接，不能摘要")
}

func TestHistoryMapping(t *testing.T) {
	for _, tc := range []struct {
		code, symbol, secid string
		market, volume      int
	}{
		{"SH600036", "600036", "1.600036", 1, 10000},
		{"SZ000001", "000001", "0.000001", 0, 10000},
		{"HK00700", "00700", "116.00700", 116, 100},
	} {
		t.Run(tc.code, func(t *testing.T) {
			defer gock.Off()
			gock.New("https://push2his.eastmoney.com").Get("/api/qt/stock/kline/get").MatchParam("secid", tc.secid).Reply(200).
				BodyString(fmt.Sprintf(`{"data":{"code":%q,"market":%d,"klines":["2026-10-21,40,41,42,39,100,410000,5,2,1,1"]}}`, tc.symbol, tc.market))
			rr := httptest.NewRecorder()
			(&desktopServer{dev: true}).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/history?code="+tc.code, nil))
			require.Equal(t, http.StatusOK, rr.Code)
			require.JSONEq(t, fmt.Sprintf(`{"results":[{"date":"2026-10-21","open":40,"close":41,"high":42,"low":39,"volume":%d,"turnover":410000}]}`, tc.volume), rr.Body.String())
			require.True(t, gock.IsDone())
		})
	}
}

func TestDisclosureURLValidation(t *testing.T) {
	for _, raw := range []string{"javascript:alert(1)", "https://evil.example/", "https://www.cninfo.com.cn@evil.example/", "https://www.cninfo.com.cn:8443/", "http://www.cninfo.com.cn/"} {
		require.Error(t, validateDisclosureURL(raw))
	}
	require.NoError(t, validateDisclosureURL("https://static.cninfo.com.cn/finalpage/2026-01-01/test.PDF"))
	require.NoError(t, validateDisclosureURL("https://www.cninfo.com.cn/new/disclosure/detail?announcementId=1"))
	require.NoError(t, validateDisclosureURL("https://www.sec.gov/Archives/edgar/data/320193/000032019326000026/aapl-20260926.htm"))
	require.Error(t, validateDisclosureURL("https://www.sec.gov/cgi-bin/browse-edgar?action=getcompany"), "sec.gov 只允许申报目录")
	require.Error(t, validateDisclosureURL("http://www.sec.gov/Archives/edgar/data/1/a.htm"))
}

func TestHistoryFilters(t *testing.T) {
	for _, code := range []string{"SH600036", "SZ000001", "HK00700"} {
		for index, fq := range []string{"bfq", "qfq", "hfq"} {
			t.Run(code+fq, func(t *testing.T) {
				defer gock.Off()
				gock.New("https://push2his.eastmoney.com").Get("/api/qt/stock/kline/get").
					MatchParam("beg", "20240101").MatchParam("end", "20241231").MatchParam("fqt", fmt.Sprint(index)).
					Reply(200).BodyString(`{"data":{"code":"600036","market":1,"klines":[]}}`)
				response := httptest.NewRecorder()
				(&desktopServer{dev: true}).Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/history?code="+code+"&begin=2024-01-01&end=2024-12-31&fq="+fq, nil))
				require.Equal(t, 200, response.Code, response.Body.String())
				require.JSONEq(t, `{"results":[]}`, response.Body.String())
				require.True(t, gock.IsDone())
			})
		}
	}
}

func TestAnnouncementCategoryFilters(t *testing.T) {
	for name, category := range map[string]string{
		"annual": cninfo.CategoryAnnual, "halfyear": cninfo.CategoryHalfYear,
		"q1": cninfo.CategoryQ1, "q3": cninfo.CategoryQ3,
	} {
		t.Run(name, func(t *testing.T) {
			defer gock.Off()
			gock.New("https://www.cninfo.com.cn").Post("/new/hisAnnouncement/query").
				MatchParam("category", category).MatchParam("searchkey", "报告").MatchParam("pageNum", "2").
				Reply(200).BodyString(`{"totalAnnouncement":45,"hasMore":true,"announcements":[]}`)
			response := httptest.NewRecorder()
			(&desktopServer{dev: true}).Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/announcements?page=2&key=报告&type="+name, nil))
			require.Equal(t, 200, response.Code, response.Body.String())
			require.JSONEq(t, `{"results":[],"total":45,"has_more":true}`, response.Body.String())
			require.True(t, gock.IsDone())
		})
	}
	// 类别应先于证券身份查询校验，不允许未知分类落回全部公告。
	response := httptest.NewRecorder()
	(&desktopServer{dev: true}).Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/announcements?code=SH600036&type=unknown", nil))
	require.Equal(t, 400, response.Code)
}

func TestHistoryRejectsInvalidFilters(t *testing.T) {
	for _, query := range []string{
		"begin=2024-02-30", "end=20240101", "begin=2024-02-01&end=2024-01-01",
		"begin=1989-12-31&end=1990-01-01", "end=2999-01-01",
		"begin=2010-01-01&end=2015-01-02", "fq=unknown",
	} {
		response := httptest.NewRecorder()
		(&desktopServer{dev: true}).Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/history?code=SH600036&"+query, nil))
		require.Equal(t, 400, response.Code, query)
	}
}

func TestHistoryDoesNotTruncateRange(t *testing.T) {
	defer gock.Off()
	lines := make([]string, 0, 70)
	for day := 0; day < 70; day++ {
		date := time.Date(2024, 1, 1+day, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		lines = append(lines, date+",40,41,42,39,100,410000,5,2,1,1")
	}
	gock.New("https://push2his.eastmoney.com").Get("/api/qt/stock/kline/get").Reply(200).
		JSON(map[string]any{"data": map[string]any{"code": "600036", "market": 1, "klines": lines}})
	response := httptest.NewRecorder()
	(&desktopServer{dev: true}).Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/history?code=SH600036&begin=2024-01-01&end=2024-03-31", nil))
	require.Equal(t, 200, response.Code)
	var data struct {
		Results []map[string]any `json:"results"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &data))
	require.Len(t, data.Results, 70)
	require.Equal(t, "2024-01-01", data.Results[0]["date"])
	require.Equal(t, 10000.0, data.Results[0]["volume"])
}

// fq=ratio 用不复权日线和新浪复权因子计算：2026-07-01 每股分红 1 元，之前的价格乘以 0.9。
func TestHistoryRatio(t *testing.T) {
	defer gock.Off()
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh600036/qfq.js").Reply(200).
		BodyString(`var sh600036qfq={"total":2,"data":[{"d":"2026-07-01", "f":"1"},{"d":"1900-01-01", "f":"1.1111111111111112"}]}`)
	gock.New("https://push2his.eastmoney.com").Get("/api/qt/stock/kline/get").MatchParam("fqt", "0").Reply(200).
		BodyString(`{"data":{"code":"600036","market":1,"klines":["2026-06-29,10,10,11,10,1,100,0,0,0,0.1","2026-06-30,10,10,10,9.5,1,100,0,0,0,0.1","2026-07-01,9,9.9,9.5,8.5,1,100,0,0,0,0.1"]}}`)
	rr := httptest.NewRecorder()
	(&desktopServer{dev: true}).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/history?code=SH600036&begin=2026-06-30&end=2026-07-01&fq=ratio", nil))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var data struct {
		Results []struct {
			Close float64 `json:"close"`
		} `json:"results"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.Len(t, data.Results, 2)
	require.InDelta(t, 9.0, data.Results[0].Close, 1e-9)
	require.InDelta(t, 9.9, data.Results[1].Close, 1e-9)
}

// 港股 ETF 在新浪没有复权因子，重试没有用，返回 404 让页面不显示重新加载按钮。
func TestRatioWithoutFactorsIsNotFound(t *testing.T) {
	defer gock.Off()
	for _, path := range []string{"/api/v1/history", "/api/v1/strategy"} {
		gock.New("https://finance.sina.com.cn").Get("/stock/hkstock/02800/qfq.js").Reply(404)
		rr := httptest.NewRecorder()
		(&desktopServer{dev: true}).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path+"?code=HK02800&begin=2026-01-01&end=2026-01-31&fq=ratio", nil))
		require.Equal(t, http.StatusNotFound, rr.Code, path)
		require.Contains(t, rr.Body.String(), "没有这只证券的复权因子", path)
		require.Contains(t, rr.Body.String(), "可切换为前复权或不复权", path)
	}
}

// 东方财富不可用时，等比复权要用备用数据从开始日期一直覆盖到最新，覆盖不了时提示改开始日期。
func TestRatioRangeNotCovered(t *testing.T) {
	defer gock.Off()
	gock.New("https://finance.sina.com.cn").Get("/realstock/company/sh600036/qfq.js").Reply(200).
		BodyString(`var sh600036qfq={"total":1,"data":[{"d":"1900-01-01", "f":"1"}]}`)
	gock.New("https://push2his.eastmoney.com").Get("/api/qt/stock/kline/get").Persist().Reply(503)
	gock.New("https://money.finance.sina.com.cn").Get("/quotes_service").Reply(200).BodyString(fullSinaBars(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)))
	rr := httptest.NewRecorder()
	(&desktopServer{dev: true}).Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/history?code=SH600036&begin=2021-01-01&end=2026-01-01&fq=ratio", nil))
	require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "近 4 年内")
}

func TestHistoryErrorRatioMessages(t *testing.T) {
	for _, tc := range []struct {
		err    error
		fqt    eastmoney.FuQuanType
		status int
		text   string
	}{
		{fmt.Errorf("%w: %w", quotehistory.ErrRatioUnavailable, sina.ErrNoAdjustFactors), eastmoney.QuoteFQTRatio, 404, "没有这只证券的复权因子"},
		{fmt.Errorf("%w: %w", quotehistory.ErrRatioUnavailable, quotehistory.ErrAdjustMismatch), eastmoney.QuoteFQTRatio, 404, "对不上"},
		{quotehistory.ErrRangeNotCovered, eastmoney.QuoteFQTRatio, 502, "近 4 年内"},
		{quotehistory.ErrRangeNotCovered, eastmoney.QuoteFQTDefault, 502, "请缩短查询区间"},
		{quotehistory.ErrAdjustedUnavailable, eastmoney.QuoteFQTRatio, 502, "无法核对新浪复权因子"},
		{quotehistory.ErrAdjustedUnavailable, eastmoney.QuoteFQTFront, 502, "复权行情暂时获取失败"},
		{fmt.Errorf("等比复权核对: %w", errors.New("EOF")), eastmoney.QuoteFQTRatio, 502, "等比前复权暂时获取失败"},
		{errors.New("EOF"), eastmoney.QuoteFQTFront, 502, "历史行情获取失败"},
	} {
		status, text := historyError(tc.err, tc.fqt)
		require.Equal(t, tc.status, status, tc.err.Error())
		require.Contains(t, text, tc.text, tc.err.Error())
	}
}
