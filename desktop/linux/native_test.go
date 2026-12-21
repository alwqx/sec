package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWithNative(t *testing.T) {
	var got string
	actions := nativeActions{
		"open": func(arg string) error { got = arg; return nil },
		"fail": func(string) error { return errors.New("打开失败") },
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := withNative("s3cret", actions, next)
	doHost := func(host, method, path, secret, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = host
		if secret != "" {
			req.Header.Set(nativeHeader, secret)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	do := func(method, path, secret, body string) *httptest.ResponseRecorder {
		return doHost("127.0.0.1:12345", method, path, secret, body)
	}

	require.Equal(t, http.StatusTeapot, do(http.MethodGet, "/api/v1/quotes", "", "").Code, "其他路径交给工作台")
	require.Equal(t, http.StatusForbidden, doHost("evil.example:12345", http.MethodPost, nativePrefix+"open", "s3cret", `"x"`).Code, "拒绝非本机 Host（防 DNS 重绑定）")
	require.Equal(t, http.StatusNoContent, doHost("localhost:12345", http.MethodPost, nativePrefix+"open", "s3cret", `"https://example.com"`).Code)
	require.Equal(t, http.StatusForbidden, do(http.MethodPost, nativePrefix+"open", "", `"x"`).Code)
	require.Equal(t, http.StatusForbidden, do(http.MethodPost, nativePrefix+"open", "wrong", `"x"`).Code)
	require.Equal(t, http.StatusMethodNotAllowed, do(http.MethodGet, nativePrefix+"open", "s3cret", "").Code)
	require.Equal(t, http.StatusNotFound, do(http.MethodPost, nativePrefix+"nope", "s3cret", `""`).Code)
	require.Equal(t, http.StatusBadRequest, do(http.MethodPost, nativePrefix+"open", "s3cret", `{}`).Code)

	rec := do(http.MethodPost, nativePrefix+"open", "s3cret", `"https://www.cninfo.com.cn/a.pdf"`)
	require.Equal(t, http.StatusNoContent, rec.Code)
	require.Equal(t, "https://www.cninfo.com.cn/a.pdf", got)

	rec = do(http.MethodPost, nativePrefix+"fail", "s3cret", `""`)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	require.Contains(t, rec.Body.String(), "打开失败")

	// 空密钥必须始终拒绝，避免 ConstantTimeCompare("", "") 误放行。
	emptySecret := withNative("", actions, next)
	req := httptest.NewRequest(http.MethodPost, nativePrefix+"open", strings.NewReader(`"x"`))
	req.Host = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	emptySecret.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestBridgeJS(t *testing.T) {
	js := bridgeJS("http://127.0.0.1:54321", "abc123", map[string]string{"secOpenShare": "open-share", "secOpenDisclosure": "open-disclosure"})
	require.Contains(t, js, `if(location.origin!=="http://127.0.0.1:54321")return;`)
	require.Contains(t, js, `"X-Sec-Native":"abc123"`)
	require.Contains(t, js, `(await r.text()).trim()`)
	require.Contains(t, js, `window["secOpenDisclosure"]=call("open-disclosure")`)
	require.Less(t, strings.Index(js, "secOpenDisclosure"), strings.Index(js, "secOpenShare"), "按名字排序，输出稳定")
}
