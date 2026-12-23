package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/alwqx/sec/version"
)

// Surface 标识事件来源端。
type Surface string

const (
	SurfaceCLI     Surface = "cli"
	SurfaceDesktop Surface = "desktop"
	SurfaceWeb     Surface = "web"
	SurfaceMCP     Surface = "mcp"
)

// EventName 是首期允许采集的事件名白名单枚举。
type EventName string

const (
	EventCLICommand EventName = "cli_command"
	EventMCPTool    EventName = "mcp_tool"
	EventAppLaunch  EventName = "app_launch"
	EventPageView   EventName = "page_view"
	EventAPIRequest EventName = "api_request"
	EventUIAction   EventName = "ui_action"
	EventUIError    EventName = "ui_error"
)

// 错误分类固定枚举，严禁将原始 err.Error() 文本写入事件。
const (
	ErrorCanceled    = "canceled"
	ErrorTimeout     = "timeout"
	ErrorUpstream4xx = "upstream_4xx"
	ErrorUpstream5xx = "upstream_5xx"
	ErrorNetwork     = "network"
	ErrorParse       = "parse_error"
	ErrorInvalidArg  = "invalid_arg"
	ErrorNotFound    = "not_found"
	ErrorOther       = "other"
)

// MaxPropStringLen 限制所有字符串属性值的最大长度（字节与字符均不得超过 64）。
const MaxPropStringLen = 64

// ErrInvalidEvent 表示事件未通过白名单或脱敏校验。
var ErrInvalidEvent = errors.New("埋点事件未通过白名单校验")

// Event 是写入本地队列的统一埋点事件结构。
// 新事件入队时 app_version、os、arch 一律由本包按当前构建与运行环境填充，不接受调用方传值。
type Event struct {
	EventID    string         `json:"event_id"`
	Timestamp  string         `json:"timestamp"`
	Event      EventName      `json:"event"`
	Surface    Surface        `json:"surface"`
	AppVersion string         `json:"app_version"`
	OS         string         `json:"os"`
	Arch       string         `json:"arch"`
	IsTTY      bool           `json:"is_tty"`
	Props      map[string]any `json:"props,omitempty"`
}

var (
	allowedSurfaces = map[Surface]bool{
		SurfaceCLI:     true,
		SurfaceDesktop: true,
		SurfaceWeb:     true,
		SurfaceMCP:     true,
	}

	allowedOS = map[string]bool{
		"aix":       true,
		"darwin":    true,
		"dragonfly": true,
		"freebsd":   true,
		"illumos":   true,
		"linux":     true,
		"netbsd":    true,
		"openbsd":   true,
		"plan9":     true,
		"solaris":   true,
		"windows":   true,
	}

	allowedArch = map[string]bool{
		"386":      true,
		"amd64":    true,
		"arm":      true,
		"arm64":    true,
		"loong64":  true,
		"mips64":   true,
		"mips64le": true,
		"ppc64":    true,
		"ppc64le":  true,
		"riscv64":  true,
		"s390x":    true,
	}

	allowedErrorKinds = map[string]bool{
		ErrorCanceled:    true,
		ErrorTimeout:     true,
		ErrorUpstream4xx: true,
		ErrorUpstream5xx: true,
		ErrorNetwork:     true,
		ErrorParse:       true,
		ErrorInvalidArg:  true,
		ErrorNotFound:    true,
		ErrorOther:       true,
	}

	allowedMarkets = map[string]bool{
		"cn":        true,
		"hk":        true,
		"us":        true,
		"fund":      true,
		"macro":     true,
		"fx":        true,
		"metal":     true,
		"commodity": true,
		"bond":      true,
		"other":     true,
	}

	allowedModes = map[string]bool{
		"desktop": true,
		"web":     true,
	}

	allowedThemes = map[string]bool{
		"light":  true,
		"dark":   true,
		"system": true,
	}

	allowedPages = map[string]bool{
		"watchlist":     true,
		"research":      true,
		"simulate":      true,
		"ai":            true,
		"ipo":           true,
		"announcements": true,
		"macro":         true,
		"fx":            true,
		"metal":         true,
		"commodity":     true,
		"settings":      true,
	}

	allowedTabs = map[string]bool{
		"overview":      true,
		"company":       true,
		"quote":         true,
		"kline":         true,
		"financials":    true,
		"dividends":     true,
		"announcements": true,
		"technical":     true,
		"valuation":     true,
		"quality":       true,
		"filings":       true,
		"insider":       true,
	}

	allowedUIActions = map[string]bool{
		"export_csv":       true,
		"export_json":      true,
		"download_report":  true,
		"run_backtest":     true,
		"run_simulate":     true,
		"ai_ask":           true,
		"theme_change":     true,
		"toggle_sidebar":   true,
		"check_update":     true,
		"install_update":   true,
		"telemetry_toggle": true,
		"watch_add":        true,
		"watch_remove":     true,
		"download_chart":   true,
		"share_chart":      true,
	}

	allowedErrorBoundaries = map[string]bool{
		"app":       true,
		"page":      true,
		"panel":     true,
		"chart":     true,
		"component": true,
		"window":    true,
		"promise":   true,
		"other":     true,
	}

	// allowedCLICommands 是所有已注册 CLI 命令路径的显式白名单（与 cmd.NewCLI() 保持 1:1 同步，
	// 由 cmd/cmd_test.go 的同步测试校验，彻底阻断参数或证券代码混入）。
	allowedCLICommands = map[string]bool{
		"announcements":                    true,
		"annual-report":                    true,
		"ask":                              true,
		"bond":                             true,
		"bond-history":                     true,
		"commodity":                        true,
		"config":                           true,
		"config ai":                        true,
		"config ai add":                    true,
		"config ai disable":                true,
		"config ai edit":                   true,
		"config ai enable":                 true,
		"config ai list":                   true,
		"config ai remove":                 true,
		"config ai set-key":                true,
		"config ai test":                   true,
		"config ai unset-key":              true,
		"config ai use":                    true,
		"config get":                       true,
		"config set":                       true,
		"config telemetry":                 true,
		"config telemetry off":             true,
		"config telemetry on":              true,
		"config telemetry status":          true,
		"filings":                          true,
		"financials":                       true,
		"fx":                               true,
		"fx cross":                         true,
		"fx fixing":                        true,
		"fx history":                       true,
		"fx quote":                         true,
		"fx reference":                     true,
		"fx spread":                        true,
		"industry":                         true,
		"industry list":                    true,
		"industry members":                 true,
		"industry show":                    true,
		"info":                             true,
		"insider":                          true,
		"ipo":                              true,
		"ipo ask":                          true,
		"ipo calendar":                     true,
		"ipo download":                     true,
		"ipo list":                         true,
		"ipo prospectus":                   true,
		"kline":                            true,
		"macro":                            true,
		"macro cn":                         true,
		"macro cn core-cpi":                true,
		"macro cn cpi":                     true,
		"macro cn deposits":                true,
		"macro cn electricity-consumption": true,
		"macro cn enterprise":              true,
		"macro cn financing":               true,
		"macro cn fiscal":                  true,
		"macro cn gdp":                     true,
		"macro cn household":               true,
		"macro cn industrial":              true,
		"macro cn investment":              true,
		"macro cn keqiang":                 true,
		"macro cn loans":                   true,
		"macro cn lpr":                     true,
		"macro cn market-cap-gdp":          true,
		"macro cn money":                   true,
		"macro cn nonmanufacturing-pmi":    true,
		"macro cn overview":                true,
		"macro cn pmi":                     true,
		"macro cn power-generation":        true,
		"macro cn ppi":                     true,
		"macro cn property":                true,
		"macro cn rail-freight":            true,
		"macro cn retail":                  true,
		"macro cn reverse-repo":            true,
		"macro cn reverse-repo-history":    true,
		"macro cn rrr":                     true,
		"macro cn services-trade":          true,
		"macro cn trade":                   true,
		"macro cn treasury":                true,
		"macro cn unemployment":            true,
		"macro compare":                    true,
		"macro cross-asset":                true,
		"macro us":                         true,
		"macro us auctions":                true,
		"macro us bank-credit":             true,
		"macro us business-inventories":    true,
		"macro us capacity-utilization":    true,
		"macro us continued-claims":        true,
		"macro us core-cpi":                true,
		"macro us core-pce":                true,
		"macro us corporate-profits":       true,
		"macro us cpi":                     true,
		"macro us debt":                    true,
		"macro us debt-cash":               true,
		"macro us debt-service":            true,
		"macro us earnings":                true,
		"macro us effr":                    true,
		"macro us equipment-investment":    true,
		"macro us fiscal":                  true,
		"macro us gdp":                     true,
		"macro us house-price":             true,
		"macro us housing":                 true,
		"macro us housing-starts":          true,
		"macro us industrial-production":   true,
		"macro us initial-claims":          true,
		"macro us lending-standards":       true,
		"macro us market-cap-gdp":          true,
		"macro us money":                   true,
		"macro us new-orders":              true,
		"macro us overview":                true,
		"macro us participation":           true,
		"macro us payrolls":                true,
		"macro us pce":                     true,
		"macro us real-income":             true,
		"macro us real-pce":                true,
		"macro us real-trade":              true,
		"macro us target-rate":             true,
		"macro us trade":                   true,
		"macro us treasury":                true,
		"macro us unemployment":            true,
		"macro us weekly-hours":            true,
		"mcp":                              true,
		"metal":                            true,
		"quality":                          true,
		"quote":                            true,
		"quote-history":                    true,
		"search":                           true,
		"simulate":                         true,
		"strategy":                         true,
		"strategy boll":                    true,
		"strategy ma":                      true,
		"strategy macd":                    true,
		"strategy rsi":                     true,
		"telemetry":                        true,
		"telemetry clear":                  true,
		"telemetry flush":                  true,
		"telemetry inspect":                true,
		"telemetry reset-id":               true,
		"upgrade":                          true,
		"valuation":                        true,
		"watch":                            true,
		"watch add":                        true,
		"watch check":                      true,
		"watch earnings":                   true,
		"watch note":                       true,
		"watch position":                   true,
		"watch remove":                     true,
		"watch tag":                        true,
		"web":                              true,
	}

	// allowedMCPTools 是所有已注册 MCP 工具名的显式白名单（与 aitool.Default 保持 1:1 同步）。
	allowedMCPTools = map[string]bool{
		"align_cross_asset":         true,
		"compare_cn_us_macro":       true,
		"get_financials":            true,
		"get_kline_summary":         true,
		"get_macro_series":          true,
		"get_owner_earnings":        true,
		"get_portfolio_lookthrough": true,
		"get_quality":               true,
		"get_quote":                 true,
		"get_valuation":             true,
		"list_filings":              true,
		"search_security":           true,
		"simulate_holding":          true,
	}

	// allowedAPIRoutes 是 desktop/app/server.go 已注册的所有 /api/v1/* 路由模板显式白名单。
	allowedAPIRoutes = map[string]bool{
		"GET /api/v1/version":                     true,
		"GET /api/v1/updates":                     true,
		"POST /api/v1/updates/install":            true,
		"GET /api/v1/search":                      true,
		"GET /api/v1/quote":                       true,
		"GET /api/v1/quotes":                      true,
		"GET /api/v1/metrics":                     true,
		"GET /api/v1/company":                     true,
		"GET /api/v1/dividends":                   true,
		"GET /api/v1/watchlist":                   true,
		"POST /api/v1/watchlist":                  true,
		"GET /api/v1/watchlist/checklist":         true,
		"GET /api/v1/watchlist/lookthrough":       true,
		"GET /api/v1/workspace":                   true,
		"PUT /api/v1/workspace":                   true,
		"PUT /api/v1/workspace/sidebar":           true,
		"GET /api/v1/bond":                        true,
		"GET /api/v1/metal":                       true,
		"GET /api/v1/fund/overview":               true,
		"GET /api/v1/hk/company":                  true,
		"GET /api/v1/hk/dividends":                true,
		"GET /api/v1/hk/financials":               true,
		"GET /api/v1/us/company":                  true,
		"GET /api/v1/us/financials":               true,
		"GET /api/v1/us/financials/charts":        true,
		"GET /api/v1/us/dividends":                true,
		"GET /api/v1/filings":                     true,
		"GET /api/v1/filings/risks":               true,
		"GET /api/v1/commodity":                   true,
		"GET /api/v1/commodity/history":           true,
		"GET /api/v1/macro/catalog":               true,
		"GET /api/v1/macro/data":                  true,
		"GET /api/v1/macro/compare":               true,
		"GET /api/v1/macro/cross-asset":           true,
		"GET /api/v1/fx/options":                  true,
		"GET /api/v1/fx/data":                     true,
		"GET /api/v1/history":                     true,
		"GET /api/v1/simulate":                    true,
		"GET /api/v1/strategy":                    true,
		"GET /api/v1/valuation":                   true,
		"GET /api/v1/quality":                     true,
		"GET /api/v1/ipo/prospectuses":            true,
		"POST /api/v1/ipo/prospectuses/download":  true,
		"GET /api/v1/ipo/announcements":           true,
		"GET /api/v1/ipo":                         true,
		"GET /api/v1/announcements":               true,
		"POST /api/v1/financials/export":          true,
		"POST /api/v1/financials/charts/download": true,
		"GET /api/v1/annual-reports":              true,
		"GET /api/v1/annual-reports/plan":         true,
		"POST /api/v1/annual-reports/download":    true,
		"GET /api/v1/financials":                  true,
		"GET /api/v1/financials/charts":           true,
		"GET /api/v1/ai":                          true,
		"POST /api/v1/ai/profiles":                true,
		"PUT /api/v1/ai/profiles/{name}":          true,
		"DELETE /api/v1/ai/profiles/{name}":       true,
		"PUT /api/v1/ai/profiles/{name}/key":      true,
		"DELETE /api/v1/ai/profiles/{name}/key":   true,
		"POST /api/v1/ai/profiles/{name}/test":    true,
		"POST /api/v1/ai/valuation":               true,
		"POST /api/v1/ai/announcements/summary":   true,
		"POST /api/v1/ai/annual-reports/summary":  true,
		"POST /api/v1/ai/filings/summary":         true,
		"POST /api/v1/ai/filings/risks":           true,
		"POST /api/v1/ai/prospectus/ask":          true,
		"POST /api/v1/ai/ask":                     true,
		"PUT /api/v1/ai/default":                  true,
		"PUT /api/v1/ai/enabled":                  true,
		"GET /api/v1/telemetry/settings":          true,
		"PUT /api/v1/telemetry/settings":          true,
		"POST /api/v1/telemetry/reset-id":         true,
		"POST /api/v1/telemetry":                  true,
	}

	appVersionPattern = regexp.MustCompile(`^(?:dev|v?\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)$`)
	httpStatusPattern = regexp.MustCompile(`(?i)(?:\b(?:http|status(?:\s+code)?)\s*[:=]?|状态码\s*[:：=]?)\s*([45]\d\d)\b`)
)

// AllowedCLICommands 返回已排序的 CLI 命令白名单副本，供测试校验与 Cobra 注册表一致。
func AllowedCLICommands() []string { return sortedMapKeys(allowedCLICommands) }

// AllowedMCPTools 返回已排序的 MCP 工具名白名单副本，供测试校验与 aitool 注册表一致。
func AllowedMCPTools() []string { return sortedMapKeys(allowedMCPTools) }

// AllowedAPIRoutes 返回已排序的 API 路由模板白名单副本，供测试校验与 desktop/app 注册表一致。
func AllowedAPIRoutes() []string { return sortedMapKeys(allowedAPIRoutes) }

func sortedMapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

type propKind int

const (
	propBool propKind = iota + 1
	propNonNegNumber
	propHTTPStatus
	propEnum
)

type propRule struct {
	kind    propKind
	allowed map[string]bool
}

var eventPropWhitelist = map[EventName]map[string]propRule{
	EventCLICommand: {
		"command":           {kind: propEnum, allowed: allowedCLICommands},
		"duration_ms":       {kind: propNonNegNumber},
		"ok":                {kind: propBool},
		"error_kind":        {kind: propEnum, allowed: allowedErrorKinds},
		"market":            {kind: propEnum, allowed: allowedMarkets},
		"has_json":          {kind: propBool},
		"has_explain":       {kind: propBool},
		"has_backtest":      {kind: propBool},
		"has_summary":       {kind: propBool},
		"has_standard_json": {kind: propBool},
	},
	EventMCPTool: {
		"tool":        {kind: propEnum, allowed: allowedMCPTools},
		"duration_ms": {kind: propNonNegNumber},
		"ok":          {kind: propBool},
		"error_kind":  {kind: propEnum, allowed: allowedErrorKinds},
		"market":      {kind: propEnum, allowed: allowedMarkets},
	},
	EventAppLaunch: {
		"startup_ms": {kind: propNonNegNumber},
		"mode":       {kind: propEnum, allowed: allowedModes},
		"theme":      {kind: propEnum, allowed: allowedThemes},
		"has_ai":     {kind: propBool},
	},
	EventPageView: {
		"page":      {kind: propEnum, allowed: allowedPages},
		"tab":       {kind: propEnum, allowed: allowedTabs},
		"market":    {kind: propEnum, allowed: allowedMarkets},
		"render_ms": {kind: propNonNegNumber},
	},
	EventAPIRequest: {
		"route":       {kind: propEnum, allowed: allowedAPIRoutes},
		"status_code": {kind: propHTTPStatus},
		"duration_ms": {kind: propNonNegNumber},
		"ok":          {kind: propBool},
		"error_kind":  {kind: propEnum, allowed: allowedErrorKinds},
	},
	EventUIAction: {
		"action":      {kind: propEnum, allowed: allowedUIActions},
		"page":        {kind: propEnum, allowed: allowedPages},
		"tab":         {kind: propEnum, allowed: allowedTabs},
		"market":      {kind: propEnum, allowed: allowedMarkets},
		"duration_ms": {kind: propNonNegNumber},
		"ok":          {kind: propBool},
	},
	EventUIError: {
		"boundary":   {kind: propEnum, allowed: allowedErrorBoundaries},
		"error_kind": {kind: propEnum, allowed: allowedErrorKinds},
		"page":       {kind: propEnum, allowed: allowedPages},
		"tab":        {kind: propEnum, allowed: allowedTabs},
	},
}

// ValidateEvent 校验新事件并返回深拷贝后的干净事件：
//   - event、surface 与所有 props 键/值均按严格白名单枚举/数值/布尔校验；
//   - app_version、os、arch 一律由本包按当前构建与运行环境覆盖，不接受调用方传值；
//   - event_id、timestamp 为空时自动填充。
func ValidateEvent(ev Event) (Event, error) {
	return validateEventAt(ev, time.Now())
}

func validateEventAt(ev Event, now time.Time) (Event, error) {
	out, err := validateEventBody(ev, false, now)
	if err != nil {
		return Event{}, err
	}
	// 新事件的运行环境字段一律由本包填充，防止调用方误传敏感信息。
	out.AppVersion = defaultAppVersion()
	out.OS = runtime.GOOS
	out.Arch = runtime.GOARCH
	return out, nil
}

// validateStoredEvent 对从 queue.jsonl 读出的持久化事件执行完整复验（保留其历史 app_version/os/arch，
// 但严格校验均符合安全格式与白名单枚举），用于 Inspect 与写入前净化。
func validateStoredEvent(ev Event) (Event, error) {
	out, err := validateEventBody(ev, true, time.Time{})
	if err != nil {
		return Event{}, err
	}
	if !isValidAppVersion(ev.AppVersion) {
		return Event{}, fmt.Errorf("%w：app_version 非法", ErrInvalidEvent)
	}
	if !allowedOS[ev.OS] {
		return Event{}, fmt.Errorf("%w：os 不在白名单内", ErrInvalidEvent)
	}
	if !allowedArch[ev.Arch] {
		return Event{}, fmt.Errorf("%w：arch 不在白名单内", ErrInvalidEvent)
	}
	out.AppVersion = ev.AppVersion
	out.OS = ev.OS
	out.Arch = ev.Arch
	return out, nil
}

func validateEventBody(ev Event, requireEnvelope bool, now time.Time) (Event, error) {
	propRules, ok := eventPropWhitelist[ev.Event]
	if !ok {
		return Event{}, fmt.Errorf("%w：不允许的事件名 %q", ErrInvalidEvent, ev.Event)
	}
	if !allowedSurfaces[ev.Surface] {
		return Event{}, fmt.Errorf("%w：不允许的 surface %q", ErrInvalidEvent, ev.Surface)
	}

	out := Event{
		EventID:   ev.EventID,
		Timestamp: ev.Timestamp,
		Event:     ev.Event,
		Surface:   ev.Surface,
		IsTTY:     ev.IsTTY,
	}

	if out.EventID == "" {
		if requireEnvelope {
			return Event{}, fmt.Errorf("%w：缺少 event_id", ErrInvalidEvent)
		}
		id, err := newUUIDv4()
		if err != nil {
			return Event{}, err
		}
		out.EventID = id
	} else if !isValidUUIDv4(out.EventID) {
		return Event{}, fmt.Errorf("%w：event_id 必须为有效 UUID v4", ErrInvalidEvent)
	}

	if out.Timestamp == "" {
		if requireEnvelope {
			return Event{}, fmt.Errorf("%w：缺少 timestamp", ErrInvalidEvent)
		}
		out.Timestamp = now.UTC().Format(time.RFC3339)
	} else {
		parsed, err := time.Parse(time.RFC3339Nano, out.Timestamp)
		if err != nil {
			return Event{}, fmt.Errorf("%w：timestamp 必须为 RFC3339 格式", ErrInvalidEvent)
		}
		out.Timestamp = parsed.UTC().Format(time.RFC3339)
	}

	if len(ev.Props) > 0 {
		clean := make(map[string]any, len(ev.Props))
		for k, v := range ev.Props {
			rule, allowed := propRules[k]
			if !allowed {
				return Event{}, fmt.Errorf("%w：事件 %q 不允许属性 %q", ErrInvalidEvent, ev.Event, k)
			}
			sanitized, err := validatePropValue(k, v, rule)
			if err != nil {
				return Event{}, err
			}
			clean[k] = sanitized
		}
		out.Props = clean
	}

	return out, nil
}

func defaultAppVersion() string {
	v := strings.TrimSpace(version.Version)
	if isValidAppVersion(v) {
		return v
	}
	return "dev"
}

func isValidAppVersion(s string) bool {
	return len(s) > 0 && len(s) <= 32 && appVersionPattern.MatchString(s)
}

func validatePropValue(key string, val any, rule propRule) (any, error) {
	if val == nil {
		return nil, fmt.Errorf("%w：属性 %q 不能为 nil", ErrInvalidEvent, key)
	}
	switch rule.kind {
	case propBool:
		b, ok := val.(bool)
		if !ok {
			return nil, fmt.Errorf("%w：属性 %q 必须为布尔值", ErrInvalidEvent, key)
		}
		return b, nil
	case propNonNegNumber:
		n, ok := toNonNegNumber(val)
		if !ok {
			return nil, fmt.Errorf("%w：属性 %q 必须为非负有限数值", ErrInvalidEvent, key)
		}
		return n, nil
	case propHTTPStatus:
		code, ok := toExactInt(val)
		if !ok || code < 100 || code > 599 {
			return nil, fmt.Errorf("%w：属性 %q 必须为 100–599 整数状态码", ErrInvalidEvent, key)
		}
		return code, nil
	case propEnum:
		s, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("%w：属性 %q 必须为字符串枚举", ErrInvalidEvent, key)
		}
		if err := checkPropString(key, s); err != nil {
			return nil, err
		}
		if !rule.allowed[s] {
			return nil, fmt.Errorf("%w：属性 %q 的值不在白名单内", ErrInvalidEvent, key)
		}
		return s, nil
	default:
		return nil, fmt.Errorf("%w：属性 %q 规则无效", ErrInvalidEvent, key)
	}
}

func checkPropString(key, s string) error {
	if s == "" {
		return fmt.Errorf("%w：属性 %q 不能为空字符串", ErrInvalidEvent, key)
	}
	if len(s) > MaxPropStringLen {
		return fmt.Errorf("%w：属性 %q 长度超过上限 %d", ErrInvalidEvent, key, MaxPropStringLen)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w：属性 %q 包含非法控制字符", ErrInvalidEvent, key)
		}
	}
	return nil
}

func toNonNegNumber(val any) (any, bool) {
	switch v := val.(type) {
	case int:
		if v < 0 {
			return nil, false
		}
		return int64(v), true
	case int8:
		if v < 0 {
			return nil, false
		}
		return int64(v), true
	case int16:
		if v < 0 {
			return nil, false
		}
		return int64(v), true
	case int32:
		if v < 0 {
			return nil, false
		}
		return int64(v), true
	case int64:
		if v < 0 {
			return nil, false
		}
		return v, true
	case uint:
		if uint64(v) > math.MaxInt64 {
			return nil, false
		}
		return int64(v), true
	case uint8:
		return int64(v), true
	case uint16:
		return int64(v), true
	case uint32:
		return int64(v), true
	case uint64:
		if v > math.MaxInt64 {
			return nil, false
		}
		return int64(v), true
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return nil, false
		}
		return f, true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return nil, false
		}
		return v, true
	case json.Number:
		if i, err := v.Int64(); err == nil && i >= 0 {
			return i, true
		}
		if f, err := v.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return f, true
		}
		return nil, false
	default:
		return nil, false
	}
}

func toExactInt(val any) (int, bool) {
	switch v := val.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		if v < math.MinInt || v > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, false
		}
		return int(v), true
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

var (
	registeredErrorsMu sync.RWMutex
	registeredErrors   = map[string][]error{}
)

// RegisterErrorKind 登记业务包的哨兵错误，使 ClassifyError 对 errors.Is 命中它们的错误返回 kind。
// 业务包在 init 中调用，telemetry 因此无需反向 import 业务包。
// 目前只支持 ErrorNotFound 与 ErrorInvalidArg，判定顺序与 ClassifyError 中对应分支一致。
func RegisterErrorKind(kind string, errs ...error) {
	if kind != ErrorNotFound && kind != ErrorInvalidArg {
		panic("telemetry: unsupported error kind " + kind)
	}
	registeredErrorsMu.Lock()
	defer registeredErrorsMu.Unlock()
	registeredErrors[kind] = append(registeredErrors[kind], errs...)
}

func isRegisteredError(err error, kind string) bool {
	registeredErrorsMu.RLock()
	defer registeredErrorsMu.RUnlock()
	for _, target := range registeredErrors[kind] {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// ClassifyError 将任意错误映射为固定枚举之一：
// canceled / timeout / upstream_4xx / upstream_5xx / network / parse_error / invalid_arg / not_found / other。
// err 为 nil 时返回空字符串。该函数绝不返回原始 err.Error() 文本。
func ClassifyError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return ErrorCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ErrorTimeout
	}

	msg := strings.ToLower(err.Error())

	// HTTP 状态码优先于文本中的 "timeout" 判定，避免 "HTTP 504 Gateway Timeout" 被误归类为本地超时。
	if kind := classifyHTTPStatus(err, msg); kind != "" {
		return kind
	}

	if strings.Contains(msg, "context canceled") {
		return ErrorCanceled
	}
	if strings.Contains(msg, "context deadline exceeded") ||
		strings.Contains(msg, "client.timeout") ||
		strings.Contains(msg, "i/o timeout") ||
		strings.Contains(msg, "timeout") ||
		strings.Contains(msg, "超时") {
		return ErrorTimeout
	}

	var (
		urlErr  *url.Error
		opErr   *net.OpError
		dnsErr  *net.DNSError
		addrErr *net.AddrError
	)
	if errors.As(err, &urlErr) || errors.As(err, &opErr) || errors.As(err, &dnsErr) || errors.As(err, &addrErr) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return ErrorNetwork
	}

	if errors.Is(err, os.ErrNotExist) || isRegisteredError(err, ErrorNotFound) ||
		strings.Contains(msg, "未找到") || strings.Contains(msg, "不存在") || strings.Contains(msg, "not found") {
		return ErrorNotFound
	}

	var (
		syntaxErr        *json.SyntaxError
		unmarshalTypeErr *json.UnmarshalTypeError
	)
	if errors.As(err, &syntaxErr) || errors.As(err, &unmarshalTypeErr) {
		return ErrorParse
	}

	if isRegisteredError(err, ErrorInvalidArg) || isInvalidArgMessage(msg) {
		return ErrorInvalidArg
	}

	var (
		numErr       *strconv.NumError
		timeParseErr *time.ParseError
	)
	if errors.As(err, &numErr) || errors.As(err, &timeParseErr) ||
		strings.Contains(msg, "parse") || strings.Contains(msg, "unmarshal") ||
		strings.Contains(msg, "decode") || strings.Contains(msg, "解析") {
		return ErrorParse
	}

	return ErrorOther
}

func classifyHTTPStatus(err error, lowerMsg string) string {
	type httpStatusCoder interface {
		HTTPStatus() int
	}
	type statusCoder interface {
		StatusCode() int
	}
	var hsc httpStatusCoder
	if errors.As(err, &hsc) {
		return mapHTTPStatus(hsc.HTTPStatus())
	}
	var sc statusCoder
	if errors.As(err, &sc) {
		return mapHTTPStatus(sc.StatusCode())
	}
	if m := httpStatusPattern.FindStringSubmatch(lowerMsg); len(m) == 2 {
		if code, convErr := strconv.Atoi(m[1]); convErr == nil {
			return mapHTTPStatus(code)
		}
	}
	return ""
}

func mapHTTPStatus(code int) string {
	switch {
	case code >= 400 && code < 500:
		return ErrorUpstream4xx
	case code >= 500 && code < 600:
		return ErrorUpstream5xx
	default:
		return ""
	}
}

func isInvalidArgMessage(lowerMsg string) bool {
	indicators := []string{
		"unknown command",
		"unknown flag",
		"unknown shorthand flag",
		"flag needs an argument",
		"invalid argument",
		"accepts ",
		"requires at least",
		"requires at most",
		"invalid time range",
		"没有配置项",
		"无效",
		"须为",
		"不能为空",
		"晚于",
	}
	for _, s := range indicators {
		if strings.Contains(lowerMsg, s) {
			return true
		}
	}
	return false
}
