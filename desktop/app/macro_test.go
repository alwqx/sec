package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func macroRequest(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	srv := &desktopServer{token: "secret"}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: "sec_token", Value: "secret"})
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	return rr
}

const macroTreasuryFeed = `<feed xmlns="http://www.w3.org/2005/Atom"><entry><content><m:properties xmlns:m="m" xmlns:d="d"><d:NEW_DATE>2026-01-02T00:00:00</d:NEW_DATE><d:BC_1MONTH m:null="true"/><d:BC_10YEAR>4.15</d:BC_10YEAR></m:properties></content></entry></feed>`

func mockMacroTreasury(status int, body string) {
	gock.New("https://home.treasury.gov").Get("/resource-center/data-chart-center/interest-rates/pages/xml").MatchParam("field_tdr_date_value", "2026").Reply(status).BodyString(body)
}

func TestMacroCatalog(t *testing.T) {
	rr := macroRequest(t, "/api/v1/macro/catalog")
	require.Equal(t, http.StatusOK, rr.Code)
	var catalog struct {
		Categories []struct{ ID, Title string } `json:"categories"`
		Indicators []struct {
			Region, Command, Period string
		} `json:"indicators"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &catalog))
	require.Len(t, catalog.Categories, 11)
	require.Len(t, catalog.Indicators, 67)
}

func TestMacroData(t *testing.T) {
	isolateHome(t)
	defer gock.Off()
	mockMacroTreasury(200, macroTreasuryFeed)
	rr := macroRequest(t, "/api/v1/macro/data?region=us&command=treasury&begin=20260101&end=20260131")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var dataset map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &dataset))
	require.NotContains(t, dataset, "original")
	require.Contains(t, dataset, "series")
	require.Contains(t, string(dataset["series"]), "美国财政部")
	require.Contains(t, string(dataset["observations"]), "us.treasury.10y.yield")
	// 页面展示后端计算的前值与近期变化。
	require.Contains(t, dataset, "summary")
	require.Contains(t, string(dataset["summary"]), `"series_id":"us.treasury.10y.yield"`)

	// 删除 original 后，NAR 成屋销售等带版权序列仍完整保留真实发布机构、分发渠道与版权声明。
	housingCSV, err := os.ReadFile("../../provider/fred/testdata/us-housing-sales.csv")
	require.NoError(t, err)
	gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").MatchParam("id", "HSN1F,EXHOSLUSM495S").Reply(200).BodyString(string(housingCSV))
	rr = macroRequest(t, "/api/v1/macro/data?region=us&command=housing&component=existing-sales&begin=202608&end=202609&refresh=true")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	dataset = nil
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &dataset))
	require.NotContains(t, dataset, "original")
	var series []struct {
		ID          string `json:"id"`
		Publisher   string `json:"publisher"`
		Distributor string `json:"distributor"`
		SourceURL   string `json:"source_url"`
		Copyright   string `json:"copyright"`
	}
	require.NoError(t, json.Unmarshal(dataset["series"], &series))
	require.NotEmpty(t, series)
	for _, s := range series {
		require.Contains(t, s.Publisher, "National Association of Realtors")
		require.Equal(t, "圣路易斯联储 FRED", s.Distributor)
		require.Contains(t, s.SourceURL, "nar.realtor")
		require.Equal(t, "Copyright, 2016, National Association of Realtors. FRED: Reprinted with permission. Copyrighted: Citation Required.", s.Copyright)
	}
}

// TestMacroDataService 覆盖已迁移到服务层的指标：返回格式与其他指标相同，选项照常生效。
func TestMacroDataService(t *testing.T) {
	isolateHome(t)
	defer gock.Off()
	raw, err := os.ReadFile("../../provider/fred/testdata/production.csv")
	require.NoError(t, err)
	gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").Reply(200).BodyString(string(raw))
	rr := macroRequest(t, "/api/v1/macro/data?region=us&command=capacity-utilization&sector=manufacturing&begin=202402&end=202402")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var dataset map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &dataset))
	require.NotContains(t, dataset, "original")
	require.Contains(t, dataset, "summary")
	require.Contains(t, string(dataset["observations"]), "manufacturing")
	require.True(t, gock.IsDone())
}

func TestMacroDataErrors(t *testing.T) {
	isolateHome(t)
	defer gock.Off()
	for path, status := range map[string]int{
		"/api/v1/macro/data?region=uk&command=cpi":                     http.StatusBadRequest,
		"/api/v1/macro/data?region=us&command=trade&component=--json":  http.StatusBadRequest,
		"/api/v1/macro/data?region=us&command=treasury&begin=2026":     http.StatusBadRequest,
		"/api/v1/macro/data?region=us&command=treasury&begin=19800101": http.StatusBadGateway,
		// 已迁移到服务层的指标，覆盖范围外的参数是类型化的参数错误。
		"/api/v1/macro/data?region=us&command=gdp&begin=1946Q4&end=1947Q1": http.StatusBadRequest,
	} {
		rr := macroRequest(t, path)
		require.Equal(t, status, rr.Code, path)
		require.Contains(t, rr.Body.String(), "error")
	}
	mockMacroTreasury(503, "unavailable")
	rr := macroRequest(t, "/api/v1/macro/data?region=us&command=treasury&begin=20260101&end=20260131")
	require.Equal(t, http.StatusBadGateway, rr.Code)
	require.Contains(t, rr.Body.String(), "503")
}

func TestMacroRequiresToken(t *testing.T) {
	srv := &desktopServer{token: "secret"}
	for _, path := range []string{"/api/v1/macro/catalog", "/api/v1/macro/data?region=us&command=treasury", "/api/v1/macro/compare", "/api/v1/macro/cross-asset?asset=bond:10y"} {
		rr := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusForbidden, rr.Code, path)
	}
}

func TestMacroCompareRejectsUnknownPair(t *testing.T) {
	rr := macroRequest(t, "/api/v1/macro/compare?pair=nope")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, rr.Body.String(), "未知配对")
}

func TestMacroCrossAssetRejectsInvalidInput(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v1/macro/cross-asset":                                 "至少指定一个资产",
		"/api/v1/macro/cross-asset?asset=crypto:BTC":                "不支持资产类型",
		"/api/v1/macro/cross-asset?asset=bond:10y&macro=us/nope":    "宏观序列写法",
		"/api/v1/macro/cross-asset?asset=bond:10y&begin=2026-01-01": "开始日期",
	} {
		rr := macroRequest(t, path)
		require.Equal(t, http.StatusBadRequest, rr.Code, path)
		require.Contains(t, rr.Body.String(), want, path)
	}
}
