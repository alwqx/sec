package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alwqx/sec/telemetry"
)

// 工作台埋点（设计见 docs/telemetry.md）：
//   - 设置接口读写共享的 ~/.sec/telemetry/state.json，与 sec config telemetry 实时同步；
//   - POST /api/v1/telemetry 只接收前端的 page_view / ui_action / ui_error 白名单事件；
//   - HTTP 中间件按 r.Pattern 路由模板记录 /api/v1/* 耗时，绝不读取 r.URL.Path 与查询参数；
//   - 事件经有界内存队列由后台 goroutine 攒批（按条数或短时间窗口）后一次写入本地队列，
//     不阻塞接口响应，失败一律静默；退出前 flushNow 把剩余事件写完。

const (
	// telemetryFlushInterval 是工作台后端定时检查上报的间隔。
	telemetryFlushInterval = 10 * time.Minute
	// telemetryFlushTimeout 限制后台单次上报的总时长。
	telemetryFlushTimeout = 30 * time.Second
	// TelemetryExitFlushTimeout 是退出或更新重启前冲刷队列的最长等待时间。
	TelemetryExitFlushTimeout = 1500 * time.Millisecond
	// telemetryPendingLimit 是内存待写事件上限，超出时丢弃新事件，避免异常流量占用内存。
	telemetryPendingLimit = 256
	// telemetryBatchSize 是攒批写入的条数阈值，待写事件达到后立即落盘。
	telemetryBatchSize = 32
	// telemetryBatchDelay 是攒批写入的最长等待时间，首条事件到达后最多等这么久再落盘。
	telemetryBatchDelay = 2 * time.Second
	// telemetryBodyLimit 是前端埋点请求体上限。
	telemetryBodyLimit = 4 << 10
)

// telemetrySkipRoutes 是不记录 api_request 的高频轮询与埋点自身端点。
var telemetrySkipRoutes = map[string]bool{
	"GET /api/v1/quotes":              true,
	"GET /api/v1/version":             true,
	"GET /api/v1/telemetry/settings":  true,
	"PUT /api/v1/telemetry/settings":  true,
	"POST /api/v1/telemetry/reset-id": true,
	"POST /api/v1/telemetry":          true,
}

// telemetryRecorder 把事件交给后台 goroutine 写入本地队列，并在需要时触发进程内上报。
type telemetryRecorder struct {
	surface  telemetry.Surface
	store    func() (*telemetry.Store, error)
	syncMode bool // 测试使用：同步写入，不触发上报

	batchDelay time.Duration // 攒批最长等待时间，零值使用 telemetryBatchDelay；测试可调小

	mu      sync.Mutex
	pending []telemetry.Event
	writeMu sync.Mutex // 覆盖「取批次 + 写入」，退出冲刷据此等待后台正在写的一批完成
	wake    chan struct{}
	full    chan struct{} // 待写事件达到 telemetryBatchSize 时通知后台立即落盘
	start   sync.Once

	flushing atomic.Bool
}

func newTelemetryRecorder(surface telemetry.Surface) *telemetryRecorder {
	return &telemetryRecorder{
		surface: surface,
		store:   telemetry.DefaultStore,
		wake:    make(chan struct{}, 1),
		full:    make(chan struct{}, 1),
	}
}

// enqueue 记录一条事件；surface 由后端按运行模式填充，调用方不能指定。
func (t *telemetryRecorder) enqueue(ev telemetry.Event) {
	if t == nil {
		return
	}
	ev.Surface = t.surface
	// 攒批后才落盘，入队时就记下发生时间，避免整批共用写入时刻。
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	if t.syncMode {
		t.write(context.Background(), []telemetry.Event{ev})
		return
	}
	t.start.Do(func() { go t.loop() })
	t.mu.Lock()
	if len(t.pending) >= telemetryPendingLimit {
		t.mu.Unlock()
		return
	}
	t.pending = append(t.pending, ev)
	n := len(t.pending)
	t.mu.Unlock()
	// 只在批次开始与刚满阈值时通知，避免残留信号让下一批空等或提前落盘。
	switch n {
	case 1:
		notify(t.wake)
	case telemetryBatchSize:
		notify(t.full)
	}
}

func (t *telemetryRecorder) pendingLen() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.pending)
}

// discardPending 在持有 writeMu 时执行 fn（等后台正在写的一批先落盘），fn 成功后丢弃内存中的待写事件。
// 用于重置安装标识与关闭统计：fn 清掉磁盘队列后，重置前/关闭前攒下的事件也不能再落盘；fn 失败时保留事件。
func (t *telemetryRecorder) discardPending(fn func() error) error {
	if t == nil {
		return fn()
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if err := fn(); err != nil {
		return err
	}
	t.mu.Lock()
	t.pending = nil
	t.mu.Unlock()
	return nil
}

func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// loop 收到首条事件后等待攒批：达到 telemetryBatchSize 条或等满 batchDelay 后整批写入一次。
func (t *telemetryRecorder) loop() {
	delay := t.batchDelay
	if delay <= 0 {
		delay = telemetryBatchDelay
	}
	for range t.wake {
		// 清掉上一批遗留的满批信号，再按当前条数决定是否需要等待。
		select {
		case <-t.full:
		default:
		}
		switch n := t.pendingLen(); {
		case n == 0:
			continue // 这一批已被退出冲刷或重置取走
		case n < telemetryBatchSize:
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-t.full:
			}
			timer.Stop()
		}
		if t.drain(context.Background()) > 0 {
			t.triggerFlush()
		}
	}
}

// drain 把所有待写事件作为一批同步写入，返回取出的条数。
func (t *telemetryRecorder) drain(ctx context.Context) int {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	t.mu.Lock()
	batch := t.pending
	t.pending = nil
	t.mu.Unlock()
	if len(batch) > 0 && ctx.Err() == nil {
		t.write(ctx, batch)
	}
	return len(batch)
}

// write 一次加锁、一次读写把整批事件追加到本地队列。
func (t *telemetryRecorder) write(ctx context.Context, batch []telemetry.Event) {
	store, err := t.store()
	if err != nil {
		return
	}
	_, _ = store.RecordBatch(ctx, batch)
}

// triggerFlush 按阈值/间隔在后台上报，同一时刻最多一个，不阻塞调用方。
func (t *telemetryRecorder) triggerFlush() {
	if t.syncMode || !t.flushing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer t.flushing.Store(false)
		store, err := t.store()
		if err != nil || !store.FlushDue(context.Background()) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), telemetryFlushTimeout)
		defer cancel()
		_, _ = store.Flush(ctx)
	}()
}

// flushNow 先写入内存中的待写事件，再在 timeout 内执行一次上报（构建门控、开关关闭时直接跳过）。
func (t *telemetryRecorder) flushNow(timeout time.Duration) {
	if t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// 等待后台正在写的一批与剩余待写事件写完，最多等到超时。
	drained := make(chan struct{})
	go func() { t.drain(ctx); close(drained) }()
	select {
	case <-drained:
	case <-ctx.Done():
		return
	}
	if t.syncMode {
		return
	}
	store, err := t.store()
	if err != nil || ctx.Err() != nil {
		return
	}
	_, _ = store.Flush(ctx)
}

// RecordLaunch 记录一次 app_launch：startup 为进程启动到工作台服务就绪的耗时。
func (s *Server) RecordLaunch(startup time.Duration) {
	mode := "desktop"
	if s.s.web {
		mode = "web"
	}
	s.s.telemetry.enqueue(telemetry.Event{
		Event: telemetry.EventAppLaunch,
		Props: map[string]any{"mode": mode, "startup_ms": max(startup.Milliseconds(), 0)},
	})
}

// RunTelemetry 在 ctx 结束前每 10 分钟检查一次是否需要上报，供 Desktop 与 sec web 在后台运行。
func (s *Server) RunTelemetry(ctx context.Context) {
	ticker := time.NewTicker(telemetryFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.s.telemetry.triggerFlush()
		}
	}
}

// FlushTelemetry 在退出或更新重启前冲刷埋点，最多等待 timeout，不会卡住关闭流程。
func (s *Server) FlushTelemetry(timeout time.Duration) {
	s.s.telemetry.flushNow(timeout)
}

// statusRecorder 记录响应状态码，并通过 Unwrap 保留 Flush 等能力（AI 流式回答依赖 http.ResponseController）。
type statusRecorder struct {
	http.ResponseWriter
	status int
	skip   bool // 鉴权拒绝的请求不记录，避免本机无 token 的进程用无效请求挤掉真实数据
}

// skipTelemetry 标记当前请求不记录 api_request。
func skipTelemetry(w http.ResponseWriter) {
	if rec, ok := w.(*statusRecorder); ok {
		rec.skip = true
	}
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Flush() {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// withTelemetry 记录 /api/v1/* 接口耗时与状态码大类。路由只取 ServeMux 匹配后的 r.Pattern
// （如 PUT /api/v1/ai/profiles/{name}），绝不读取 r.URL.Path 或查询参数，避免泄露证券代码、搜索词与 AI 配置名。
func (s *desktopServer) withTelemetry(next http.Handler) http.Handler {
	if s.telemetry == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			// handler panic 时按 500 记录，再继续向上交给 withRecover。
			if p := recover(); p != nil {
				s.recordAPIRequest(r, rec, start, http.StatusInternalServerError, true)
				panic(p)
			}
		}()
		next.ServeHTTP(rec, r)
		s.recordAPIRequest(r, rec, start, rec.status, false)
	})
}

// recordAPIRequest 记录一次接口请求。客户端已取消且 handler 没写响应或写了 5xx（取消导致的上游失败）时，
// 记为 canceled（不填状态码）；panic 始终按 500 记录。status 为 0 且未取消时按 200 处理。
func (s *desktopServer) recordAPIRequest(r *http.Request, rec *statusRecorder, start time.Time, status int, panicked bool) {
	route := r.Pattern
	if rec.skip || !strings.Contains(route, " /api/v1/") || telemetrySkipRoutes[route] {
		return
	}
	props := map[string]any{
		"route":       route,
		"duration_ms": time.Since(start).Milliseconds(),
	}
	switch {
	case !panicked && r.Context().Err() != nil && (status == 0 || status >= 500):
		props["ok"] = false
		props["error_kind"] = telemetry.ErrorCanceled
	default:
		if status == 0 {
			status = http.StatusOK
		}
		props["status_code"] = status / 100 * 100
		props["ok"] = status < 400
	}
	s.telemetry.enqueue(telemetry.Event{Event: telemetry.EventAPIRequest, Props: props})
}

// telemetrySettings 是设置页读取的埋点状态，不含本地文件路径。
// 采集默认开启（Opt-out）：StateExists=false 表示尚未生成 state.json，此时按默认开启展示。
type telemetrySettings struct {
	Enabled        bool   `json:"enabled"`
	ConfigEnabled  bool   `json:"config_enabled"`
	StateExists    bool   `json:"state_exists"`
	DisabledByEnv  string `json:"disabled_by_env,omitempty"`
	DisabledReason string `json:"disabled_reason,omitempty"`
	InstallID      string `json:"install_id"`
	QueueCount     int    `json:"queue_count"`
	StateError     string `json:"state_error,omitempty"`
}

func (s *desktopServer) telemetryStore(w http.ResponseWriter) *telemetry.Store {
	store, err := telemetry.DefaultStore()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法定位使用统计目录")
		return nil
	}
	return store
}

func writeTelemetrySettings(w http.ResponseWriter, r *http.Request, store *telemetry.Store) {
	info := store.Status(r.Context())
	writeJSON(w, telemetrySettings{
		Enabled: info.Enabled, ConfigEnabled: info.ConfigEnabled, StateExists: info.StateExists, DisabledByEnv: info.DisabledByEnv,
		DisabledReason: info.DisabledReason, InstallID: info.InstallID, QueueCount: info.QueueCount, StateError: info.StateError,
	})
}

// handleTelemetrySettings 读取当前使用统计状态。
func (s *desktopServer) handleTelemetrySettings(w http.ResponseWriter, r *http.Request) {
	if store := s.telemetryStore(w); store != nil {
		writeTelemetrySettings(w, r, store)
	}
}

// handleTelemetrySetEnabled 开启或关闭使用统计，写入 ~/.sec/telemetry/state.json。
func (s *desktopServer) handleTelemetrySetEnabled(w http.ResponseWriter, r *http.Request) {
	if !s.checkTelemetryOrigin(w, r) {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeStrict(r, &body); err != nil || body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "请求格式错误：需要 {\"enabled\": true|false}")
		return
	}
	store := s.telemetryStore(w)
	if store == nil {
		return
	}
	setEnabled := func() error { _, err := store.SetEnabled(r.Context(), *body.Enabled); return err }
	var err error
	if *body.Enabled {
		err = setEnabled()
	} else {
		// 关闭时一并丢弃内存中尚未落盘的事件，避免关闭后很快再开启时把关闭前的事件写入队列。
		err = s.telemetry.discardPending(setEnabled)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "保存使用统计开关失败", "error", err)
		writeError(w, http.StatusInternalServerError, "保存使用统计开关失败，请稍后重试")
		return
	}
	writeTelemetrySettings(w, r, store)
}

// handleTelemetryResetID 重置随机安装标识，同时清空旧标识下未发送的队列。
func (s *desktopServer) handleTelemetryResetID(w http.ResponseWriter, r *http.Request) {
	if !s.checkTelemetryOrigin(w, r) {
		return
	}
	store := s.telemetryStore(w)
	if store == nil {
		return
	}
	// 重置成功后丢弃内存中尚未落盘的事件，避免旧标识下的事件随后以新 install_id 上报。
	err := s.telemetry.discardPending(func() error { _, err := store.ResetInstallID(r.Context()); return err })
	if err != nil {
		slog.ErrorContext(r.Context(), "重置安装标识失败", "error", err)
		writeError(w, http.StatusInternalServerError, "重置安装标识失败，请稍后重试")
		return
	}
	writeTelemetrySettings(w, r, store)
}

// frontendEventProps 是前端可上报的事件与属性白名单，是 telemetry 包白名单的子集。
// ui_error 只接收错误边界名，message、stack 等任何其他字段都会被拒绝。
var frontendEventProps = map[telemetry.EventName]map[string]bool{
	telemetry.EventPageView: {"page": true, "tab": true, "market": true, "render_ms": true},
	telemetry.EventUIAction: {"action": true, "page": true, "tab": true, "market": true, "duration_ms": true, "ok": true},
	telemetry.EventUIError:  {"boundary": true, "page": true, "tab": true},
}

// frontendRequiredProp 是每类前端事件必须携带的属性。
var frontendRequiredProp = map[telemetry.EventName]string{
	telemetry.EventPageView: "page",
	telemetry.EventUIAction: "action",
	telemetry.EventUIError:  "boundary",
}

var errInvalidFrontendEvent = errors.New("埋点事件不在白名单内")

// parseFrontendEvent 严格解析前端事件：只允许 event 与 props 两个顶层字段，属性按事件白名单与 telemetry 包规则双重校验。
func parseFrontendEvent(data []byte) (telemetry.Event, error) {
	var body struct {
		Event telemetry.EventName `json:"event"`
		Props map[string]any      `json:"props"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return telemetry.Event{}, errInvalidFrontendEvent
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return telemetry.Event{}, errInvalidFrontendEvent
	}
	allowed, ok := frontendEventProps[body.Event]
	if !ok {
		return telemetry.Event{}, errInvalidFrontendEvent
	}
	if _, ok := body.Props[frontendRequiredProp[body.Event]]; !ok {
		return telemetry.Event{}, errInvalidFrontendEvent
	}
	for k := range body.Props {
		if !allowed[k] {
			return telemetry.Event{}, errInvalidFrontendEvent
		}
	}
	// surface 仅用于通过校验，入队时由后端按运行模式覆盖。
	ev, err := telemetry.ValidateEvent(telemetry.Event{Event: body.Event, Surface: telemetry.SurfaceWeb, Props: body.Props})
	if err != nil {
		return telemetry.Event{}, errInvalidFrontendEvent
	}
	// 只保留经过校验的事件名与属性，event_id、timestamp 等在写入队列时重新生成。
	return telemetry.Event{Event: ev.Event, Props: ev.Props}, nil
}

// sameOrigin 校验请求来自工作台页面本身：带 Origin 时必须与 Host 一致，带 Sec-Fetch-Site 时必须是 same-origin。
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		return origin == "http://"+r.Host || origin == "https://"+r.Host
	}
	return true
}

// checkTelemetryOrigin 校验修改类埋点接口来自工作台页面本身（dev 模式除外），不通过时写入 403。
// SameSite=Strict 的 cookie 不区分端口，本机其他端口的页面仍会带上 cookie，所以需要单独校验。
func (s *desktopServer) checkTelemetryOrigin(w http.ResponseWriter, r *http.Request) bool {
	if s.dev || sameOrigin(r) {
		return true
	}
	writeError(w, http.StatusForbidden, "访问验证失败，请刷新页面或重新打开应用")
	return false
}

// handleTelemetryEvent 接收前端埋点事件。未开启统计时校验通过也不入队。
func (s *desktopServer) handleTelemetryEvent(w http.ResponseWriter, r *http.Request) {
	if !s.checkTelemetryOrigin(w, r) {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, telemetryBodyLimit))
	if err != nil {
		writeError(w, http.StatusBadRequest, "埋点请求过大")
		return
	}
	ev, err := parseFrontendEvent(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.telemetry.enqueue(ev)
	w.WriteHeader(http.StatusNoContent)
}

// decodeStrict 解析 JSON 请求体，拒绝未知字段与多余内容。
func decodeStrict(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, telemetryBodyLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("请求体包含多余内容")
	}
	return nil
}
