package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func usServer(t *testing.T) *desktopServer {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Cleanup(func() { usFactsCache = &edgar.FactsCache{} })
	return &desktopServer{dev: true, workspace: workspaceStore{path: filepath.Join(t.TempDir(), "workspace.json")}}
}

func usRequest(t *testing.T, srv *desktopServer, path string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
	return rr
}

const usTickers = `{"0":{"cik_str":320193,"ticker":"AAPL","title":"Apple Inc."},"1":{"cik_str":1046179,"ticker":"TSM","title":"TSMC"}}`

// 行情失败时照常返回公司资料，并说明原因。
func TestUSCompany(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193.json").Reply(200).BodyString(`{"name":"Apple Inc.","category":"Large accelerated filer","filings":{"recent":{}}}`)
	gock.New("https://hq.sinajs.cn").Get("/list=gb_aapl").Reply(502)
	rr := usRequest(t, srv, "/api/v1/us/company?code=$AAPL")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var data struct {
		Info struct {
			Company map[string]any `json:"company"`
			Quote   map[string]any `json:"quote"`
		} `json:"info"`
		Notes []string `json:"notes"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.Equal(t, "Large accelerated filer", data.Info.Company["category"])
	require.Nil(t, data.Info.Quote)
	require.Contains(t, data.Notes[0], "行情获取失败")
	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/us/company?code=SH600036").Code)
}

func TestUSFinancials(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000320193.json").Reply(200).
		BodyString(`{"entityName":"Apple Inc.","facts":{"us-gaap":{"NetIncomeLoss":{"units":{"USD":[{"start":"2024-09-29","end":"2025-09-27","val":112,"fp":"FY","form":"10-K","filed":"2025-10-31"}]}}}}}`)
	rr := usRequest(t, srv, "/api/v1/us/financials?code=$AAPL&statement=income")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var data struct {
		Name   string `json:"name"`
		Report struct {
			Periods []struct {
				End    string             `json:"end"`
				Values map[string]float64 `json:"values"`
			} `json:"periods"`
		} `json:"report"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.Equal(t, "Apple Inc.", data.Name)
	require.Equal(t, 112.0, data.Report.Periods[0].Values["net_income"])

	// 10 分钟内切换报表用缓存，不再请求 SEC。
	rr = usRequest(t, srv, "/api/v1/us/financials?code=$AAPL&statement=balance&period=quarter")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.True(t, gock.IsDone())

	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/us/financials?code=$AAPL&statement=x").Code)
	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/us/financials?code=$AAPL&statement=income&period=week").Code)
}

func TestUSFinancialsIFRS(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	// 最近报表改用 IFRS 时用 IFRS 数据，不返回陈旧的历史 US GAAP 报表。
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0001046179.json").Reply(200).BodyString(`{"facts":{
"us-gaap":{"NetIncomeLoss":{"units":{"USD":[{"start":"2020-04-01","end":"2021-03-31","val":10,"form":"20-F","filed":"2021-06-01"}]}}},
"ifrs-full":{"ProfitLoss":{"units":{"JPY":[{"start":"2024-04-01","end":"2025-03-31","val":20,"form":"20-F","filed":"2025-06-01"}]}}}
}}`)
	rr := usRequest(t, srv, "/api/v1/us/financials?code=$TSM&statement=income")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var body struct {
		Report edgar.Report `json:"report"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Equal(t, edgar.IFRS, body.Report.Standard)
	require.Equal(t, "JPY", body.Report.Currency)
	require.Len(t, body.Report.Periods, 1)
	require.Equal(t, "2025-03-31", body.Report.Periods[0].End)
	require.True(t, gock.IsDone())
}

// mockUSValuation 为估值页面和 AI 解读提供同一套 SEC XBRL 与新浪日线。
func mockUSValuation() {
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193.json").Reply(200).BodyString(`{"name":"Apple Inc.","sicDescription":"Electronic Computers","sic":"3571","filings":{"recent":{}}}`)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000320193.json").Reply(200).BodyString(`{"entityName":"Apple Inc.","facts":{
"us-gaap":{
 "Revenues":{"units":{"USD":[
  {"start":"2025-01-01","end":"2025-03-31","val":100,"fp":"Q1","form":"10-Q","filed":"2025-04-30"},
  {"start":"2025-04-01","end":"2025-06-30","val":100,"fp":"Q2","form":"10-Q","filed":"2025-07-30"},
  {"start":"2025-07-01","end":"2025-09-30","val":100,"fp":"Q3","form":"10-Q","filed":"2025-10-30"},
  {"start":"2025-01-01","end":"2025-09-30","val":300,"fp":"Q3","form":"10-Q","filed":"2025-10-30"},
  {"start":"2025-01-01","end":"2025-12-31","val":400,"fp":"FY","form":"10-K","filed":"2026-01-30"}]}},
 "NetIncomeLoss":{"units":{"USD":[
  {"start":"2025-01-01","end":"2025-03-31","val":10,"fp":"Q1","form":"10-Q","filed":"2025-04-30"},
  {"start":"2025-04-01","end":"2025-06-30","val":10,"fp":"Q2","form":"10-Q","filed":"2025-07-30"},
  {"start":"2025-07-01","end":"2025-09-30","val":10,"fp":"Q3","form":"10-Q","filed":"2025-10-30"},
  {"start":"2025-01-01","end":"2025-09-30","val":30,"fp":"Q3","form":"10-Q","filed":"2025-10-30"},
  {"start":"2025-01-01","end":"2025-12-31","val":40,"fp":"FY","form":"10-K","filed":"2026-01-30"}]}},
 "StockholdersEquity":{"units":{"USD":[{"end":"2025-12-31","val":1000,"fp":"FY","form":"10-K","filed":"2026-01-30"}]}}},
"dei":{"EntityCommonStockSharesOutstanding":{"units":{"shares":[{"end":"2026-01-20","val":100,"fp":"FY","form":"10-K","filed":"2026-01-30","accn":"a"}]}}}
}}`)
	gock.New("https://stock.finance.sina.com.cn").Get("/usstock/api/jsonp.php/var.t=/US_MinKService.getDailyK").MatchParam("symbol", "aapl").Reply(200).
		BodyString(`var t=([{"d":"2026-03-02","o":"40","h":"40","l":"40","c":"40","v":"1"},{"d":"2026-03-03","o":"40","h":"40","l":"40","c":"40","v":"1"}]);`)
}

// 美股估值：SEC XBRL 财务数据 + 新浪不复权日线。
func TestUSValuation(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	mockUSValuation()
	rr := usRequest(t, srv, "/api/v1/valuation?code=$aapl")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var data struct {
		Code      string  `json:"code"`
		Currency  string  `json:"currency"`
		MarketCap float64 `json:"market_cap"`
		PE        struct {
			Current float64 `json:"current"`
		} `json:"pe"`
		Dividends any    `json:"dividends"`
		Note      string `json:"dividends_note"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.Equal(t, "$AAPL", data.Code)
	require.Equal(t, "USD", data.Currency)
	require.Equal(t, 4000.0, data.MarketCap)
	require.Equal(t, 100.0, data.PE.Current)
	require.Nil(t, data.Dividends)
	require.Contains(t, data.Note, "可能不分红")
}

func TestUSValuationErrors(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	require.Equal(t, http.StatusNotFound, usRequest(t, srv, "/api/v1/valuation?code=$ZZZZ").Code)

	// 按 IFRS 申报的外国公司暂不支持。网易等按 US GAAP 提交 20-F 的外国公司同样不支持，见 valuation.TestForeignReason。
	gock.New("https://data.sec.gov").Get("/submissions/CIK0001046179.json").Reply(404)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0001046179.json").Reply(200).BodyString(`{"facts":{"ifrs-full":{"Revenue":{"units":{}}}}}`)
	gock.New("https://stock.finance.sina.com.cn").Get("/usstock/api/jsonp.php/var.t=/US_MinKService.getDailyK").Reply(200).BodyString(`var t=(null);`)
	rr := usRequest(t, srv, "/api/v1/valuation?code=$TSM")
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "IFRS")
}

// 美股分红表和 CLI 的 sec info -d 相同；日线读不到时不按拆股调整并标明；SEC 没有的代码返回 404。
func TestUSDividends(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000320193.json").Reply(200).BodyString(`{"entityName":"Apple Inc.","facts":{"us-gaap":{
"CommonStockDividendsPerShareDeclared":{"units":{"USD/shares":[{"start":"2024-09-29","end":"2025-09-27","val":1.02,"form":"10-K","filed":"2025-10-31"}]}},
"PaymentsOfDividends":{"units":{"USD":[{"start":"2024-09-29","end":"2025-09-27","val":15421000000,"form":"10-K","filed":"2025-10-31"}]}}}}}`)
	gock.New("https://stock.finance.sina.com.cn").Get("/usstock/api/jsonp.php/var.t=/US_MinKService.getDailyK").Reply(502)
	gock.New("https://hq.sinajs.cn").Get("/list=gb_aapl").Reply(502)
	rr := usRequest(t, srv, "/api/v1/us/dividends?code=$AAPL")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var body struct {
		Name            string `json:"name"`
		SplitsUnchecked bool   `json:"splits_unchecked"`
		Years           []struct {
			FiscalYear int      `json:"fiscal_year"`
			PerShare   *float64 `json:"per_share"`
			Paid       *float64 `json:"paid"`
		} `json:"years"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Equal(t, "Apple Inc.", body.Name)
	require.True(t, body.SplitsUnchecked)
	require.Len(t, body.Years, 1)
	require.Equal(t, 2025, body.Years[0].FiscalYear)
	require.Equal(t, 1.02, *body.Years[0].PerShare)
	require.Equal(t, 15421000000.0, *body.Years[0].Paid)

	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/us/dividends?code=SH600036").Code)
	require.Equal(t, http.StatusNotFound, usRequest(t, srv, "/api/v1/us/dividends?code=$ZZZZ").Code)

	// 没有 XBRL 财务数据的公司也是 404，不是上游失败。
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0001046179.json").Reply(200).BodyString(`{"facts":{}}`)
	gock.New("https://stock.finance.sina.com.cn").Get("/usstock/api/jsonp.php/var.t=/US_MinKService.getDailyK").Reply(502)
	gock.New("https://hq.sinajs.cn").Get("/list=gb_tsm").Reply(502)
	require.Equal(t, http.StatusNotFound, usRequest(t, srv, "/api/v1/us/dividends?code=$TSM").Code)
}

// 拆股之后还没有申报时，用新浪的当前股数核对日线跳变：拆股前年报的每股股息按 1 拆 4 调整。
func TestUSDividendsSplitWithCurrentShares(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000320193.json").Reply(200).BodyString(`{"entityName":"Apple Inc.","facts":{"us-gaap":{
"CommonStockDividendsPerShareDeclared":{"units":{"USD/shares":[{"start":"2024-09-29","end":"2025-09-27","val":4.00,"form":"10-K","filed":"2025-10-31"}]}}},
"dei":{"EntityCommonStockSharesOutstanding":{"units":{"shares":[{"end":"2025-10-17","val":1000,"form":"10-K","filed":"2025-10-31"}]}}}}}`)
	gock.New("https://stock.finance.sina.com.cn").Get("/usstock/api/jsonp.php/var.t=/US_MinKService.getDailyK").
		Reply(200).BodyString(`var t=([{"d":"2026-03-02","o":"400","h":"400","l":"400","c":"400","v":"1"},{"d":"2026-03-03","o":"100","h":"100","l":"100","c":"100","v":"1"}]);`)
	gock.New("https://hq.sinajs.cn").Get("/list=gb_aapl").
		Reply(200).BodyString(`var hq_str_gb_aapl="苹果,100.0000,-1.90,2026-11-04 09:14:47,-6.4200,325.5800,334.5000,325.3300,351.7300,242.8900,63160026,45152763,400000,8.30,39.990000,0.00,0.00,0.00,0.00,4000,63,329.800";`)
	rr := usRequest(t, srv, "/api/v1/us/dividends?code=$AAPL")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var body struct {
		Splits []struct {
			Date   string  `json:"date"`
			Factor float64 `json:"factor"`
		} `json:"splits"`
		Years []struct {
			PerShare *float64 `json:"per_share"`
		} `json:"years"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Len(t, body.Splits, 1)
	require.Equal(t, "2026-03-03", body.Splits[0].Date)
	require.Equal(t, 4.0, body.Splits[0].Factor)
	require.Equal(t, 1.0, *body.Years[0].PerShare)
}

// 美股财报图表和 A 股格式相同，数据来自 SEC XBRL；参数无效返回 400，SEC 没有这家公司返回 404。
func TestUSFinancialCharts(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000320193.json").Reply(200).BodyString(`{"entityName":"Apple Inc.","facts":{"us-gaap":{
"Revenues":{"units":{"USD":[{"start":"2024-09-29","end":"2025-09-27","val":1000,"form":"10-K","filed":"2025-10-31"}]}},
"CostOfRevenue":{"units":{"USD":[{"start":"2024-09-29","end":"2025-09-27","val":550,"form":"10-K","filed":"2025-10-31"}]}},
"NetIncomeLoss":{"units":{"USD":[{"start":"2024-09-29","end":"2025-09-27","val":250,"form":"10-K","filed":"2025-10-31"}]}}}}}`)
	rr := usRequest(t, srv, "/api/v1/us/financials/charts?code=$AAPL&freq=annual")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var body struct {
		Source  string `json:"source"`
		Periods []struct {
			Label   string `json:"label"`
			Metrics struct {
				GrossMargin *float64 `json:"gross_margin"`
			} `json:"metrics"`
		} `json:"periods"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Equal(t, "sec", body.Source)
	require.Len(t, body.Periods, 1)
	require.Equal(t, "2025", body.Periods[0].Label)
	require.InDelta(t, 45.0, *body.Periods[0].Metrics.GrossMargin, 1e-9)

	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/us/financials/charts?code=$AAPL&freq=month").Code)
	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/us/financials/charts?code=SH600036").Code)
	require.Equal(t, http.StatusNotFound, usRequest(t, srv, "/api/v1/us/financials/charts?code=$ZZZZ").Code)

	// IFRS 公司没有季度数据，提示和财务报表一致。
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0001046179.json").Reply(200).
		BodyString(`{"facts":{"ifrs-full":{"Revenue":{"units":{"TWD":[{"start":"2024-01-01","end":"2024-12-31","val":1,"form":"20-F","filed":"2025-04-17"}]}}}}}`)
	rr = usRequest(t, srv, "/api/v1/us/financials/charts?code=$TSM&freq=quarter")
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Contains(t, rr.Body.String(), "只提交 20-F 年报")
}

// 三个美股 SEC 接口共用参数校验和错误映射：没有 XBRL 数据的公司都是 404，年度、季度参数无效时说明参数名。
func TestUSHandlersSharedErrors(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0001046179.json").Reply(200).BodyString(`{"facts":{}}`)
	rr := usRequest(t, srv, "/api/v1/us/financials?code=$TSM&statement=income")
	require.Equal(t, http.StatusNotFound, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "没有这家公司的财报数据")

	rr = usRequest(t, srv, "/api/v1/us/financials?code=$AAPL&statement=income&period=month")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, rr.Body.String(), "period 须为 annual、quarter 或 halfyear")
	rr = usRequest(t, srv, "/api/v1/us/financials/charts?code=$AAPL&freq=month")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, rr.Body.String(), "freq 须为 annual、quarter 或 halfyear")
	// 先校验代码：代码和其他参数都不对时，提示代码的问题。
	rr = usRequest(t, srv, "/api/v1/us/financials?code=SH600036")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, rr.Body.String(), "只支持美股代码")
}

// 公司资料和行情都失败时 502，用公司资料接口自己的提示。
func TestUSCompanyBothFail(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(500)
	gock.New("https://hq.sinajs.cn").Get("/list=gb_aapl").Reply(502)
	rr := usRequest(t, srv, "/api/v1/us/company?code=$AAPL")
	require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "美股公司资料和行情都获取失败")
}

// usUpstream 不暴露内层错误：内层有 ErrNotFound 时也按 502 返回；没有内层错误时只用提示文字。
func TestUSUpstream(t *testing.T) {
	err := error(usUpstream{"都失败了", fmt.Errorf("公司资料：%w", edgar.ErrNotFound)})
	require.False(t, errors.Is(err, edgar.ErrNotFound))
	require.Equal(t, "都失败了", usUpstream{"都失败了", nil}.Error())
}

// TestServeUSTimeout 验证 serveUS 超时和上游超时都返回 504 及专门的中文提示，不暴露原始 context deadline exceeded；
// 请求方主动取消和 404 保持各自语义。
func TestServeUSTimeout(t *testing.T) {
	srv := usServer(t)
	orig := usRequestTimeout
	usRequestTimeout = 10 * time.Millisecond
	t.Cleanup(func() { usRequestTimeout = orig })

	// 1. serveUS 自身超时返回 504 和专门提示。
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/us/financials?code=$AAPL", nil)
	srv.serveUS(rr, req, "财报", func(ctx context.Context, _ *edgar.Client, _ string) (any, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("读取 SEC：%w", ctx.Err())
	})
	require.Equal(t, http.StatusGatewayTimeout, rr.Code)
	require.Contains(t, rr.Body.String(), "美股财报获取超时，请稍后重试")
	require.NotContains(t, rr.Body.String(), "context deadline exceeded")

	// 2. handleUSCompany 包装成 usUpstream 时，serveUS 超时也返回 504。
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/us/company?code=$AAPL", nil)
	srv.serveUS(rr, req, "公司资料", func(ctx context.Context, _ *edgar.Client, _ string) (any, error) {
		<-ctx.Done()
		return nil, usUpstream{"美股公司资料和行情都获取失败，请稍后重试", ctx.Err()}
	})
	require.Equal(t, http.StatusGatewayTimeout, rr.Code)
	require.Contains(t, rr.Body.String(), "美股公司资料获取超时，请稍后重试")

	// 3. 单次上游请求超时（早于 serveUS 30 秒时限）同样返回 504，含不匹配 DeadlineExceeded 的 net.Error 超时（如 TLS 握手超时）。
	usRequestTimeout = time.Second
	for _, err := range []error{
		fmt.Errorf("request failed: %w", context.DeadlineExceeded),
		fmt.Errorf("request failed: %w", fakeTimeoutError{}),
	} {
		rr = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/v1/us/dividends?code=$AAPL", nil)
		srv.serveUS(rr, req, "分红", func(context.Context, *edgar.Client, string) (any, error) {
			return nil, err
		})
		require.Equal(t, http.StatusGatewayTimeout, rr.Code)
		require.Contains(t, rr.Body.String(), "美股分红获取超时，请稍后重试")
		require.NotContains(t, rr.Body.String(), "TLS handshake timeout")
	}

	// 4. 客户端请求进行中取消时，不写出 504。
	canceledCtx, cancel := context.WithCancel(context.Background())
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/us/financials?code=$AAPL", nil).WithContext(canceledCtx)
	srv.serveUS(rr, req, "财报", func(ctx context.Context, _ *edgar.Client, _ string) (any, error) {
		cancel()
		return nil, ctx.Err()
	})
	require.Empty(t, rr.Body.String())

	// 5. 404 错误在 ctx 到期时仍按 404 返回，不误判成超时。
	usRequestTimeout = 10 * time.Millisecond
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/us/financials?code=$AAPL", nil)
	srv.serveUS(rr, req, "财报", func(ctx context.Context, _ *edgar.Client, _ string) (any, error) {
		<-ctx.Done()
		return nil, edgar.ErrNoXBRL
	})
	require.Equal(t, http.StatusNotFound, rr.Code)
}

// TestUSCompanyPartialTimeout 验证公司资料超时但行情成功时，备注给出专门超时提示，不暴露原始 context deadline exceeded。
func TestUSCompanyPartialTimeout(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Persist().ReplyError(context.DeadlineExceeded)
	gock.New("https://hq.sinajs.cn").Get("/list=gb_aapl").Reply(200).
		BodyString(`var hq_str_gb_aapl="苹果,200.00,1.00,2026-11-06 05:00:00,2.00,198.00,201.00,197.00,230.00,160.00,1000,1000,3000000000000,6.00,33.33,0,0,0,0,15000000000,0,0,0,0,,Nov 05 04:00PM EST,198.00,0,1,2026,200000,0,0,0,0,198.00";`).
		AddHeader("Content-Type", "application/javascript; charset=gbk")
	rr := usRequest(t, srv, "/api/v1/us/company?code=$AAPL")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "公司资料获取超时，请稍后重试")
	require.NotContains(t, rr.Body.String(), "context deadline exceeded")
}

// fakeTimeoutError 模拟 net/http TLS 握手超时：实现 net.Error.Timeout() 但不匹配 context.DeadlineExceeded。
type fakeTimeoutError struct{}

func (fakeTimeoutError) Error() string   { return "net/http: TLS handshake timeout" }
func (fakeTimeoutError) Timeout() bool   { return true }
func (fakeTimeoutError) Temporary() bool { return true }

// 半年度报表和图表：在 6-K 里提交中报的 IFRS 公司返回 H1、H2；US GAAP 公司的图表说明用季度数据。
func TestUSFinancialsHalfYear(t *testing.T) {
	defer gock.Off()
	srv := usServer(t)
	body, err := os.ReadFile("../provider/edgar/testdata/hsbc_companyfacts.json")
	require.NoError(t, err)
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Persist().Reply(200).BodyString(usTickers)
	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0001046179.json").Reply(200).BodyString(string(body))
	rr := usRequest(t, srv, "/api/v1/us/financials?code=$TSM&statement=income&period=halfyear")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var data struct {
		Report edgar.Report `json:"report"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
	require.True(t, data.Report.HalfYear)
	require.Len(t, data.Report.Periods, 8)
	require.Equal(t, "H2", data.Report.Periods[0].FiscalPeriod)

	rr = usRequest(t, srv, "/api/v1/us/financials/charts?code=$TSM&freq=halfyear")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"half_year":true`)
	require.Contains(t, rr.Body.String(), `"label":"FY2025H2"`)

	gock.New("https://data.sec.gov").Get("/api/xbrl/companyfacts/CIK0000320193.json").Reply(200).
		BodyString(`{"entityName":"Apple Inc.","facts":{"us-gaap":{"NetIncomeLoss":{"units":{"USD":[{"start":"2024-09-29","end":"2025-09-27","val":1,"form":"10-K","filed":"2025-10-31"}]}}}}}`)
	rr = usRequest(t, srv, "/api/v1/us/financials/charts?code=$AAPL&freq=halfyear")
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Contains(t, rr.Body.String(), "季度数据")
}
