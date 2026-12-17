package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/utils"
	"github.com/gofrs/flock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func isolateTelemetryEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("SEC_TELEMETRY", "")
	t.Setenv("CI", "")
	return home
}

func newTestStore(t *testing.T, now time.Time) *Store {
	t.Helper()
	s := NewStore(filepath.Join(t.TempDir(), "telemetry"))
	s.Getenv = func(string) string { return "" }
	s.Now = func() time.Time { return now }
	return s
}

func TestStateFailClosed(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("missing state file defaults to enabled without creating directory", func(t *testing.T) {
		s := newTestStore(t, now)
		require.True(t, s.Enabled(ctx))
		st := s.Status(ctx)
		require.True(t, st.Enabled)
		require.True(t, st.ConfigEnabled)
		require.False(t, st.StateExists)
		require.Empty(t, st.DisabledReason)
		require.Empty(t, st.InstallID)
		require.Equal(t, 0, st.QueueCount)
		_, err := os.Stat(s.Dir)
		require.True(t, os.IsNotExist(err), "只读检查不应创建 ~/.sec/telemetry 目录")
	})

	validUUID, err := newUUIDv4()
	require.NoError(t, err)

	invalidPayloads := map[string]string{
		"empty":                  "",
		"corrupt_json":           `{"enabled": true`,
		"json_null":              `null`,
		"json_array":             `[]`,
		"trailing_garbage":       fmt.Sprintf(`{"enabled":true,"install_id":%q,"updated_at":"2026-06-01T00:00:00Z"}{}`, validUUID),
		"wrong_enabled_type_str": fmt.Sprintf(`{"enabled":"true","install_id":%q,"updated_at":"2026-06-01T00:00:00Z"}`, validUUID),
		"wrong_enabled_type_int": fmt.Sprintf(`{"enabled":1,"install_id":%q,"updated_at":"2026-06-01T00:00:00Z"}`, validUUID),
		"unknown_field":          fmt.Sprintf(`{"enabled":true,"install_id":%q,"updated_at":"2026-06-01T00:00:00Z","unexpected":true}`, validUUID),
		"case_variant_key":       fmt.Sprintf(`{"enabled":false,"ENABLED":true,"install_id":%q,"updated_at":"2026-06-01T00:00:00Z"}`, validUUID),
		"duplicate_key":          fmt.Sprintf(`{"enabled":false,"enabled":true,"install_id":%q,"updated_at":"2026-06-01T00:00:00Z"}`, validUUID),
		"invalid_install_id":     `{"enabled":true,"install_id":"not-a-uuid","updated_at":"2026-06-01T00:00:00Z"}`,
		"missing_install_id":     `{"enabled":true,"install_id":"","updated_at":"2026-06-01T00:00:00Z"}`,
		"invalid_updated_at":     fmt.Sprintf(`{"enabled":true,"install_id":%q,"updated_at":"2026-99-99"}`, validUUID),
	}

	for name, body := range invalidPayloads {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t, now)
			require.NoError(t, os.MkdirAll(s.Dir, 0700))
			require.NoError(t, os.WriteFile(s.StatePath(), []byte(body), 0600))
			require.False(t, s.Enabled(ctx))

			st := s.Status(ctx)
			require.False(t, st.Enabled)
			require.False(t, st.ConfigEnabled)
			require.Equal(t, ReasonStateError, st.DisabledReason)
			require.NotEmpty(t, st.StateError)
		})
	}

	t.Run("lock timeout fails closed", func(t *testing.T) {
		s := newTestStore(t, now)
		s.ReadLockTimeout = 80 * time.Millisecond
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)
		require.True(t, s.Enabled(ctx))

		lock := flock.New(s.StatePath() + ".lock")
		locked, err := lock.TryLock()
		require.NoError(t, err)
		require.True(t, locked)
		defer func() {
			_ = lock.Unlock()
			_ = lock.Close()
		}()

		require.False(t, s.Enabled(ctx), "加锁超时必须按 Fail-Closed 返回 false")
		st := s.Status(ctx)
		require.False(t, st.Enabled)
		require.False(t, st.ConfigEnabled)
		require.Equal(t, ReasonStateError, st.DisabledReason)
		require.Contains(t, st.StateError, "加锁超时")
	})

	t.Run("reset-id on missing state keeps default enabled", func(t *testing.T) {
		s := newTestStore(t, now)
		st, err := s.ResetInstallID(ctx)
		require.NoError(t, err)
		require.True(t, st.Enabled)
		require.True(t, isValidUUIDv4(st.InstallID))
		require.True(t, s.Enabled(ctx))
		require.True(t, s.Status(ctx).StateExists)
	})

	t.Run("reset-id on corrupt state keeps enabled false", func(t *testing.T) {
		s := newTestStore(t, now)
		require.NoError(t, os.MkdirAll(s.Dir, 0700))
		require.NoError(t, os.WriteFile(s.StatePath(), []byte("{broken"), 0600))

		st, err := s.ResetInstallID(ctx)
		require.NoError(t, err)
		require.False(t, st.Enabled)
		require.True(t, isValidUUIDv4(st.InstallID))
		require.False(t, s.Enabled(ctx))
	})

	t.Run("SetEnabled recovers from corrupt state file", func(t *testing.T) {
		s := newTestStore(t, now)
		require.NoError(t, os.MkdirAll(s.Dir, 0700))
		require.NoError(t, os.WriteFile(s.StatePath(), []byte(`{"enabled":"broken"}`), 0600))
		require.False(t, s.Enabled(ctx))

		st, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)
		require.True(t, st.Enabled)
		require.True(t, isValidUUIDv4(st.InstallID))
		require.True(t, s.Enabled(ctx))
	})

	t.Run("reset-id preserves enabled true and changes id", func(t *testing.T) {
		s := newTestStore(t, now)
		first, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)
		require.True(t, isValidUUIDv4(first.InstallID))

		second, err := s.ResetInstallID(ctx)
		require.NoError(t, err)
		require.True(t, second.Enabled)
		require.True(t, isValidUUIDv4(second.InstallID))
		require.NotEqual(t, first.InstallID, second.InstallID)
	})
}

func TestEnvOverridePriority(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		configEnabled  bool
		env            map[string]string
		wantEnabled    bool
		wantEnv        string
		wantReason     string
		wantCfgEnabled bool
	}{
		{
			name:           "enabled in state and no env override",
			configEnabled:  true,
			env:            map[string]string{},
			wantEnabled:    true,
			wantCfgEnabled: true,
		},
		{
			name:           "DO_NOT_TRACK=1 overrides enabled state",
			configEnabled:  true,
			env:            map[string]string{"DO_NOT_TRACK": "1"},
			wantEnabled:    false,
			wantEnv:        EnvDoNotTrack,
			wantReason:     ReasonEnvDoNotTrack,
			wantCfgEnabled: true,
		},
		{
			name:           "DO_NOT_TRACK=yes disables per standard",
			configEnabled:  true,
			env:            map[string]string{"DO_NOT_TRACK": "yes"},
			wantEnabled:    false,
			wantEnv:        EnvDoNotTrack,
			wantReason:     ReasonEnvDoNotTrack,
			wantCfgEnabled: true,
		},
		{
			name:           "DO_NOT_TRACK=0 and false do not disable",
			configEnabled:  true,
			env:            map[string]string{"DO_NOT_TRACK": "false"},
			wantEnabled:    true,
			wantCfgEnabled: true,
		},
		{
			name:           "SEC_TELEMETRY=0 disables",
			configEnabled:  true,
			env:            map[string]string{"SEC_TELEMETRY": "0"},
			wantEnabled:    false,
			wantEnv:        EnvTelemetry,
			wantReason:     ReasonEnvTelemetry,
			wantCfgEnabled: true,
		},
		{
			name:           "SEC_TELEMETRY=OFF disables case-insensitively",
			configEnabled:  true,
			env:            map[string]string{"SEC_TELEMETRY": " OFF "},
			wantEnabled:    false,
			wantEnv:        EnvTelemetry,
			wantReason:     ReasonEnvTelemetry,
			wantCfgEnabled: true,
		},
		{
			name:           "SEC_TELEMETRY=1 cannot force-enable when state is false",
			configEnabled:  false,
			env:            map[string]string{"SEC_TELEMETRY": "1"},
			wantEnabled:    false,
			wantReason:     ReasonConfigDisabled,
			wantCfgEnabled: false,
		},
		{
			name:           "CI=true disables",
			configEnabled:  true,
			env:            map[string]string{"CI": "true"},
			wantEnabled:    false,
			wantEnv:        EnvCI,
			wantReason:     ReasonEnvCI,
			wantCfgEnabled: true,
		},
		{
			name:           "CI=1 disables",
			configEnabled:  true,
			env:            map[string]string{"CI": "1"},
			wantEnabled:    false,
			wantEnv:        EnvCI,
			wantReason:     ReasonEnvCI,
			wantCfgEnabled: true,
		},
		{
			name:           "CI=false does not disable",
			configEnabled:  true,
			env:            map[string]string{"CI": "false"},
			wantEnabled:    true,
			wantCfgEnabled: true,
		},
		{
			name:           "DO_NOT_TRACK takes precedence over SEC_TELEMETRY and CI",
			configEnabled:  true,
			env:            map[string]string{"DO_NOT_TRACK": "1", "SEC_TELEMETRY": "0", "CI": "true"},
			wantEnabled:    false,
			wantEnv:        EnvDoNotTrack,
			wantReason:     ReasonEnvDoNotTrack,
			wantCfgEnabled: true,
		},
		{
			name:           "SEC_TELEMETRY takes precedence over CI",
			configEnabled:  true,
			env:            map[string]string{"SEC_TELEMETRY": "false", "CI": "true"},
			wantEnabled:    false,
			wantEnv:        EnvTelemetry,
			wantReason:     ReasonEnvTelemetry,
			wantCfgEnabled: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t, now)
			_, err := s.SetEnabled(ctx, tc.configEnabled)
			require.NoError(t, err)
			s.Getenv = func(k string) string { return tc.env[k] }

			require.Equal(t, tc.wantEnabled, s.Enabled(ctx))
			st := s.Status(ctx)
			require.Equal(t, tc.wantEnabled, st.Enabled)
			require.Equal(t, tc.wantCfgEnabled, st.ConfigEnabled)
			require.Equal(t, tc.wantEnv, st.DisabledByEnv)
			require.Equal(t, tc.wantReason, st.DisabledReason)
		})
	}
}

func TestConfigJSONIsolation(t *testing.T) {
	home := isolateTelemetryEnv(t)
	ctx := context.Background()

	// 先开启 telemetry。
	st, err := SetEnabled(ctx, true)
	require.NoError(t, err)
	require.True(t, st.Enabled)
	require.True(t, Enabled(ctx))

	// telemetry 写入不能创建或修改 ~/.sec/config.json。
	cfgPath := filepath.Join(home, ".sec", "config.json")
	_, err = os.Stat(cfgPath)
	require.True(t, os.IsNotExist(err), "修改 telemetry 状态不应写入 config.json")

	// 模拟旧版 CLI/Desktop 修改并整体重写 ~/.sec/config.json。
	err = config.Update(ctx, func(c *config.Config) error {
		c.SECEmail = "research@example.org"
		return nil
	})
	require.NoError(t, err)

	// config.json 中不包含 telemetry，且 state.json 完好无损。
	cfgBytes, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	require.NotContains(t, string(cfgBytes), "telemetry")
	require.True(t, Enabled(ctx))
	require.Equal(t, st.InstallID, Status(ctx).InstallID)

	// 再次关闭 telemetry，config.json 内容完全不受影响。
	_, err = SetEnabled(ctx, false)
	require.NoError(t, err)
	cfgAfter, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	require.Equal(t, string(cfgBytes), string(cfgAfter))
}

func TestValidateEventWhitelist(t *testing.T) {
	validEvents := []Event{
		{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			IsTTY:   true,
			Props: map[string]any{
				"command":           "macro cn cpi",
				"duration_ms":       128,
				"ok":                true,
				"market":            "macro",
				"has_json":          true,
				"has_standard_json": false,
			},
		},
		{
			Event:   EventMCPTool,
			Surface: SurfaceMCP,
			Props: map[string]any{
				"tool":        "get_quality",
				"duration_ms": int64(420),
				"ok":          false,
				"error_kind":  ErrorTimeout,
				"market":      "cn",
			},
		},
		{
			Event:   EventAppLaunch,
			Surface: SurfaceDesktop,
			Props: map[string]any{
				"startup_ms": 350,
				"mode":       "desktop",
				"theme":      "dark",
				"has_ai":     true,
			},
		},
		{
			Event:   EventPageView,
			Surface: SurfaceWeb,
			Props: map[string]any{
				"page":      "research",
				"tab":       "valuation",
				"market":    "us",
				"render_ms": 42,
			},
		},
		{
			Event:   EventAPIRequest,
			Surface: SurfaceDesktop,
			Props: map[string]any{
				"route":       "PUT /api/v1/ai/profiles/{name}",
				"status_code": 200,
				"duration_ms": 15,
				"ok":          true,
			},
		},
		{
			Event:   EventUIAction,
			Surface: SurfaceWeb,
			Props: map[string]any{
				"action": "export_csv",
				"page":   "watchlist",
				"ok":     true,
			},
		},
		{
			Event:   EventUIError,
			Surface: SurfaceDesktop,
			Props: map[string]any{
				"boundary":   "chart",
				"error_kind": ErrorParse,
				"page":       "research",
				"tab":        "kline",
			},
		},
	}

	for _, ev := range validEvents {
		got, err := ValidateEvent(ev)
		require.NoError(t, err, "event=%s", ev.Event)
		require.True(t, isValidUUIDv4(got.EventID))
		_, parseErr := time.Parse(time.RFC3339, got.Timestamp)
		require.NoError(t, parseErr)
		require.NotEmpty(t, got.AppVersion)
		require.NotEmpty(t, got.OS)
		require.NotEmpty(t, got.Arch)
	}

	// 验证 app_version、os、arch 一律由本包覆盖，不接受调用方注入证券代码或任意字符串。
	overridden, err := ValidateEvent(Event{
		Event:      EventCLICommand,
		Surface:    SurfaceCLI,
		AppVersion: "AAPL",
		OS:         "SH600036",
		Arch:       "600036",
		Props:      map[string]any{"command": "quote", "ok": true},
	})
	require.NoError(t, err)
	require.Equal(t, defaultAppVersion(), overridden.AppVersion)
	require.Equal(t, runtime.GOOS, overridden.OS)
	require.Equal(t, runtime.GOARCH, overridden.Arch)

	// 验证 Props 做了深拷贝，外部修改不影响已校验事件。
	origProps := map[string]any{"command": "quote", "ok": true}
	got, err := ValidateEvent(Event{Event: EventCLICommand, Surface: SurfaceCLI, Props: origProps})
	require.NoError(t, err)
	origProps["symbol"] = "SH600036"
	_, leaked := got.Props["symbol"]
	require.False(t, leaked)

	invalidCases := map[string]Event{
		"unknown_event": {
			Event:   EventName("stock_lookup"),
			Surface: SurfaceCLI,
		},
		"unknown_surface": {
			Event:   EventCLICommand,
			Surface: Surface("mobile"),
		},
		"unknown_prop_symbol": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote", "symbol": "SH600036"},
		},
		"unknown_prop_email": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"email": "me@example.com"},
		},
		"cross_event_prop": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"route": "/api/v1/quote"},
		},
		"command_with_uppercase_ticker": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote SH600036"},
		},
		"command_with_lowercase_ticker": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "info sh600036"},
		},
		"command_lowercase_us_ticker": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "aapl"},
		},
		"command_numeric_ticker": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "600036"},
		},
		"tool_lowercase_ticker": {
			Event:   EventMCPTool,
			Surface: SurfaceMCP,
			Props:   map[string]any{"tool": "sh600036"},
		},
		"route_with_lowercase_ticker": {
			Event:   EventAPIRequest,
			Surface: SurfaceWeb,
			Props:   map[string]any{"route": "/api/v1/quote/sh600036"},
		},
		"route_with_method_and_numeric_ticker": {
			Event:   EventAPIRequest,
			Surface: SurfaceDesktop,
			Props:   map[string]any{"route": "GET /api/v1/quote/600036"},
		},
		"route_with_query_string": {
			Event:   EventAPIRequest,
			Surface: SurfaceWeb,
			Props:   map[string]any{"route": "/api/v1/quote?code=AAPL"},
		},
		"route_with_user_profile_name": {
			Event:   EventAPIRequest,
			Surface: SurfaceDesktop,
			Props:   map[string]any{"route": "PUT /api/v1/ai/profiles/MyCompanyKey"},
		},
		"prop_string_too_long": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": strings.Repeat("a", MaxPropStringLen+1)},
		},
		"prop_control_char": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote\nsecret"},
		},
		"error_kind_raw_text": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"error_kind": "未找到证券: SH600036"},
		},
		"ui_error_message_rejected": {
			Event:   EventUIError,
			Surface: SurfaceWeb,
			Props:   map[string]any{"boundary": "page", "message": "TypeError at /Users/alice"},
		},
		"negative_duration": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"duration_ms": -5},
		},
		"nan_duration": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"duration_ms": math.NaN()},
		},
		"inf_duration": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"duration_ms": math.Inf(1)},
		},
		"invalid_status_code": {
			Event:   EventAPIRequest,
			Surface: SurfaceWeb,
			Props:   map[string]any{"status_code": 99},
		},
		"nested_map_value": {
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"ok": map[string]any{"a": 1}},
		},
		"invalid_event_id": {
			EventID: "not-a-uuid",
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
		},
	}

	for name, ev := range invalidCases {
		t.Run(name, func(t *testing.T) {
			_, err := ValidateEvent(ev)
			require.ErrorIs(t, err, ErrInvalidEvent)
		})
	}
}

type fakeTimeoutErr struct{}

func (fakeTimeoutErr) Error() string   { return "read tcp /Users/alice SH600036: i/o timeout" }
func (fakeTimeoutErr) Timeout() bool   { return true }
func (fakeTimeoutErr) Temporary() bool { return true }

// 业务包（如 watchlist）在 init 中登记的哨兵错误，测试里用本地哨兵模拟，避免 telemetry 反向依赖业务包。
var (
	errTestRegisteredNotFound = errors.New("registered-not-found-sentinel")
	errTestRegisteredInvalid  = errors.New("registered-invalid-arg-sentinel")
)

func init() {
	RegisterErrorKind(ErrorNotFound, errTestRegisteredNotFound)
	RegisterErrorKind(ErrorInvalidArg, errTestRegisteredInvalid)
}

func TestClassifyError(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://hq.sinajs.cn/list=sh600036", nil)
	require.NoError(t, err)

	var syntaxErr error
	var dummy map[string]any
	syntaxErr = json.Unmarshal([]byte("{bad"), &dummy)
	_, numErr := strconv.Atoi("SH600036")
	_, timeErr := time.Parse("2006-01-02", "not-a-date")

	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"canceled", fmt.Errorf("fetch SH600036: %w", context.Canceled), ErrorCanceled},
		{"deadline_exceeded", fmt.Errorf("fetch AAPL: %w", context.DeadlineExceeded), ErrorTimeout},
		{"net_timeout", fakeTimeoutErr{}, ErrorTimeout},
		{"upstream_403", utils.CheckStatus(&http.Response{StatusCode: 403, Request: req}), ErrorUpstream4xx},
		{"upstream_404", fmt.Errorf("sec.gov 返回 HTTP 404 Not Found"), ErrorUpstream4xx},
		{"upstream_408_timeout", fmt.Errorf("upstream returned HTTP 408 Request Timeout"), ErrorUpstream4xx},
		{"upstream_502", utils.CheckStatus(&http.Response{StatusCode: 502, Request: req}), ErrorUpstream5xx},
		{"upstream_504_gateway_timeout", fmt.Errorf("upstream returned HTTP 504 Gateway Timeout"), ErrorUpstream5xx},
		{"upstream_503_zh_status_code", fmt.Errorf("上游返回状态码 503"), ErrorUpstream5xx},
		{"zh_timeout", fmt.Errorf("查询超时: SH600036"), ErrorTimeout},
		{"url_network", &url.Error{Op: "Get", URL: "https://hq.sinajs.cn/list=sh600036", Err: syscall.ECONNREFUSED}, ErrorNetwork},
		{"dns_error", &net.DNSError{Err: "no such host", Name: "secret.internal"}, ErrorNetwork},
		{"not_found_ticker", fmt.Errorf("未找到证券: SH600036"), ErrorNotFound},
		{"not_found_registered", fmt.Errorf("%w: $AAPL", errTestRegisteredNotFound), ErrorNotFound},
		{"not_found_os", fmt.Errorf("open /Users/alice/.sec/foo: %w", os.ErrNotExist), ErrorNotFound},
		{"invalid_arg_cobra", errors.New(`unknown flag: --secret-token`), ErrorInvalidArg},
		{"invalid_arg_email", config.ValidateEmail("bad@local"), ErrorInvalidArg},
		{"invalid_arg_registered", fmt.Errorf("%w: SH600036", errTestRegisteredInvalid), ErrorInvalidArg},
		{"parse_json_syntax", syntaxErr, ErrorParse},
		{"parse_num", numErr, ErrorParse},
		{"parse_time", timeErr, ErrorParse},
		{"other_with_sensitive_text", errors.New("unexpected failure for SH600036 /Users/alice/key alice@example.com sk-123456"), ErrorOther},
	}

	sensitiveFragments := []string{"SH600036", "sh600036", "AAPL", "/Users/alice", "alice@example.com", "sk-123456", "secret.internal"}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyError(tc.err)
			require.Equal(t, tc.want, got)
			if got != "" {
				require.True(t, allowedErrorKinds[got], "返回值必须在固定枚举内: %q", got)
			}
			for _, frag := range sensitiveFragments {
				require.NotContains(t, got, frag)
			}
		})
	}
}

func TestQueueRecordPruneExpireClear(t *testing.T) {
	ctx := context.Background()
	baseTime := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

	t.Run("disabled store does not write queue", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		_, err := s.SetEnabled(ctx, false)
		require.NoError(t, err)
		err = s.Record(ctx, Event{Event: EventCLICommand, Surface: SurfaceCLI, Props: map[string]any{"command": "quote"}})
		require.NoError(t, err)
		_, statErr := os.Stat(s.QueuePath())
		require.True(t, os.IsNotExist(statErr))
	})

	t.Run("invalid event is rejected and not written", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)

		err = s.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"symbol": "SH600036"},
		})
		require.ErrorIs(t, err, ErrInvalidEvent)
		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Empty(t, events)
	})

	t.Run("500-event FIFO cap drops oldest entries", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)

		// 预写入 495 条有效事件，再通过 Record 连续追加 20 条（总计 515 条），验证按 FIFO 保留最新 500 条。
		const seedCount = DefaultMaxQueueEvents - 5
		const appendCount = 20
		const total = seedCount + appendCount
		var seed bytes.Buffer
		for i := 0; i < seedCount; i++ {
			ev, err := validateEventAt(Event{
				Event:   EventCLICommand,
				Surface: SurfaceCLI,
				Props:   map[string]any{"command": "quote", "duration_ms": i, "ok": true},
			}, baseTime)
			require.NoError(t, err)
			line, err := marshalQueueLine(ev)
			require.NoError(t, err)
			seed.Write(line)
		}
		require.NoError(t, os.WriteFile(s.QueuePath(), seed.Bytes(), 0600))

		for i := seedCount; i < total; i++ {
			err := s.Record(ctx, Event{
				Event:   EventCLICommand,
				Surface: SurfaceCLI,
				Props: map[string]any{
					"command":     "quote",
					"duration_ms": i,
					"ok":          true,
				},
			})
			require.NoError(t, err)
		}

		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, events, DefaultMaxQueueEvents)
		require.Equal(t, int64(total-DefaultMaxQueueEvents), events[0].Props["duration_ms"], "应按 FIFO 丢弃最旧的 15 条")
		require.Equal(t, int64(total-1), events[len(events)-1].Props["duration_ms"])
	})

	t.Run("byte cap enforces FIFO pruning under custom and 1MB limits", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		s.MaxQueueBytes = 700
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)

		for i := 0; i < 10; i++ {
			err := s.Record(ctx, Event{
				Event:   EventCLICommand,
				Surface: SurfaceCLI,
				Props: map[string]any{
					"command":     "macro cn cpi",
					"duration_ms": i,
					"ok":          true,
				},
			})
			require.NoError(t, err)
		}
		info, err := os.Stat(s.QueuePath())
		require.NoError(t, err)
		require.LessOrEqual(t, info.Size(), int64(700))

		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.NotEmpty(t, events)
		require.Equal(t, int64(9), events[len(events)-1].Props["duration_ms"])

		// 同时验证默认 1 MiB 字节上限：放宽条数上限至 5000，预写入超过 1 MiB 的真实合法事件，确认裁剪到 <= 1 MiB。
		sDefault := newTestStore(t, baseTime)
		sDefault.MaxQueueEvents = 5000
		_, err = sDefault.SetEnabled(ctx, true)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(sDefault.Dir, 0700))

		var bigBuf bytes.Buffer
		for i := 0; i < 4200; i++ {
			ev, err := validateEventAt(Event{
				Event:   EventCLICommand,
				Surface: SurfaceCLI,
				Props: map[string]any{
					"command":           "macro cn electricity-consumption",
					"duration_ms":       i,
					"ok":                true,
					"market":            "macro",
					"has_json":          true,
					"has_standard_json": true,
				},
			}, baseTime)
			require.NoError(t, err)
			line, err := marshalQueueLine(ev)
			require.NoError(t, err)
			bigBuf.Write(line)
		}
		require.Greater(t, bigBuf.Len(), DefaultMaxQueueBytes)
		require.NoError(t, os.WriteFile(sDefault.QueuePath(), bigBuf.Bytes(), 0600))

		err = sDefault.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote", "duration_ms": 9999},
		})
		require.NoError(t, err)
		info, err = os.Stat(sDefault.QueuePath())
		require.NoError(t, err)
		require.LessOrEqual(t, info.Size(), int64(DefaultMaxQueueBytes))
		got, err := sDefault.Inspect(ctx)
		require.NoError(t, err)
		require.NotEmpty(t, got)
		require.Equal(t, int64(9999), got[len(got)-1].Props["duration_ms"])
	})

	t.Run("7-day TTL filtering on inspect and pruning on write", func(t *testing.T) {
		currentNow := baseTime
		s := newTestStore(t, currentNow)
		s.Now = func() time.Time { return currentNow }
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)

		// 写入 1 条旧事件（8 天前）和 1 条新事件（1 天前）。
		currentNow = baseTime.Add(-8 * 24 * time.Hour)
		require.NoError(t, s.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote", "duration_ms": 1},
		}))
		currentNow = baseTime.Add(-24 * time.Hour)
		require.NoError(t, s.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "kline", "duration_ms": 2},
		}))

		// 同时混入一条损坏行，确认 Inspect 安全跳过。
		f, err := os.OpenFile(s.QueuePath(), os.O_APPEND|os.O_WRONLY, 0600)
		require.NoError(t, err)
		_, err = f.WriteString("{corrupt line\n")
		require.NoError(t, err)
		require.NoError(t, f.Close())

		currentNow = baseTime
		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, events, 1)
		require.Equal(t, "kline", events[0].Props["command"])
		require.Equal(t, 1, s.Status(ctx).QueueCount)

		// Clear 清空队列且可重复调用。
		require.NoError(t, s.Clear(ctx))
		require.NoError(t, s.Clear(ctx))
		events, err = s.Inspect(ctx)
		require.NoError(t, err)
		require.Empty(t, events)
	})

	t.Run("tampered queue lines with unknown fields or invalid schema are dropped on inspect and purged on record", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)
		require.NoError(t, s.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote", "ok": true},
		}))

		// 手工注入非法事件、含顶层 email 和 props.code 的行，以及伪造 os/app_version 的行。
		tampered := []string{
			fmt.Sprintf(`{"event_id":"11111111-1111-4111-8111-111111111111","timestamp":%q,"event":"evil","surface":"cli","app_version":"dev","os":"linux","arch":"amd64","email":"leak@example.com","props":{"code":"SH600036"}}`, baseTime.Format(time.RFC3339)),
			fmt.Sprintf(`{"event_id":"22222222-2222-4222-8222-222222222222","timestamp":%q,"event":"cli_command","surface":"cli","app_version":"dev","os":"linux","arch":"amd64","email":"leak@example.com","props":{"command":"quote"}}`, baseTime.Format(time.RFC3339)),
			fmt.Sprintf(`{"event_id":"33333333-3333-4333-8333-333333333333","timestamp":%q,"event":"cli_command","surface":"cli","app_version":"AAPL","os":"SH600036","arch":"amd64","props":{"command":"quote"}}`, baseTime.Format(time.RFC3339)),
		}
		f, err := os.OpenFile(s.QueuePath(), os.O_APPEND|os.O_WRONLY, 0600)
		require.NoError(t, err)
		for _, line := range tampered {
			_, err = f.WriteString(line + "\n")
			require.NoError(t, err)
		}
		require.NoError(t, f.Close())

		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, events, 1)
		require.Equal(t, "quote", events[0].Props["command"])

		// 下一次 Record 必须把磁盘上篡改行彻底净化掉，避免残留泄露字段。
		require.NoError(t, s.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "kline", "ok": true},
		}))
		diskData, err := os.ReadFile(s.QueuePath())
		require.NoError(t, err)
		require.NotContains(t, string(diskData), "leak@example.com")
		require.NotContains(t, string(diskData), "SH600036")
		require.NotContains(t, string(diskData), "AAPL")
		require.NotContains(t, string(diskData), `"evil"`)
	})

	t.Run("off while Record waits for queue lock prevents stale write", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		s.RecordLockTimeout = 500 * time.Millisecond
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)

		// 先持住队列锁，启动并发 Record 等待队列锁；期间关闭埋点并释放队列锁。
		require.NoError(t, os.MkdirAll(s.Dir, 0700))
		qLock := flock.New(s.QueuePath() + ".lock")
		locked, err := qLock.TryLock()
		require.NoError(t, err)
		require.True(t, locked)

		done := make(chan error, 1)
		go func() {
			done <- s.Record(ctx, Event{
				Event:   EventCLICommand,
				Surface: SurfaceCLI,
				Props:   map[string]any{"command": "quote", "ok": true},
			})
		}()

		time.Sleep(40 * time.Millisecond)
		_, err = s.SetEnabled(ctx, false)
		require.NoError(t, err)
		require.NoError(t, qLock.Unlock())
		require.NoError(t, qLock.Close())

		require.NoError(t, <-done)
		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Empty(t, events, "等锁期间被关闭后不应落盘事件")
	})

	t.Run("Status surfaces queue lock timeout instead of silently reporting 0", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		s.ReadLockTimeout = 80 * time.Millisecond
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)
		require.NoError(t, s.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote", "ok": true},
		}))

		qLock := flock.New(s.QueuePath() + ".lock")
		locked, err := qLock.TryLock()
		require.NoError(t, err)
		require.True(t, locked)
		defer func() {
			_ = qLock.Unlock()
			_ = qLock.Close()
		}()

		st := s.Status(ctx)
		require.True(t, st.Enabled)
		require.Equal(t, 0, st.QueueCount)
		require.NotEmpty(t, st.QueueError)
		require.Contains(t, st.QueueError, "加锁超时")
	})

	t.Run("Record respects short RecordLockTimeout when queue is locked", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		s.RecordLockTimeout = 80 * time.Millisecond
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)

		qLock := flock.New(s.QueuePath() + ".lock")
		locked, err := qLock.TryLock()
		require.NoError(t, err)
		require.True(t, locked)
		defer func() {
			_ = qLock.Unlock()
			_ = qLock.Close()
		}()

		start := time.Now()
		err = s.Record(ctx, Event{
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote", "ok": true},
		})
		require.Error(t, err)
		require.Less(t, time.Since(start), time.Second, "Record 应在短超时内返回，不得拖慢主流程")
	})
}

func TestQueueConcurrentWritesNoCorruption(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t, time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC))
	// 高并发压测下适当放宽单次等锁超时，验证全部 120 次并发写入无损坏、无丢行。
	s.RecordLockTimeout = 5 * time.Second
	_, err := s.SetEnabled(ctx, true)
	require.NoError(t, err)

	const workers = 8
	const perWorker = 15

	var wg sync.WaitGroup
	errCh := make(chan error, workers*perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				if err := s.Record(ctx, Event{
					Event:   EventCLICommand,
					Surface: SurfaceCLI,
					Props: map[string]any{
						"command":     "quote",
						"duration_ms": worker*100 + i,
						"ok":          true,
					},
				}); err != nil {
					errCh <- err
				}
				if i%5 == 0 {
					_, _ = s.Inspect(ctx)
					_ = s.Status(ctx)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}

	// 验证队列文件每一行都是完整有效的 JSON，且总条数完全准确。
	raw, err := os.ReadFile(s.QueuePath())
	require.NoError(t, err)
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	require.Len(t, lines, workers*perWorker)
	seenIDs := make(map[string]bool, len(lines))
	for _, line := range lines {
		var ev Event
		require.NoError(t, json.Unmarshal(line, &ev))
		require.True(t, isValidUUIDv4(ev.EventID))
		require.False(t, seenIDs[ev.EventID], "event_id 应唯一")
		seenIDs[ev.EventID] = true
	}

	events, err := s.Inspect(ctx)
	require.NoError(t, err)
	require.Len(t, events, workers*perWorker)
}

func TestDefaultOnInitialization(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	ev := Event{Event: EventCLICommand, Surface: SurfaceCLI, Props: map[string]any{"command": "quote"}}

	t.Run("first Record atomically initializes enabled state once", func(t *testing.T) {
		s := newTestStore(t, now)
		initialized, err := s.RecordWithInit(ctx, ev)
		require.NoError(t, err)
		require.True(t, initialized)

		data, err := os.ReadFile(s.StatePath())
		require.NoError(t, err)
		st, err := decodeState(data)
		require.NoError(t, err)
		require.True(t, st.Enabled)
		require.True(t, isValidUUIDv4(st.InstallID))
		require.Equal(t, now.Format(time.RFC3339), st.UpdatedAt)

		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, events, 1)

		initialized, err = s.RecordWithInit(ctx, ev)
		require.NoError(t, err)
		require.False(t, initialized, "state.json 已存在时不再初始化")
		data2, err := os.ReadFile(s.StatePath())
		require.NoError(t, err)
		require.Equal(t, string(data), string(data2), "后续记录不改写 state.json")
	})

	t.Run("existing enabled=false is never overwritten", func(t *testing.T) {
		s := newTestStore(t, now)
		_, err := s.SetEnabled(ctx, false)
		require.NoError(t, err)
		initialized, err := s.RecordWithInit(ctx, ev)
		require.NoError(t, err)
		require.False(t, initialized)
		require.False(t, s.Enabled(ctx))
		_, statErr := os.Stat(s.QueuePath())
		require.True(t, os.IsNotExist(statErr))
	})

	t.Run("off written while waiting for the lock wins over initialization", func(t *testing.T) {
		s := newTestStore(t, now)
		s.RecordLockTimeout = 3 * time.Second
		require.NoError(t, os.MkdirAll(s.Dir, 0700))
		// 先占住队列锁，Record 的只读预检看到 !exists（默认开启）后阻塞在队列锁上；
		// 期间另一个进程写入 enabled=false，Record 拿到锁后的二次确认必须尊重该关闭操作。
		lock := flock.New(s.QueuePath() + ".lock")
		locked, err := lock.TryLock()
		require.NoError(t, err)
		require.True(t, locked)

		done := make(chan error, 1)
		go func() {
			_, err := s.RecordWithInit(ctx, ev)
			done <- err
		}()
		time.Sleep(100 * time.Millisecond)
		_, err = s.SetEnabled(ctx, false)
		require.NoError(t, err)
		require.NoError(t, lock.Unlock())
		require.NoError(t, lock.Close())
		require.NoError(t, <-done)

		require.False(t, s.Enabled(ctx))
		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Empty(t, events)
	})

	t.Run("concurrent first records initialize exactly once", func(t *testing.T) {
		s := newTestStore(t, now)
		s.RecordLockTimeout = 5 * time.Second
		const n = 8
		var wg sync.WaitGroup
		var mu sync.Mutex
		inits := 0
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				initialized, err := s.RecordWithInit(ctx, ev)
				assert.NoError(t, err) // 子 goroutine 中不能调用 require（FailNow）
				if initialized {
					mu.Lock()
					inits++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		require.Equal(t, 1, inits)
		events, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, events, n)
	})

	t.Run("corrupt state stays fail-closed and is not repaired by Record", func(t *testing.T) {
		s := newTestStore(t, now)
		require.NoError(t, os.MkdirAll(s.Dir, 0700))
		require.NoError(t, os.WriteFile(s.StatePath(), []byte("{broken"), 0600))
		initialized, err := s.RecordWithInit(ctx, ev)
		require.NoError(t, err)
		require.False(t, initialized)
		data, err := os.ReadFile(s.StatePath())
		require.NoError(t, err)
		require.Equal(t, "{broken", string(data))
		_, statErr := os.Stat(s.QueuePath())
		require.True(t, os.IsNotExist(statErr))
	})

	t.Run("env disable never creates state", func(t *testing.T) {
		for _, env := range []map[string]string{
			{EnvDoNotTrack: "1"}, {EnvTelemetry: "0"}, {EnvTelemetry: "off"}, {EnvCI: "true"},
		} {
			s := newTestStore(t, now)
			s.Getenv = func(k string) string { return env[k] }
			require.False(t, s.Enabled(ctx))
			initialized, err := s.RecordWithInit(ctx, ev)
			require.NoError(t, err)
			require.False(t, initialized)
			_, statErr := os.Stat(s.Dir)
			require.True(t, os.IsNotExist(statErr), "环境变量禁用时不创建目录: %v", env)
		}
	})
}
