package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alwqx/sec/telemetry"
	"github.com/stretchr/testify/require"
)

// isolateTelemetry 隔离 HOME 与埋点相关环境变量。
func isolateTelemetry(t *testing.T) {
	t.Helper()
	isolateHome(t)
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("SEC_TELEMETRY", "")
	t.Setenv("CI", "")
}

// telemetryServer 返回同步写入埋点的测试服务（跳过鉴权）。
func telemetryServer(web bool) *desktopServer {
	surface := telemetry.SurfaceDesktop
	if web {
		surface = telemetry.SurfaceWeb
	}
	rec := newTelemetryRecorder(surface)
	rec.syncMode = true
	return &desktopServer{dev: true, web: web, telemetry: rec}
}

func enableTelemetry(t *testing.T) {
	t.Helper()
	_, err := telemetry.SetEnabled(context.Background(), true)
	require.NoError(t, err)
}

func queued(t *testing.T) []telemetry.Event {
	t.Helper()
	events, err := telemetry.Inspect(context.Background())
	require.NoError(t, err)
	return events
}

func serve(s *desktopServer, method, target, body string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	s.Handler().ServeHTTP(rr, req)
	return rr
}

func TestTelemetrySettingsGetPutReset(t *testing.T) {
	isolateTelemetry(t)
	s := telemetryServer(false)

	rr := serve(s, http.MethodGet, "/api/v1/telemetry/settings", "")
	require.Equal(t, http.StatusOK, rr.Code)
	var got telemetrySettings
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.True(t, got.Enabled, "默认开启（Opt-out）")
	require.True(t, got.ConfigEnabled)
	require.False(t, got.StateExists, "只读查询不创建 state.json")
	require.Empty(t, got.InstallID)
	require.NotContains(t, rr.Body.String(), "state_path", "不返回本地路径")

	for _, body := range []string{``, `{}`, `{"enabled":"yes"}`, `{"enabled":true,"extra":1}`, `{"enabled":true}{}`} {
		require.Equal(t, http.StatusBadRequest, serve(s, http.MethodPut, "/api/v1/telemetry/settings", body).Code, body)
	}

	rr = serve(s, http.MethodPut, "/api/v1/telemetry/settings", `{"enabled":true}`)
	require.Equal(t, http.StatusOK, rr.Code)
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.True(t, got.Enabled)
	require.True(t, got.ConfigEnabled)
	require.True(t, got.StateExists)
	require.NotEmpty(t, got.InstallID)
	require.True(t, telemetry.Enabled(context.Background()), "与 CLI 共用 state.json")
	oldID := got.InstallID

	rr = serve(s, http.MethodPost, "/api/v1/telemetry/reset-id", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.NotEmpty(t, got.InstallID)
	require.NotEqual(t, oldID, got.InstallID)

	// 环境变量强制关闭时，设置页能看到原因。
	t.Setenv("DO_NOT_TRACK", "1")
	rr = serve(s, http.MethodGet, "/api/v1/telemetry/settings", "")
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.False(t, got.Enabled)
	require.True(t, got.ConfigEnabled)
	require.Equal(t, "DO_NOT_TRACK", got.DisabledByEnv)

	rr = serve(s, http.MethodPut, "/api/v1/telemetry/settings", `{"enabled":false}`)
	require.Equal(t, http.StatusOK, rr.Code)
	require.False(t, telemetry.Status(context.Background()).ConfigEnabled)
}

func TestTelemetrySettingsRequireAuth(t *testing.T) {
	isolateTelemetry(t)
	s := &desktopServer{token: "secret", telemetry: newTelemetryRecorder(telemetry.SurfaceDesktop)}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/telemetry/settings"},
		{http.MethodPut, "/api/v1/telemetry/settings"},
		{http.MethodPost, "/api/v1/telemetry/reset-id"},
		{http.MethodPost, "/api/v1/telemetry"},
	} {
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"enabled":true}`)))
		require.Equal(t, http.StatusForbidden, rr.Code, tc.path)
	}
	require.False(t, telemetry.Status(context.Background()).StateExists, "未鉴权请求不得写入 state.json")
}

func TestTelemetryFrontendEventWhitelist(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	s := telemetryServer(false)

	rejected := []string{
		``,
		`not json`,
		`{"event":"cli_command","props":{"command":"quote"}}`,
		`{"event":"app_launch","props":{"startup_ms":1}}`,
		`{"event":"api_request","props":{"route":"GET /api/v1/quote"}}`,
		`{"event":"unknown","props":{}}`,
		`{"event":"page_view","props":{}}`,
		`{"event":"page_view","props":{"page":"SH600036"}}`,
		`{"event":"page_view","props":{"page":"research","code":"SH600036"}}`,
		`{"event":"page_view","props":{"page":"research"},"surface":"cli"}`,
		`{"event":"page_view","props":{"page":"research"},"install_id":"x"}`,
		`{"event":"page_view","props":{"page":"research","render_ms":-1}}`,
		`{"event":"ui_action","props":{"action":"rm -rf"}}`,
		`{"event":"ui_error","props":{"boundary":"panel","message":"boom"}}`,
		`{"event":"ui_error","props":{"boundary":"panel","stack":"at /Users/alice/x.js"}}`,
		`{"event":"ui_error","props":{"boundary":"panel","error_kind":"other"}}`,
		`{"event":"ui_error","props":{"boundary":"/Users/alice"}}`,
		`{"event":"page_view","props":{"page":"research"}}{"event":"page_view"}`,
		`{"event":"page_view","props":{"page":"research","tab":"` + strings.Repeat("a", 5000) + `"}}`,
	}
	for _, body := range rejected {
		rr := serve(s, http.MethodPost, "/api/v1/telemetry", body)
		require.Equal(t, http.StatusBadRequest, rr.Code, body)
	}
	require.Empty(t, queued(t), "非法事件不入队")

	accepted := []string{
		`{"event":"page_view","props":{"page":"research","tab":"company","render_ms":812}}`,
		`{"event":"page_view","props":{"page":"watchlist"}}`,
		`{"event":"ui_action","props":{"action":"export_csv","page":"research","tab":"financials"}}`,
		`{"event":"ui_error","props":{"boundary":"panel","page":"research"}}`,
	}
	for _, body := range accepted {
		rr := serve(s, http.MethodPost, "/api/v1/telemetry", body)
		require.Equal(t, http.StatusNoContent, rr.Code, body)
	}
	events := queued(t)
	require.Len(t, events, len(accepted))
	for _, ev := range events {
		require.Equal(t, telemetry.SurfaceDesktop, ev.Surface)
		require.NotEmpty(t, ev.AppVersion)
		require.NotEmpty(t, ev.OS)
		require.NotEmpty(t, ev.Arch)
	}
	require.Equal(t, telemetry.EventPageView, events[0].Event)
	require.EqualValues(t, 812, events[0].Props["render_ms"])
	require.Equal(t, "company", events[0].Props["tab"])
	require.Equal(t, map[string]any{"boundary": "panel", "page": "research"}, events[3].Props)
}

func disableTelemetry(t *testing.T) {
	t.Helper()
	_, err := telemetry.SetEnabled(context.Background(), false)
	require.NoError(t, err)
}

func TestTelemetryFrontendEventDisabledNotQueued(t *testing.T) {
	isolateTelemetry(t)
	disableTelemetry(t)
	s := telemetryServer(false)
	rr := serve(s, http.MethodPost, "/api/v1/telemetry", `{"event":"page_view","props":{"page":"research"}}`)
	require.Equal(t, http.StatusNoContent, rr.Code)
	require.Equal(t, http.StatusBadRequest, serve(s, http.MethodPost, "/api/v1/telemetry", `{"event":"bad"}`).Code, "关闭时同样校验")
	require.Empty(t, queued(t))
}

func TestTelemetryFrontendEventSameOrigin(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	rec := newTelemetryRecorder(telemetry.SurfaceWeb)
	rec.syncMode = true
	s := &desktopServer{token: "secret", web: true, telemetry: rec}
	post := func(header map[string]string) int {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8686/api/v1/telemetry", strings.NewReader(`{"event":"page_view","props":{"page":"macro"}}`))
		req.AddCookie(&http.Cookie{Name: "sec_token_8686", Value: "secret"})
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rr := httptest.NewRecorder()
		s.publicHandler().ServeHTTP(rr, req)
		return rr.Code
	}
	require.Equal(t, http.StatusForbidden, post(map[string]string{"Origin": "http://evil.example"}))
	require.Equal(t, http.StatusForbidden, post(map[string]string{"Sec-Fetch-Site": "cross-site"}))
	require.Empty(t, queued(t))
	require.Equal(t, http.StatusNoContent, post(map[string]string{"Origin": "http://127.0.0.1:8686", "Sec-Fetch-Site": "same-origin"}))
	events := queued(t)
	require.Len(t, events, 1)
	require.Equal(t, telemetry.SurfaceWeb, events[0].Surface, "sec web 的事件 surface 为 web")
}

func TestTelemetryMiddlewareUsesRoutePattern(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	s := telemetryServer(true)

	// AI 配置名、证券代码只出现在真实路径与查询参数里，队列中只能看到路由模板。
	serve(s, http.MethodPut, "/api/v1/ai/profiles/my-secret-profile", `{"base_url":"x"}`)
	serve(s, http.MethodGet, "/api/v1/company?code=SH60003", "") // 非法代码直接 400，不访问网络
	// 高频轮询与埋点自身接口不记录。
	serve(s, http.MethodGet, "/api/v1/quotes?codes=SH600036", "")
	serve(s, http.MethodGet, "/api/v1/version", "")
	serve(s, http.MethodGet, "/api/v1/telemetry/settings", "")
	serve(s, http.MethodPost, "/api/v1/telemetry", `{"event":"bad"}`)
	// 非 /api/v1/ 的页面请求不记录。
	serve(s, http.MethodGet, "/", "")

	events := queued(t)
	raw, err := json.Marshal(events)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "my-secret-profile")
	require.NotContains(t, string(raw), "SH60003")

	var routes []string
	var codes []string
	for _, ev := range events {
		require.Equal(t, telemetry.EventAPIRequest, ev.Event)
		require.Equal(t, telemetry.SurfaceWeb, ev.Surface)
		routes = append(routes, ev.Props["route"].(string))
		codes = append(codes, fmt.Sprint(ev.Props["status_code"]))
		require.Equal(t, fmt.Sprint(ev.Props["status_code"]) == "200", ev.Props["ok"])
	}
	require.Equal(t, []string{"PUT /api/v1/ai/profiles/{name}", "GET /api/v1/company"}, routes)
	require.Equal(t, "400", codes[1], "非法 A 股代码返回 400，记录为 4xx 大类")
	for _, c := range codes {
		require.Contains(t, []string{"200", "400", "500"}, c, "状态码只记录大类")
	}
}

func TestTelemetryMiddlewareDisabledRecordsNothing(t *testing.T) {
	isolateTelemetry(t)
	disableTelemetry(t)
	s := telemetryServer(false)
	serve(s, http.MethodGet, "/api/v1/company?code=bad", "")
	require.Empty(t, queued(t))
}

func TestTelemetryDefaultOnThenSettingsOff(t *testing.T) {
	isolateTelemetry(t)
	s := telemetryServer(false)

	// 新用户首次请求：默认开启，记录事件并原子初始化 state.json。
	serve(s, http.MethodGet, "/api/v1/company?code=bad", "")
	require.Len(t, queued(t), 1)
	st := telemetry.Status(context.Background())
	require.True(t, st.Enabled)
	require.True(t, st.StateExists)
	require.NotEmpty(t, st.InstallID)

	// 设置页点击关闭：立即持久化 enabled=false，之后不再记录。
	rr := serve(s, http.MethodPut, "/api/v1/telemetry/settings", `{"enabled":false}`)
	require.Equal(t, http.StatusOK, rr.Code)
	var got telemetrySettings
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.False(t, got.Enabled)
	require.False(t, got.ConfigEnabled)
	require.True(t, got.StateExists)
	serve(s, http.MethodGet, "/api/v1/company?code=bad", "")
	require.Len(t, queued(t), 1, "关闭后不再新增事件")
	require.False(t, telemetry.Enabled(context.Background()))
}

func TestStatusRecorderKeepsFlusher(t *testing.T) {
	rr := httptest.NewRecorder()
	rec := &statusRecorder{ResponseWriter: rr}
	require.NoError(t, http.NewResponseController(rec).Flush())
	require.Equal(t, http.StatusOK, rec.status)
	require.True(t, rr.Flushed)
}

func TestRecordLaunchSurfaceAndMode(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	for _, web := range []bool{false, true} {
		srv := New(Options{Web: web})
		srv.s.telemetry.syncMode = true
		srv.RecordLaunch(1234 * time.Millisecond)
	}
	events := queued(t)
	require.Len(t, events, 2)
	require.Equal(t, telemetry.EventAppLaunch, events[0].Event)
	require.Equal(t, telemetry.SurfaceDesktop, events[0].Surface)
	require.Equal(t, "desktop", events[0].Props["mode"])
	require.EqualValues(t, 1234, events[0].Props["startup_ms"])
	require.Equal(t, telemetry.SurfaceWeb, events[1].Surface)
	require.Equal(t, "web", events[1].Props["mode"])
}

func TestTelemetryRecorderAsyncDrainOnFlush(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	srv := New(Options{})
	rec := srv.s.telemetry
	// 未启动后台 goroutine 时直接放入待写队列，模拟退出时还有未写入的事件。
	rec.start.Do(func() {})
	rec.enqueue(telemetry.Event{Event: telemetry.EventPageView, Props: map[string]any{"page": "fx"}})
	require.Empty(t, queued(t))
	start := time.Now()
	srv.FlushTelemetry(TelemetryExitFlushTimeout)
	require.Less(t, time.Since(start), 2*time.Second)
	events := queued(t)
	require.Len(t, events, 1, "本地开发构建不上报，事件留在队列")
	require.Equal(t, "fx", events[0].Props["page"])
}

func TestTelemetryRecorderPendingBounded(t *testing.T) {
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.start.Do(func() {})
	for range telemetryPendingLimit + 50 {
		rec.enqueue(telemetry.Event{Event: telemetry.EventPageView})
	}
	require.Len(t, rec.pending, telemetryPendingLimit)
}

func TestTelemetryMiddlewareCanceledRequest(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	s := telemetryServer(false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?key=招商", nil).WithContext(ctx)
	s.Handler().ServeHTTP(httptest.NewRecorder(), req)

	events := queued(t)
	require.Len(t, events, 1)
	require.Equal(t, "GET /api/v1/search", events[0].Props["route"])
	require.Equal(t, false, events[0].Props["ok"], "客户端取消不能记成成功")
	require.Equal(t, telemetry.ErrorCanceled, events[0].Props["error_kind"])
	require.NotContains(t, events[0].Props, "status_code", "没有写响应时不填状态码")
}

func TestTelemetryMiddlewarePanicRecordedAs500(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	s := telemetryServer(false)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/bond", func(http.ResponseWriter, *http.Request) { panic("boom") })
	rr := httptest.NewRecorder()
	s.withRecover(s.withTelemetry(mux)).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/bond", nil))
	require.Equal(t, http.StatusInternalServerError, rr.Code, "panic 仍交给 withRecover")

	events := queued(t)
	require.Len(t, events, 1)
	require.Equal(t, "GET /api/v1/bond", events[0].Props["route"])
	require.Equal(t, "500", fmt.Sprint(events[0].Props["status_code"]))
	require.Equal(t, false, events[0].Props["ok"])
}

func TestTelemetryMiddlewareSkipsAuthRejected(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.syncMode = true
	s := &desktopServer{token: "secret", telemetry: rec}
	for range 3 {
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/company?code=SH60003", nil))
		require.Equal(t, http.StatusForbidden, rr.Code)
	}
	require.Empty(t, queued(t), "鉴权失败的请求不入队")
}

func TestTelemetrySettingsWritesRequireSameOrigin(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	before := telemetry.Status(context.Background()).InstallID
	s := &desktopServer{token: "secret", telemetry: newTelemetryRecorder(telemetry.SurfaceWeb)}
	send := func(method, path, body string, header map[string]string) int {
		req := httptest.NewRequest(method, "http://127.0.0.1:8686"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "sec_token_8686", Value: "secret"})
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rr := httptest.NewRecorder()
		s.publicHandler().ServeHTTP(rr, req)
		return rr.Code
	}
	crossPort := map[string]string{"Origin": "http://127.0.0.1:3000", "Sec-Fetch-Site": "same-site"}
	require.Equal(t, http.StatusForbidden, send(http.MethodPost, "/api/v1/telemetry/reset-id", "", crossPort))
	require.Equal(t, http.StatusForbidden, send(http.MethodPut, "/api/v1/telemetry/settings", `{"enabled":false}`, crossPort))
	st := telemetry.Status(context.Background())
	require.Equal(t, before, st.InstallID, "跨端口请求不能重置安装标识")
	require.True(t, st.ConfigEnabled)

	same := map[string]string{"Origin": "http://127.0.0.1:8686", "Sec-Fetch-Site": "same-origin"}
	require.Equal(t, http.StatusOK, send(http.MethodPost, "/api/v1/telemetry/reset-id", "", same))
	require.NotEqual(t, before, telemetry.Status(context.Background()).InstallID)
	require.Equal(t, http.StatusOK, send(http.MethodGet, "/api/v1/telemetry/settings", "", nil), "读取不需要 Origin")
}

func TestTelemetryFlushWaitsForInFlightBatch(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.batchDelay = time.Millisecond
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	rec.store = func() (*telemetry.Store, error) {
		once.Do(func() { close(entered); <-release })
		return telemetry.DefaultStore()
	}
	rec.enqueue(telemetry.Event{Event: telemetry.EventPageView, Props: map[string]any{"page": "fx"}})
	<-entered // 后台已取走这一批，正在写入
	go func() { time.Sleep(50 * time.Millisecond); close(release) }()
	rec.flushNow(TelemetryExitFlushTimeout)
	events := queued(t)
	require.Len(t, events, 1, "退出冲刷等后台这一批写完")
}

func TestTelemetryMiddlewareCanceledAfter5xx(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	s := telemetryServer(false)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/company", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusBadGateway, "公司资料获取失败，请稍后重试")
	})
	mux.HandleFunc("GET /api/v1/bond", func(http.ResponseWriter, *http.Request) { panic("boom") })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := s.withRecover(s.withTelemetry(mux))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/company", nil).WithContext(ctx))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/bond", nil).WithContext(ctx))

	events := queued(t)
	require.Len(t, events, 2)
	require.Equal(t, telemetry.ErrorCanceled, events[0].Props["error_kind"], "取消后写的 502 记为 canceled")
	require.NotContains(t, events[0].Props, "status_code")
	require.Equal(t, "500", fmt.Sprint(events[1].Props["status_code"]), "panic 始终记 500")
}

// countingStore 统计 store() 调用次数（每批写入调用一次），并屏蔽后台上报以免计入。
func countingStore(rec *telemetryRecorder) *atomic.Int32 {
	rec.flushing.Store(true)
	var n atomic.Int32
	rec.store = func() (*telemetry.Store, error) {
		n.Add(1)
		return telemetry.DefaultStore()
	}
	return &n
}

func TestTelemetryRecorderBatchesWithinDelay(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.batchDelay = 200 * time.Millisecond
	writes := countingStore(rec)
	for i := range 5 {
		rec.enqueue(telemetry.Event{Event: telemetry.EventUIAction, Props: map[string]any{"action": "export_csv", "duration_ms": i}})
	}
	require.Eventually(t, func() bool { return len(queued(t)) == 5 }, 5*time.Second, 20*time.Millisecond)
	require.EqualValues(t, 1, writes.Load(), "时间窗口内的事件合并为一次写入")
	events := queued(t)
	for i, ev := range events {
		require.EqualValues(t, i, ev.Props["duration_ms"], "保持入队顺序")
		require.Equal(t, telemetry.SurfaceDesktop, ev.Surface)
	}
}

func TestTelemetryRecorderBatchSizeTriggersWrite(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.batchDelay = time.Hour // 只能靠条数阈值触发
	writes := countingStore(rec)
	for range telemetryBatchSize {
		rec.enqueue(telemetry.Event{Event: telemetry.EventPageView, Props: map[string]any{"page": "fx"}})
	}
	require.Eventually(t, func() bool { return len(queued(t)) == telemetryBatchSize }, 5*time.Second, 20*time.Millisecond)
	require.EqualValues(t, 1, writes.Load())
}

func TestTelemetryRecorderExitFlushWritesPendingBatch(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	srv := New(Options{})
	rec := srv.s.telemetry
	rec.batchDelay = time.Hour // 后台还在攒批，模拟关闭时事件尚未落盘
	writes := countingStore(rec)
	for i := range 10 {
		rec.enqueue(telemetry.Event{Event: telemetry.EventUIAction, Props: map[string]any{"action": "export_csv", "duration_ms": i}})
	}
	require.Empty(t, queued(t))
	srv.FlushTelemetry(TelemetryExitFlushTimeout)
	events := queued(t)
	require.Len(t, events, 10, "关闭时把已入队事件写完")
	require.EqualValues(t, 9, events[9].Props["duration_ms"])
	require.GreaterOrEqual(t, writes.Load(), int32(1))
}

func TestTelemetryRecorderKeepsEnqueueTimestamp(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.start.Do(func() {})
	// 写入时刻比入队晚 1 小时：若写入路径用写入时刻覆盖，断言会失败。
	rec.store = func() (*telemetry.Store, error) {
		store, err := telemetry.DefaultStore()
		if err != nil {
			return nil, err
		}
		store.Now = func() time.Time { return time.Now().Add(time.Hour) }
		return store, nil
	}
	rec.enqueue(telemetry.Event{Event: telemetry.EventPageView, Props: map[string]any{"page": "fx"}})
	rec.mu.Lock()
	ts := rec.pending[0].Timestamp
	rec.mu.Unlock()
	require.NotEmpty(t, ts, "入队时记下发生时间")
	rec.flushNow(TelemetryExitFlushTimeout)
	events := queued(t)
	require.Len(t, events, 1)
	require.Equal(t, ts, events[0].Timestamp)
}

// pendingServer 返回不启动后台写入的测试服务，事件停留在内存待写队列，模拟攒批窗口内的状态。
func pendingServer() *desktopServer {
	s := telemetryServer(false)
	s.telemetry.syncMode = false
	s.telemetry.start.Do(func() {})
	return s
}

func TestTelemetryResetIDDiscardsPendingEvents(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	s := pendingServer()
	s.telemetry.enqueue(telemetry.Event{Event: telemetry.EventPageView, Props: map[string]any{"page": "fx"}})
	require.Equal(t, 1, s.telemetry.pendingLen())

	require.Equal(t, http.StatusOK, serve(s, http.MethodPost, "/api/v1/telemetry/reset-id", "").Code)
	require.Zero(t, s.telemetry.pendingLen(), "重置前攒下的事件不能以新标识落盘")
	s.telemetry.flushNow(TelemetryExitFlushTimeout)
	require.Empty(t, queued(t))
}

func TestTelemetryDisableDiscardsPendingEvents(t *testing.T) {
	isolateTelemetry(t)
	enableTelemetry(t)
	s := pendingServer()
	s.telemetry.enqueue(telemetry.Event{Event: telemetry.EventPageView, Props: map[string]any{"page": "fx"}})

	require.Equal(t, http.StatusOK, serve(s, http.MethodPut, "/api/v1/telemetry/settings", `{"enabled":false}`).Code)
	require.Zero(t, s.telemetry.pendingLen())
	// 很快再开启：关闭前的事件不会被写入。
	require.Equal(t, http.StatusOK, serve(s, http.MethodPut, "/api/v1/telemetry/settings", `{"enabled":true}`).Code)
	s.telemetry.flushNow(TelemetryExitFlushTimeout)
	require.Empty(t, queued(t))

	// 开启不丢弃待写事件。
	s.telemetry.enqueue(telemetry.Event{Event: telemetry.EventPageView, Props: map[string]any{"page": "fx"}})
	require.Equal(t, http.StatusOK, serve(s, http.MethodPut, "/api/v1/telemetry/settings", `{"enabled":true}`).Code)
	require.Equal(t, 1, s.telemetry.pendingLen())
}

func TestTelemetryDiscardPendingKeepsEventsOnFailure(t *testing.T) {
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.start.Do(func() {})
	rec.enqueue(telemetry.Event{Event: telemetry.EventPageView})
	err := rec.discardPending(func() error { return fmt.Errorf("boom") })
	require.Error(t, err)
	require.Equal(t, 1, rec.pendingLen(), "重置失败时保留待写事件")
}

func TestTelemetryRecorderNoStaleBatchSignals(t *testing.T) {
	rec := newTelemetryRecorder(telemetry.SurfaceDesktop)
	rec.start.Do(func() {})
	for range telemetryBatchSize + 5 {
		rec.enqueue(telemetry.Event{Event: telemetry.EventPageView})
	}
	require.Len(t, rec.wake, 1, "只在批次首条时唤醒")
	require.Len(t, rec.full, 1, "只在刚满阈值时通知")
}
