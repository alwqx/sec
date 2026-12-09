package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestHandleQuote(t *testing.T) {
	defer gock.Off()

	body := `var hq_str_sh688047="龙芯中科,131.560,131.600,131.950,132.870,130.820,131.950,132.000,1972190,259739142.000,3237,131.950,1900,131.940,1000,131.930,6331,131.920,430,131.880,200,132.000,600,132.010,300,132.020,2373,132.040,2340,132.050,2025-07-10,15:00:01,00,";`
	gock.New("https://hq.sinajs.cn").Get("/list=sh688047").
		Reply(200).BodyString(body).
		Header.Add("content-type", "application/javascript; charset=gbk")

	srv := &desktopServer{token: "secret"}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/quote?code=SH688047", nil)
	req.AddCookie(&http.Cookie{Name: "sec_token", Value: "secret"})
	rr := httptest.NewRecorder()

	srv.Handler().ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"ex_code":"SH688047"`)
}

func TestHandleQuoteHKIndexAndNotFound(t *testing.T) {
	defer gock.Off()

	hsiBody := `var hq_str_hkHSI="HSI,恒生指数,22640.950,22902.430,22805.430,22596.770,22800.889,-101.541,-0.443,0.00000,0.00000,204099907,16728313879,0.000,0.000,28056.100,21915.880,2026/12/01,16:08";`
	gock.New("https://hq.sinajs.cn").Get("/list=hkHSI").
		Reply(200).BodyString(hsiBody).
		Header.Add("content-type", "application/javascript; charset=utf-8")

	srv := &desktopServer{dev: true}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/quote?code=HKHSI", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"ex_code":"HKHSI"`)
	require.Contains(t, rr.Body.String(), `"volume":204099907000`)

	gock.New("https://hq.sinajs.cn").Get("/list=hkNOPE").
		Reply(200).BodyString(`var hq_str_hkNOPE="";`).
		Header.Add("content-type", "application/javascript; charset=utf-8")

	rr = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/quote?code=HKNOPE", nil))
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.True(t, gock.IsDone())
}

func TestHandleQuoteRequiresToken(t *testing.T) {
	srv := &desktopServer{token: "secret"}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/quote?code=SH688047", nil)
	rr := httptest.NewRecorder()

	srv.Handler().ServeHTTP(rr, req)

	require.Equal(t, http.StatusForbidden, rr.Code)
}

func TestHandleSearchMissingKey(t *testing.T) {
	srv := &desktopServer{token: "secret", dev: true}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search", nil)
	rr := httptest.NewRecorder()

	srv.Handler().ServeHTTP(rr, req)

	require.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestWithRecover(t *testing.T) {
	srv := &desktopServer{token: "secret"}
	panicHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/quote", nil)
	rr := httptest.NewRecorder()

	require.NotPanics(t, func() {
		srv.withRecover(panicHandler).ServeHTTP(rr, req)
	})
	require.Equal(t, http.StatusInternalServerError, rr.Code)
	require.Contains(t, rr.Body.String(), "服务暂时不可用，请稍后重试")
}

func TestCompanyAPIsRejectUnsupportedCodes(t *testing.T) {
	for _, endpoint := range []string{"company", "dividends"} {
		for _, code := range []string{"", "HK00700", "$AAPL", "SH600036/other"} {
			t.Run(endpoint+code, func(t *testing.T) {
				srv := &desktopServer{dev: true}
				rr := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/"+endpoint+"?code="+code, nil))
				require.Equal(t, http.StatusBadRequest, rr.Code)
			})
		}
		srv := &desktopServer{token: "secret"}
		rr := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/"+endpoint+"?code=SH600036", nil))
		require.Equal(t, http.StatusForbidden, rr.Code)
	}
}

func TestHandleCompany(t *testing.T) {
	defer gock.Off()
	gock.New("https://vip.stock.finance.sina.com.cn").
		Get("/corp/go.php/vCI_CorpInfo/stockid/600036.phtml").
		Reply(200).BodyString(`<table id="comInfo1"><tr><td>名称</td><td>招商银行</td><td>英文</td><td>CMB</td></tr></table>`).
		Header.Add("Content-Type", "text/html; charset=utf-8")
	srv := &desktopServer{dev: true}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/company?code=sh600036", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	require.JSONEq(t, `{"name":"招商银行","en_name":"CMB","history_name":"","listing_date":"","listing_price":0,"website":"","register_address":"","business_address":"","main_business":""}`, rr.Body.String())
	require.True(t, gock.IsDone())
}

func TestHandleCompanyEmptyPage(t *testing.T) {
	defer gock.Off()
	gock.New("https://vip.stock.finance.sina.com.cn").Get("/corp/go.php/vCI_CorpInfo/stockid/600036.phtml").Reply(200).BodyString(`<html></html>`)
	srv := &desktopServer{dev: true}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/company?code=SH600036", nil))
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestHandleDividends(t *testing.T) {
	defer gock.Off()
	gock.New("https://vip.stock.finance.sina.com.cn").Get("/corp/go.php/vISSUE_ShareBonus/stockid/600036.phtml").Reply(200).
		BodyString(`<table id="sharebonus_1"><tr><td>2026-06-01</td><td>0</td><td>1</td><td>20</td><td>实施</td><td>2026-07-02</td><td>2026-07-01</td><td></td><td></td></tr></table>`)
	srv := &desktopServer{dev: true}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/dividends?code=SH600036", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	require.JSONEq(t, `{"results":[{"public_date":"2026-06-01","record_date":"2026-07-01","dividend_date":"2026-07-02","shares":0,"add_shares":1,"bonus":20}]}`, rr.Body.String())
}

func TestHandleDividendsEmpty(t *testing.T) {
	defer gock.Off()
	gock.New("https://vip.stock.finance.sina.com.cn").Get("/corp/go.php/vISSUE_ShareBonus/stockid/600036.phtml").Reply(200).BodyString(`<html></html>`)
	srv := &desktopServer{dev: true}
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/dividends?code=SH600036", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	require.JSONEq(t, `{"results":[]}`, rr.Body.String())
}

func TestWithHost(t *testing.T) {
	// dev 模式端口固定又没有鉴权，同样要校验。Vite 代理转发的 Host 是 localhost:5173。
	for _, dev := range []bool{false, true} {
		srv := &desktopServer{token: "secret", dev: dev}
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "sec_token", Value: "secret"})
		})
		for _, tc := range []struct {
			host string
			ok   bool
		}{
			{"127.0.0.1:53000", true}, {"127.0.0.1", true}, {"localhost:53000", true}, {"localhost:5173", true},
			{"evil.example.com", false}, {"evil.example.com:53000", false}, {"127.0.0.1.evil.example.com:53000", false}, {"[::1]:53000", false}, {"", false},
		} {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tc.host
			rr := httptest.NewRecorder()
			srv.withHost(next).ServeHTTP(rr, req)
			if tc.ok {
				require.Equal(t, http.StatusOK, rr.Code, tc.host)
				continue
			}
			require.Equal(t, http.StatusForbidden, rr.Code, tc.host)
			require.Empty(t, rr.Result().Cookies(), "不能把 token 发给其他域名: %s", tc.host)
		}
	}
}

func TestPublicHandlerChecksHost(t *testing.T) {
	srv := &desktopServer{token: "secret"}
	request := func(host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
		req.Host = host
		req.AddCookie(&http.Cookie{Name: "sec_token_53000", Value: "secret"})
		rr := httptest.NewRecorder()
		srv.publicHandler().ServeHTTP(rr, req)
		return rr
	}
	require.Equal(t, http.StatusOK, request("127.0.0.1:53000").Code)
	require.Equal(t, http.StatusForbidden, request("evil.example.com:53000").Code, "cookie 正确也要拒绝")
}

func TestTokenCookieIncludesPort(t *testing.T) {
	// 浏览器 cookie 不分端口：同时运行的两个 sec web 各用各的 token，互不覆盖。
	srv := &desktopServer{token: "secret"}
	code := srv.launches.issue()
	page := serveHost(srv, "127.0.0.1:8686", "/?launch="+code)
	cookies := page.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, "sec_token_8686", cookies[0].Name)
	require.True(t, cookies[0].HttpOnly)
	require.Zero(t, cookies[0].MaxAge, "Desktop 每次启动换 token，用会话 cookie")
	require.Equal(t, http.StatusOK, serveHost(srv, "127.0.0.1:8686", "/api/v1/version", cookies[0]).Code)
	require.Equal(t, http.StatusForbidden, serveHost(srv, "127.0.0.1:8687", "/api/v1/version", cookies[0]).Code)
}

func TestLaunchCodeGivesCookieOnce(t *testing.T) {
	srv := &desktopServer{token: "secret", persistentToken: true}
	// 没有凭据：首页、静态资源和接口都不给 token。
	for _, path := range []string{"/", "/index.html", "/assets/app.js", "/?launch=", "/?launch=wrong"} {
		rr := serveHost(srv, "127.0.0.1:8686", path)
		require.Equal(t, http.StatusForbidden, rr.Code, path)
		require.Empty(t, rr.Result().Cookies(), path)
		require.Equal(t, "no-store", rr.Header().Get("Cache-Control"), path)
	}

	code := srv.launches.issue()
	rr := serveHost(srv, "127.0.0.1:8686", "/?launch="+code+"&tab=watch")
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Equal(t, "/?tab=watch", rr.Header().Get("Location"), "去掉凭据，保留其他参数")
	cookies := rr.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, 30*24*60*60, cookies[0].MaxAge, "sec web 的 token 跨重启不变，cookie 保留 30 天")

	// 凭据只能用一次。
	rr = serveHost(srv, "127.0.0.1:8686", "/?launch="+code)
	require.Equal(t, http.StatusForbidden, rr.Code)
	require.Empty(t, rr.Result().Cookies())
	// 已有 cookie 时带着旧凭据也能进，只是去掉参数。
	rr = serveHost(srv, "127.0.0.1:8686", "/?launch="+code, cookies[0])
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Empty(t, rr.Result().Cookies())
	require.NotEqual(t, http.StatusForbidden, serveHost(srv, "127.0.0.1:8686", "/", cookies[0]).Code)
	// 错误的 cookie 值不能用。
	require.Equal(t, http.StatusForbidden, serveHost(srv, "127.0.0.1:8686", "/", &http.Cookie{Name: "sec_token_8686", Value: "guess"}).Code)
}

func TestEmptyTokenNeverAuthorizes(t *testing.T) {
	srv := &desktopServer{}
	require.Equal(t, http.StatusForbidden, serveHost(srv, "127.0.0.1:8686", "/api/v1/version", &http.Cookie{Name: "sec_token_8686", Value: ""}).Code)
}

func serveHost(srv *desktopServer, host, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	srv.publicHandler().ServeHTTP(rr, req)
	return rr
}

// 经 HTTPS 访问时 cookie 带 Secure；本机 HTTP 不带，否则 Safari 和 WKWebView 不接受。
func TestTokenCookieSecureOnlyOverTLS(t *testing.T) {
	srv := &desktopServer{token: "secret"}
	for _, tls := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/?launch="+srv.launches.issue(), nil)
		req.Host = "127.0.0.1:8686"
		if tls {
			req = httptest.NewRequest(http.MethodGet, "https://127.0.0.1:8686/?launch="+srv.launches.issue(), nil)
		}
		rr := httptest.NewRecorder()
		srv.publicHandler().ServeHTTP(rr, req)
		require.Equal(t, http.StatusSeeOther, rr.Code)
		cookies := rr.Result().Cookies()
		require.Len(t, cookies, 1)
		require.Equal(t, tls, cookies[0].Secure, "tls=%v", tls)
	}
}
