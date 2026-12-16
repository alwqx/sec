// Package telemetry 提供 sec 客户端埋点的纯本地底座：独立状态文件（Fail-Closed）、
// 环境变量优先级判定、白名单事件 Schema 与强脱敏，以及并发安全的本地有界队列。
// 采集默认开启（Opt-out）：state.json 缺失时视为开启，首次 Record / Flush 时在文件锁内原子初始化；
// 用户随时可通过 `sec config telemetry off` 或环境变量关闭，state.json 存在但损坏、加锁超时时仍 Fail-Closed。
// 网络上报仅在 Release 构建注入 Endpoint 后由 Flush 执行（见 sender.go），本包不读写 ~/.sec/config.json。
package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alwqx/sec/watchlist"
)

const (
	StateFileName = "state.json"
	QueueFileName = "queue.jsonl"

	EnvDoNotTrack = "DO_NOT_TRACK"
	EnvTelemetry  = "SEC_TELEMETRY"
	EnvCI         = "CI"

	ReasonEnvDoNotTrack  = "env:DO_NOT_TRACK"
	ReasonEnvTelemetry   = "env:SEC_TELEMETRY"
	ReasonEnvCI          = "env:CI"
	ReasonConfigDisabled = "config_disabled"
	ReasonStateError     = "state_error"

	defaultReadLockTimeout   = 2 * time.Second
	defaultWriteLockTimeout  = 5 * time.Second
	defaultRecordLockTimeout = 300 * time.Millisecond
)

var (
	// ErrInvalidState 表示 state.json 损坏或包含非法字段；读取时按 Fail-Closed 视为关闭。
	ErrInvalidState = errors.New("telemetry 状态文件无效")
)

// State 是持久化在 ~/.sec/telemetry/state.json 中的独立状态。
// 与 ~/.sec/config.json 完全隔离，避免旧版 CLI/Desktop 保存配置时静默丢失字段。
type State struct {
	Enabled   bool   `json:"enabled"`
	InstallID string `json:"install_id"`
	UpdatedAt string `json:"updated_at"`
}

// StatusInfo 描述当前埋点开关的生效状态、配置值、环境变量覆盖原因及本地队列情况。
// StateExists=false 表示尚未生成 state.json，此时按默认开启（Opt-out）处理。
type StatusInfo struct {
	Enabled        bool   `json:"enabled"`
	ConfigEnabled  bool   `json:"config_enabled"`
	StateExists    bool   `json:"state_exists"`
	DisabledByEnv  string `json:"disabled_by_env,omitempty"`
	DisabledReason string `json:"disabled_reason,omitempty"`
	StatePath      string `json:"state_path"`
	QueuePath      string `json:"queue_path"`
	QueueCount     int    `json:"queue_count"`
	InstallID      string `json:"install_id"`
	UpdatedAt      string `json:"updated_at,omitempty"`
	StateError     string `json:"state_error,omitempty"`
	QueueError     string `json:"queue_error,omitempty"`
}

// Store 管理指定目录下的 telemetry 状态文件与本地事件队列。
// 零值不可直接使用，请通过 DefaultStore 或 NewStore 构造。
type Store struct {
	Dir               string
	Getenv            func(string) string
	Now               func() time.Time
	MaxQueueEvents    int
	MaxQueueBytes     int
	QueueTTL          time.Duration
	ReadLockTimeout   time.Duration
	WriteLockTimeout  time.Duration
	RecordLockTimeout time.Duration

	// 以下字段控制异步上报（见 sender.go），零值使用默认值；Endpoint/Version 为 nil 时读取包级 Endpoint 与 version.Version，便于测试覆盖构建门控。
	Endpoint            *string
	Version             *string
	HTTPClient          *http.Client
	RequestTimeout      time.Duration
	BatchMaxEvents      int
	BatchMaxBytes       int
	FlushQueueThreshold int
	FlushInterval       time.Duration
	FlushMinInterval    time.Duration
}

// NewStore 创建指向自定义目录的 Store，便于单元测试隔离目录、时钟与环境变量。
func NewStore(dir string) *Store {
	return &Store{
		Dir:               dir,
		Getenv:            os.Getenv,
		Now:               time.Now,
		MaxQueueEvents:    DefaultMaxQueueEvents,
		MaxQueueBytes:     DefaultMaxQueueBytes,
		QueueTTL:          DefaultQueueTTL,
		ReadLockTimeout:   defaultReadLockTimeout,
		WriteLockTimeout:  defaultWriteLockTimeout,
		RecordLockTimeout: defaultRecordLockTimeout,
	}
}

// DefaultDir 返回默认目录 ~/.sec/telemetry，不主动创建目录。
func DefaultDir() (string, error) {
	home, err := userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sec", "telemetry"), nil
}

// userHomeDir 优先使用 os.UserHomeDir（Unix 读 HOME，Windows 读 USERPROFILE），
// 缺失时依次回退 USERPROFILE 与 HOME，兼顾跨平台环境与测试隔离。
func userHomeDir() (string, error) {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return home, nil
	}
	if home := strings.TrimSpace(os.Getenv("USERPROFILE")); home != "" {
		return home, nil
	}
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}

// DefaultStore 返回指向 ~/.sec/telemetry 的默认 Store。
func DefaultStore() (*Store, error) {
	dir, err := DefaultDir()
	if err != nil {
		return nil, err
	}
	return NewStore(dir), nil
}

// StatePath 返回默认状态文件路径 ~/.sec/telemetry/state.json。
func StatePath() (string, error) {
	dir, err := DefaultDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, StateFileName), nil
}

// QueuePath 返回默认本地队列路径 ~/.sec/telemetry/queue.jsonl。
func QueuePath() (string, error) {
	dir, err := DefaultDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, QueueFileName), nil
}

func (s *Store) StatePath() string { return filepath.Join(s.Dir, StateFileName) }
func (s *Store) QueuePath() string { return filepath.Join(s.Dir, QueueFileName) }

func (s *Store) getenv(key string) string {
	if s.Getenv != nil {
		return s.Getenv(key)
	}
	return os.Getenv(key)
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) readLockContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := s.ReadLockTimeout
	if timeout <= 0 {
		timeout = defaultReadLockTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

func (s *Store) writeLockContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := s.WriteLockTimeout
	if timeout <= 0 {
		timeout = defaultWriteLockTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

func (s *Store) recordLockContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := s.RecordLockTimeout
	if timeout <= 0 {
		timeout = defaultRecordLockTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

// EnvDisableReason 按优先级检查强制关闭埋点的环境变量：
//  1. DO_NOT_TRACK：非空且非 "0"/"false"（遵循 consoledonottrack 规范）
//  2. SEC_TELEMETRY："0" / "false" / "off" / "no"（忽略大小写与首尾空白）
//  3. CI："1" / "true"（忽略大小写与首尾空白）
//
// 环境变量仅用于强制关闭，绝不强制开启埋点。
func EnvDisableReason(getenv func(string) string) (envName, reason string) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if v := strings.ToLower(strings.TrimSpace(getenv(EnvDoNotTrack))); v != "" && v != "0" && v != "false" {
		return EnvDoNotTrack, ReasonEnvDoNotTrack
	}
	if v := strings.ToLower(strings.TrimSpace(getenv(EnvTelemetry))); v == "0" || v == "false" || v == "off" || v == "no" {
		return EnvTelemetry, ReasonEnvTelemetry
	}
	if v := strings.ToLower(strings.TrimSpace(getenv(EnvCI))); v == "1" || v == "true" {
		return EnvCI, ReasonEnvCI
	}
	return "", ""
}

// decodeState 严格解析并校验 state.json：拒绝非对象、大小写变体或重复键、未知字段、尾随垃圾、非法 UUID 或非法时间戳。
func decodeState(data []byte) (State, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return State{}, fmt.Errorf("%w：不是有效的 JSON 对象", ErrInvalidState)
	}
	if err := validateExactStateKeys(trimmed); err != nil {
		return State{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var st State
	if err := dec.Decode(&st); err != nil {
		return State{}, fmt.Errorf("%w：%v", ErrInvalidState, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return State{}, fmt.Errorf("%w：包含多余内容", ErrInvalidState)
	}
	if st.InstallID != "" && !isValidUUIDv4(st.InstallID) {
		return State{}, fmt.Errorf("%w：install_id 不是有效的 UUID v4", ErrInvalidState)
	}
	if st.Enabled && st.InstallID == "" {
		return State{}, fmt.Errorf("%w：开启状态缺少有效的 install_id", ErrInvalidState)
	}
	if st.UpdatedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, st.UpdatedAt); err != nil {
			return State{}, fmt.Errorf("%w：updated_at 不是有效的 RFC3339 时间", ErrInvalidState)
		}
	}
	return st, nil
}

// validateExactStateKeys 逐个扫描顶层对象键名，确保仅出现精确小写的允许字段且不重复，
// 避免 encoding/json 忽略大小写导致 {"enabled":false,"ENABLED":true} 覆盖关闭状态。
func validateExactStateKeys(trimmed []byte) error {
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w：%v", ErrInvalidState, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("%w：不是有效的 JSON 对象", ErrInvalidState)
	}
	seen := make(map[string]bool, 3)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%w：%v", ErrInvalidState, err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("%w：JSON 键名无效", ErrInvalidState)
		}
		switch key {
		case "enabled", "install_id", "updated_at":
		default:
			return fmt.Errorf("%w：包含不允许的字段 %q", ErrInvalidState, key)
		}
		if seen[key] {
			return fmt.Errorf("%w：包含重复字段 %q", ErrInvalidState, key)
		}
		seen[key] = true
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return fmt.Errorf("%w：%v", ErrInvalidState, err)
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w：%v", ErrInvalidState, err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return fmt.Errorf("%w：JSON 对象未正确闭合", ErrInvalidState)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w：包含多余内容", ErrInvalidState)
	}
	return nil
}

// readState 在状态文件存在时加锁读取并校验；不存在时返回 exists=false 且不创建目录或锁文件。
func (s *Store) readState(ctx context.Context) (st State, exists bool, err error) {
	lockCtx, cancel := s.readLockContext(ctx)
	defer cancel()
	return s.readStateLockedCtx(lockCtx)
}

func (s *Store) readStateLockedCtx(lockCtx context.Context) (st State, exists bool, err error) {
	path := s.StatePath()
	if _, statErr := os.Stat(path); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return State{}, false, nil
		}
		return State{}, false, statErr
	}
	unlock, err := watchlist.FileLock(lockCtx, path)
	if err != nil {
		return State{}, true, err
	}
	defer unlock()

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{}, false, nil
		}
		return State{}, true, err
	}
	st, err = decodeState(data)
	if err != nil {
		return State{}, true, err
	}
	return st, true, nil
}

// effectiveEnabled 把一次状态读取结果折算为是否生效：读取失败（损坏、非法字段、加锁超时等）Fail-Closed 关闭；
// 文件缺失按默认开启（Opt-out）处理；否则以文件中的 enabled 为准。
func effectiveEnabled(st State, exists bool, err error) bool {
	if err != nil {
		return false
	}
	if !exists {
		return true
	}
	return st.Enabled
}

// enabledForRecord 使用 Record 专属短超时只读判定开关状态（不写盘），避免锁竞争拖慢主流程。
func (s *Store) enabledForRecord(ctx context.Context) bool {
	if envName, _ := EnvDisableReason(s.getenv); envName != "" {
		return false
	}
	lockCtx, cancel := s.recordLockContext(ctx)
	defer cancel()
	return effectiveEnabled(s.readStateLockedCtx(lockCtx))
}

// ensureStateLocked 在 state.json 文件锁内读取状态；若文件仍不存在（二次确认），原子创建
// {enabled: true, install_id: 随机 UUID v4, updated_at: now} 并返回 created=true。
// 文件已存在时严格以其内容为准（包括并发进程刚写入的 enabled=false），绝不覆盖；
// 文件损坏、非法或加锁超时返回错误，调用方据此 Fail-Closed。调用方须已检查环境变量。
func (s *Store) ensureStateLocked(lockCtx context.Context) (st State, created bool, err error) {
	path := s.StatePath()
	unlock, err := watchlist.FileLock(lockCtx, path)
	if err != nil {
		return State{}, false, err
	}
	defer unlock()

	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		st, err = decodeState(data)
		if err != nil {
			return State{}, false, err
		}
		return st, false, nil
	case !errors.Is(err, os.ErrNotExist):
		return State{}, false, err
	}

	id, err := newUUIDv4()
	if err != nil {
		return State{}, false, err
	}
	st = State{Enabled: true, InstallID: id, UpdatedAt: s.now().UTC().Format(time.RFC3339)}
	if err := writeStateLocked(path, st); err != nil {
		return State{}, false, err
	}
	return st, true, nil
}

// Enabled 判断当前埋点是否生效（只读，不创建目录或文件）。state.json 缺失时按默认开启处理；
// 遵循 Fail-Closed：环境变量强制关闭、JSON 损坏、字段非法、读取失败或加锁超时，一律返回 false。
func (s *Store) Enabled(ctx context.Context) bool {
	if envName, _ := EnvDisableReason(s.getenv); envName != "" {
		return false
	}
	return effectiveEnabled(s.readState(ctx))
}

// Status 返回当前埋点的完整结构化状态（只读，不创建目录或文件；state.json 缺失时按默认开启展示）。
func (s *Store) Status(ctx context.Context) StatusInfo {
	info := StatusInfo{
		StatePath: s.StatePath(),
		QueuePath: s.QueuePath(),
	}
	envName, envReason := EnvDisableReason(s.getenv)
	info.DisabledByEnv = envName

	st, exists, err := s.readState(ctx)
	switch {
	case err != nil:
		info.ConfigEnabled = false
		info.StateError = safeStateErrorText(err)
	case !exists:
		info.ConfigEnabled = true
	default:
		info.StateExists = true
		info.ConfigEnabled = st.Enabled
		info.InstallID = st.InstallID
		info.UpdatedAt = st.UpdatedAt
	}

	switch {
	case envName != "":
		info.Enabled = false
		info.DisabledReason = envReason
	case err != nil:
		info.Enabled = false
		info.DisabledReason = ReasonStateError
	case exists && !st.Enabled:
		info.Enabled = false
		info.DisabledReason = ReasonConfigDisabled
	default:
		info.Enabled = true
	}

	if events, inspectErr := s.Inspect(ctx); inspectErr == nil {
		info.QueueCount = len(events)
	} else {
		info.QueueError = safeQueueErrorText(inspectErr)
	}
	return info
}

func safeQueueErrorText(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "本地队列加锁超时，无法统计条数"
	default:
		return "本地队列读取失败，无法统计条数"
	}
}

func safeStateErrorText(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "状态文件加锁超时，已按 Fail-Closed 规则关闭"
	case errors.Is(err, ErrInvalidState):
		return "状态文件损坏或包含非法字段，已按 Fail-Closed 规则关闭"
	default:
		return "状态文件读取失败，已按 Fail-Closed 规则关闭"
	}
}

// SetEnabled 更新 ~/.sec/telemetry/state.json 中的开关状态。
// 若原文件损坏或缺失，直接以有效状态覆盖；开启时若无有效 install_id 则自动生成新 UUID v4。
func (s *Store) SetEnabled(ctx context.Context, enabled bool) (State, error) {
	path := s.StatePath()
	lockCtx, cancel := s.writeLockContext(ctx)
	defer cancel()
	unlock, err := watchlist.FileLock(lockCtx, path)
	if err != nil {
		return State{}, fmt.Errorf("锁定 telemetry 状态文件失败: %w", err)
	}
	defer unlock()

	var current State
	if data, readErr := os.ReadFile(path); readErr == nil {
		if parsed, parseErr := decodeState(data); parseErr == nil {
			current = parsed
		}
	}

	if enabled && !isValidUUIDv4(current.InstallID) {
		id, genErr := newUUIDv4()
		if genErr != nil {
			return State{}, genErr
		}
		current.InstallID = id
	}
	current.Enabled = enabled
	current.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	if err := writeStateLocked(path, current); err != nil {
		return State{}, err
	}
	return current, nil
}

// ResetInstallID 生成全新的随机 UUID v4 写入 state.json，并保留原有的开关状态
// （原文件缺失时按默认开启写入 enabled=true；原文件损坏则遵循 Fail-Closed 写入 enabled=false）。
// 由于队列事件本身不携带 install_id（上报时按当前标识附加），重置时会在同一把队列锁内清空待发队列，
// 确保重置前的旧事件不会以新标识上报。锁顺序与 Record / Flush 一致：先队列锁、后状态锁。
func (s *Store) ResetInstallID(ctx context.Context) (State, error) {
	path := s.StatePath()
	lockCtx, cancel := s.writeLockContext(ctx)
	defer cancel()
	queuePath := s.QueuePath()
	unlockQueue, err := watchlist.FileLock(lockCtx, queuePath)
	if err != nil {
		return State{}, fmt.Errorf("锁定埋点队列失败: %w", err)
	}
	defer unlockQueue()
	unlock, err := watchlist.FileLock(lockCtx, path)
	if err != nil {
		return State{}, fmt.Errorf("锁定 telemetry 状态文件失败: %w", err)
	}
	defer unlock()

	var current State
	if data, readErr := os.ReadFile(path); readErr == nil {
		if parsed, parseErr := decodeState(data); parseErr == nil {
			current = parsed
		}
	} else if errors.Is(readErr, os.ErrNotExist) {
		current.Enabled = true
	}

	oldID := current.InstallID
	newID, err := newUUIDv4()
	if err != nil {
		return State{}, err
	}
	for newID == oldID {
		newID, err = newUUIDv4()
		if err != nil {
			return State{}, err
		}
	}
	current.InstallID = newID
	current.UpdatedAt = s.now().UTC().Format(time.RFC3339)

	// 先清空队列、成功后再写入新标识：清空失败（如 Windows 上文件被占用）时保持旧标识，旧事件不会挂到新 ID 上。
	if err := os.Remove(queuePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return State{}, fmt.Errorf("清空埋点队列失败，未重置安装标识: %w", err)
	}
	if err := writeStateLocked(path, current); err != nil {
		return State{}, err
	}
	return current, nil
}

func writeStateLocked(path string, st State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return watchlist.AtomicWrite(path, append(data, '\n'))
}

// Enabled 判断默认存储目录与当前环境下的埋点开关是否生效。
func Enabled(ctx context.Context) bool {
	if envName, _ := EnvDisableReason(os.Getenv); envName != "" {
		return false
	}
	store, err := DefaultStore()
	if err != nil {
		return false
	}
	return store.Enabled(ctx)
}

// Status 返回默认存储目录与当前环境下的埋点状态。
func Status(ctx context.Context) StatusInfo {
	store, err := DefaultStore()
	if err != nil {
		envName, envReason := EnvDisableReason(os.Getenv)
		reason := envReason
		if reason == "" {
			reason = ReasonStateError
		}
		return StatusInfo{
			Enabled:        false,
			DisabledByEnv:  envName,
			DisabledReason: reason,
			StateError:     "无法定位用户目录，已按 Fail-Closed 规则关闭",
		}
	}
	return store.Status(ctx)
}

// SetEnabled 写入默认状态文件中的埋点开关。
func SetEnabled(ctx context.Context, enabled bool) (State, error) {
	store, err := DefaultStore()
	if err != nil {
		return State{}, err
	}
	return store.SetEnabled(ctx, enabled)
}

// ResetInstallID 重置默认状态文件中的随机 install_id。
func ResetInstallID(ctx context.Context) (State, error) {
	store, err := DefaultStore()
	if err != nil {
		return State{}, err
	}
	return store.ResetInstallID(ctx)
}
