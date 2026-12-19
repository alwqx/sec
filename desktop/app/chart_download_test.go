package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buffer bytes.Buffer
	require.NoError(t, png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, width, height))))
	return buffer.Bytes()
}

func TestChartDownloadFilename(t *testing.T) {
	for _, item := range []struct{ code, chart, period, want string }{
		{"SH600519", "sankey", "2025", "SH600519_利润构成_2025.png"},
		{" sz000001 ", "income_waterfall", "2025Q3", "SZ000001_利润瀑布_2025Q3.png"},
		{"$AAPL", "cash_waterfall", "FY2026Q1", "AAPL_现金变动_FY2026Q1.png"},
		{"$BRK.B", "trends", "FY2016-FY2025", "BRK-B_趋势总览_FY2016-FY2025.png"},
		{"BJ430047", "trends", "2016Q1-2025Q4", "BJ430047_趋势总览_2016Q1-2025Q4.png"},
	} {
		got, err := chartDownloadFilename(item.code, item.chart, item.period)
		require.NoError(t, err)
		require.Equal(t, item.want, got)
	}
	for _, item := range []struct{ code, chart, period string }{
		{"HK00700", "sankey", "2025"},
		{"../SH600519", "sankey", "2025"},
		{"SH600519", "report", "2025"},
		{"SH600519", "sankey", "../2025"},
		{"SH600519", "sankey", "2025†"},
		{"SH600519", "sankey", "2025/Q3"},
		{"SH600519", "sankey", ""},
	} {
		_, err := chartDownloadFilename(item.code, item.chart, item.period)
		require.Error(t, err, item)
	}
}

func TestValidateChartPNG(t *testing.T) {
	require.NoError(t, validateChartPNG(testPNG(t, 4, 3)))
	require.Error(t, validateChartPNG([]byte("not a png")))
	require.Error(t, validateChartPNG(append([]byte("\x89PNG\r\n\x1a\n"), []byte("garbage")...)))
	require.Error(t, validateChartPNG(testPNG(t, chartDownloadMaxSide+1, 1)))
}

func TestChartDownloadEndpoint(t *testing.T) {
	s := &desktopServer{token: "secret", downloadRoot: t.TempDir()}
	post := func(query string, body []byte, contentType, origin string, authorized bool) *httptest.ResponseRecorder {
		request := httptest.NewRequest("POST", "/api/v1/financials/charts/download?"+query, bytes.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		if authorized {
			request.AddCookie(&http.Cookie{Name: "sec_token", Value: s.token})
		}
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, request)
		return response
	}
	picture := testPNG(t, 8, 6)
	valid := "code=SH600519&chart=sankey&period=2025"

	require.Equal(t, 403, post(valid, picture, "image/png", "", false).Code)
	require.Equal(t, 403, post(valid, picture, "image/png", "https://external.example", true).Code)
	require.Equal(t, 415, post(valid, picture, "application/json", "", true).Code)
	require.Equal(t, 400, post("code=SH600519&chart=other&period=2025", picture, "image/png", "", true).Code)
	require.Equal(t, 400, post("code=SH600519&chart=sankey&period=..", picture, "image/png", "", true).Code)
	require.Equal(t, 400, post("code=HK00700&chart=sankey&period=2025", picture, "image/png", "", true).Code)
	require.Equal(t, 400, post(valid, []byte("<svg/>"), "image/png", "", true).Code)
	require.Equal(t, 400, post(valid, nil, "image/png", "", true).Code)
	require.Equal(t, 413, post(valid, bytes.Repeat([]byte{0}, chartDownloadLimit+1), "image/png", "", true).Code)

	for _, want := range []string{"SH600519_利润构成_2025.png", "SH600519_利润构成_2025_2.png"} {
		response := post(valid, picture, "image/png", "", true)
		require.Equal(t, 200, response.Code, response.Body.String())
		var saved savedDownload
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &saved))
		require.Equal(t, want, saved.Filename)
		body, err := os.ReadFile(saved.Path)
		require.NoError(t, err)
		require.Equal(t, picture, body)
	}
	files, err := os.ReadDir(s.downloadRoot)
	require.NoError(t, err)
	require.Len(t, files, 2)
	for _, file := range files {
		require.False(t, strings.HasPrefix(file.Name(), ".sec-download-"))
	}
}

func TestValidateShareURL(t *testing.T) {
	clean, err := validateShareURL("https://x.com/intent/post?text=" + "%E8%B4%B5%E5%B7%9E%E8%8C%85%E5%8F%B0%20%23A%E8%82%A1&hashtags=%E8%B4%A2%E6%8A%A5")
	require.NoError(t, err)
	require.Equal(t, "https://x.com/intent/post?hashtags=%E8%B4%A2%E6%8A%A5&text=%E8%B4%B5%E5%B7%9E%E8%8C%85%E5%8F%B0+%23A%E8%82%A1", clean)
	for _, raw := range []string{
		"http://x.com/intent/post?text=a",
		"https://twitter.com/intent/post?text=a",
		"https://x.com.evil.example/intent/post?text=a",
		"https://user@x.com/intent/post?text=a",
		"https://x.com/intent/post",
		"https://x.com/intent/post?text=a&url=https://evil.example",
		"https://x.com/intent/post?text=a&text=b",
		"https://x.com/intent/post?text=a#frag",
		"https://x.com/i/oauth2/authorize?text=a",
		"https://x.com/intent/post?text=" + strings.Repeat("a", 2048),
		"javascript:alert(1)",
	} {
		_, err := validateShareURL(raw)
		require.Error(t, err, raw)
	}
}
