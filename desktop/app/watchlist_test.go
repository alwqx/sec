package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/watchlist"
	"github.com/stretchr/testify/require"
)

func TestDesktopSharesWatchlistAndSettingsCannotOverwriteIt(t *testing.T) {
	s := &desktopServer{dev: true, workspace: workspaceStore{path: filepath.Join(t.TempDir(), "workspace.json")}}
	store, err := s.sharedWatchlist()
	require.NoError(t, err)
	sec := sina.BasicSecurity{Code: "600036", ExCode: "SH600036", Name: "招商银行", SecurityType: types.SecurityTypeStock}
	// 共享存储模拟 CLI 独立进程写入，Desktop 查询应立即看到。
	_, _, err = store.Add(context.Background(), sec)
	require.NoError(t, err)
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/workspace", nil))
	require.Equal(t, 200, response.Code)
	require.Contains(t, response.Body.String(), "SH600036")
	// 空的过期快照不得通过保存设置删掉 CLI 自选。
	request := httptest.NewRequest("PUT", "/api/v1/workspace", strings.NewReader(`{"watchlist":[],"settings":{"refresh_seconds":15,"theme":"light"}}`))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "SH600036")
	prefs, err := os.ReadFile(s.workspace.path)
	require.NoError(t, err)
	require.NotContains(t, string(prefs), "watchlist")
	// Desktop 增加的证券可经公共存储读取，删除也即时共享。
	for _, action := range []string{"add", "remove"} {
		body := `{"action":"remove","code":"SH600036"}`
		if action == "add" {
			body = `{"action":"add","security":{"code":"510300","ex_code":"SH510300","name":"ETF","security_type":"fund"}}`
		}
		request = httptest.NewRequest("POST", "/api/v1/watchlist", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response = httptest.NewRecorder()
		s.Handler().ServeHTTP(response, request)
		require.Equal(t, 200, response.Code, response.Body.String())
	}
	items, err := store.List(context.Background())
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "SH510300", items[0].ExCode)
	require.Equal(t, types.SecurityTypeFund, items[0].SecurityType)
	_, _, err = store.Remove(context.Background(), "SH510300")
	require.NoError(t, err)
	response = httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/watchlist", nil))
	require.JSONEq(t, `{"results":[]}`, response.Body.String())

	// Desktop 添加指数自选后，携带该快照保存工作台设置也不返回 400。
	request = httptest.NewRequest("POST", "/api/v1/watchlist", strings.NewReader(`{"action":"add","security":{"code":"000001","ex_code":"SH000001","name":"上证指数","exchange":"sh","security_type":"index"}}`))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	require.Equal(t, 200, response.Code, response.Body.String())

	request = httptest.NewRequest("PUT", "/api/v1/workspace", strings.NewReader(`{"watchlist":[{"code":"000001","ex_code":"SH000001","name":"上证指数","exchange":"sse","security_type":"index"}],"settings":{"refresh_seconds":15,"theme":"dark","sidebar_hidden":true}}`))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"security_type":"index"`)
}

func TestWatchlistMutationsRejectCrossSiteAndInvalidRequests(t *testing.T) {
	s := &desktopServer{token: "secret", workspace: workspaceStore{path: filepath.Join(t.TempDir(), "workspace.json")}}
	for _, tc := range []struct {
		body, origin string
		token        bool
		status       int
	}{
		{`{"action":"remove","code":"SH600036"}`, "", false, 403},
		{`{"action":"remove","code":"SH600036"}`, "https://evil.example", true, 403},
		{`{"action":"replace"}`, "", true, 400},
		{`{"action":"add","security":{"code":"600036","ex_code":"SZ000001","name":"wrong"}}`, "", true, 400},
		{`{"action":"remove","code":"../../file"}`, "", true, 400},
	} {
		request := httptest.NewRequest("POST", "/api/v1/watchlist", strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", tc.origin)
		if tc.token {
			request.AddCookie(&http.Cookie{Name: "sec_token", Value: "secret"})
		}
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, request)
		require.Equal(t, tc.status, response.Code, response.Body.String())
	}
}

func TestCLIAndDesktopBidirectionalThesisTagsAndChecklist(t *testing.T) {
	s := &desktopServer{dev: true, workspace: workspaceStore{path: filepath.Join(t.TempDir(), "workspace.json")}}
	store, err := s.sharedWatchlist()
	require.NoError(t, err)
	ctx := context.Background()

	// 1. CLI 写入证券、投资逻辑、标签和检查项，Desktop 接口立即可见。
	_, _, err = store.Add(ctx, sina.BasicSecurity{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock})
	require.NoError(t, err)
	_, _, err = store.Add(ctx, sina.BasicSecurity{Code: "00700", ExCode: "HK00700", Name: "腾讯控股", SecurityType: types.SecurityTypeStock})
	require.NoError(t, err)

	cliThesis := "高端白酒品牌护城河"
	tr := true
	_, _, err = store.Update(ctx, "SH600519", watchlist.Patch{
		Thesis:         &cliThesis,
		AddTags:        []string{"能力圈内", "消费"},
		PatchChecklist: []watchlist.ChecklistPatch{{ID: "business_circle", Checked: &tr}},
	})
	require.NoError(t, err)

	resp := httptest.NewRecorder()
	s.Handler().ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/api/v1/watchlist", nil))
	require.Equal(t, http.StatusOK, resp.Code)
	require.Contains(t, resp.Body.String(), `"thesis":"高端白酒品牌护城河"`)
	require.Contains(t, resp.Body.String(), `"checklist_checked":1`)

	// 2. Desktop 修改备注、追加标签、勾选财务检查项，CLI 存储立即读到一致结果且不覆盖原有投资逻辑。
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/watchlist", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		return rr
	}
	rr := post(`{"action":"update","code":"SH600519","note":"关注批价企稳","add_tags":["高ROE"],"check":{"id":"fin_roe","checked":true,"note":"10年ROE均超25%"}}`)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	items, err := store.List(ctx)
	require.NoError(t, err)
	require.Equal(t, "高端白酒品牌护城河", items[0].Thesis)
	require.Equal(t, "关注批价企稳", items[0].Note)
	require.Equal(t, []string{"能力圈内", "消费", "高ROE"}, items[0].Tags)
	require.Equal(t, 2, items[0].CheckedCount())

	// 3. Desktop 检查清单接口：quality=1 时挂载 sec quality 参考数值；港股返回暂不支持说明。
	prevAnalyze := analyzeQuality
	val := 29.5
	analyzeQuality = func(_ context.Context, code string, _ quality.USClient) (*quality.Result, error) {
		return quality.Compute(quality.Input{
			Code: code, Name: "贵州茅台", Market: "cn", Currency: "CNY",
			Years: []quality.Year{{Year: "2024", End: "2024-12-31", ROE: &val, NetProfit: &val, ParentNetProfit: &val}},
		}), nil
	}
	defer func() { analyzeQuality = prevAnalyze }()

	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/watchlist/checklist?code=SH600519&quality=1", nil))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"checked_count":2`)
	require.Contains(t, rr.Body.String(), `"quality_supported":true`)
	require.Contains(t, rr.Body.String(), `"roe_mean"`)

	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/watchlist/checklist?code=HK00700&quality=1", nil))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"quality_supported":false`)
	require.Contains(t, rr.Body.String(), "港股暂不支持")

	// 未加入自选的证券返回 404，未知检查项返回 400。
	require.Equal(t, http.StatusNotFound, post(`{"action":"update","code":"SH601318","note":"x"}`).Code)
	require.Equal(t, http.StatusBadRequest, post(`{"action":"update","code":"SH600519","check":{"id":"bad_id","checked":true}}`).Code)
}
