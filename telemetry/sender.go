package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
	"github.com/alwqx/sec/version"
	"github.com/alwqx/sec/watchlist"
	"github.com/gofrs/flock"
)

// Endpoint 是事件上报端点，默认空字符串（本地开发与第三方自编译版本绝不发包）。
// 仅由 Release CI 通过 -ldflags "-X github.com/alwqx/sec/telemetry.Endpoint=https://telemetry.alwq.xyz/v1/events" 注入。
var Endpoint string

const (
	// FlushMetaFileName 记录最近一次尝试上报的时间，用于后台触发的时间间隔判定。
	FlushMetaFileName = "flush.meta"
	// flushLockFileName 是独立的发送锁文件，并发进程拿不到锁时立即退出，避免重复上报。
	flushLockFileName = "flush.lock"

	// DefaultBatchMaxEvents 是单批最多上报的事件条数（与接收端 MAX_EVENTS 一致）。
	DefaultBatchMaxEvents = 50
	// DefaultBatchMaxBytes 是单批请求体的最大字节数（60 KB，低于接收端 64 KB 上限）。
	DefaultBatchMaxBytes = 60 * 1024
	// DefaultRequestTimeout 是单次上报请求超时，不做长阻塞重试。
	DefaultRequestTimeout = 3 * time.Second
	// DefaultMaxBatchesPerFlush 限制单次 Flush 最多发送的批次数（50 × 10 = 500 条，覆盖整个队列上限）。
	DefaultMaxBatchesPerFlush = 10
	// DefaultFlushQueueThreshold 是触发后台上报的队列积压条数阈值。
	DefaultFlushQueueThreshold = 10
	// DefaultFlushInterval 是距上次尝试上报后再次触发后台上报的时间间隔。
	DefaultFlushInterval = 10 * time.Minute
	// DefaultFlushMinInterval 是两次上报尝试之间的最小间隔：积压达到阈值时也至少间隔 1 分钟，
	// 避免离线或被限流（429）时每条命令都拉起子进程立即重试。
	DefaultFlushMinInterval = time.Minute

	SkipNoEndpoint = "no_endpoint"
	SkipDevBuild   = "dev_build"
	SkipDisabled   = "disabled"
	SkipLocked     = "locked"
	SkipEmpty      = "empty"
)

// ErrUploadRejected 表示接收端返回非 2xx 状态码。
var ErrUploadRejected = errors.New("telemetry 上报被接收端拒绝")

// FlushResult 汇总一次 Flush 的结果，便于测试与 debug 日志；不包含任何事件内容。
type FlushResult struct {
	Sent    int    `json:"sent"`
	Dropped int    `json:"dropped"`
	Batches int    `json:"batches"`
	Skipped string `json:"skipped,omitempty"`
}

// flushMeta 是 ~/.sec/telemetry/flush.meta 的内容。
type flushMeta struct {
	LastAttemptAt string `json:"last_attempt_at"`
}

// wireEvent 是与 telemetry.alwq.xyz/v1/events 约定的单条事件协议。
// install_id 在发送时按当前 state.json 附加；reset-id 会在同一队列锁内清空待发队列，避免旧事件挂到新标识上。
type wireEvent struct {
	EventID    string         `json:"event_id"`
	InstallID  string         `json:"install_id"`
	Event      EventName      `json:"event"`
	Surface    Surface        `json:"surface"`
	AppVersion string         `json:"app_version"`
	OS         string         `json:"os"`
	Arch       string         `json:"arch"`
	IsTTY      bool           `json:"is_tty"`
	Timestamp  string         `json:"timestamp"`
	Props      map[string]any `json:"props,omitempty"`
}

type wirePayload struct {
	Events []wireEvent `json:"events"`
}

func (s *Store) endpoint() string {
	if s.Endpoint != nil {
		return strings.TrimSpace(*s.Endpoint)
	}
	return strings.TrimSpace(Endpoint)
}

func (s *Store) buildVersion() string {
	if s.Version != nil {
		return strings.TrimSpace(*s.Version)
	}
	return strings.TrimSpace(version.Version)
}

func (s *Store) httpClient() *http.Client {
	if s.HTTPClient != nil {
		return s.HTTPClient
	}
	return &http.Client{
		Timeout: s.requestTimeout(),
		// 不跟随重定向：默认客户端会把 301/302/303 的 POST 改成无 body 的 GET，落地页 200 会被误判为已送达。
		// 3xx 直接作为非 2xx 处理，保留队列下次补发。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Store) requestTimeout() time.Duration {
	if s.RequestTimeout > 0 {
		return s.RequestTimeout
	}
	return DefaultRequestTimeout
}

func (s *Store) batchMaxEvents() int {
	if s.BatchMaxEvents > 0 {
		return s.BatchMaxEvents
	}
	return DefaultBatchMaxEvents
}

func (s *Store) batchMaxBytes() int {
	if s.BatchMaxBytes > 0 {
		return s.BatchMaxBytes
	}
	return DefaultBatchMaxBytes
}

func (s *Store) flushThreshold() int {
	if s.FlushQueueThreshold > 0 {
		return s.FlushQueueThreshold
	}
	return DefaultFlushQueueThreshold
}

func (s *Store) flushInterval() time.Duration {
	if s.FlushInterval > 0 {
		return s.FlushInterval
	}
	return DefaultFlushInterval
}

func (s *Store) flushMinInterval() time.Duration {
	if s.FlushMinInterval > 0 {
		return s.FlushMinInterval
	}
	return DefaultFlushMinInterval
}

func (s *Store) FlushMetaPath() string { return filepath.Join(s.Dir, FlushMetaFileName) }
func (s *Store) flushLockPath() string { return filepath.Join(s.Dir, flushLockFileName) }

// UploadSkipReason 返回构建层面的硬门控原因：未注入 Endpoint 或本地开发构建（version 为空或 dev）一律不发包。
func (s *Store) UploadSkipReason() string {
	if s.endpoint() == "" {
		return SkipNoEndpoint
	}
	if v := s.buildVersion(); v == "" || v == "dev" {
		return SkipDevBuild
	}
	return ""
}

// Flush 把本地队列中的事件分批上报到 Endpoint：
//   - 构建门控（未注入 Endpoint、dev 版本）、环境变量或 state.json 关闭时直接跳过，不发任何网络请求；
//   - 独立发送锁非阻塞 TryLock，拿不到锁立即返回，避免并发进程重复上报；
//   - 单批 ≤ 50 条且请求体 ≤ 60 KB，单次请求超时 ≤ 3s，不做阻塞重试；
//   - 收到 2xx 后在队列锁内按 event_id 原子移除已发送条目；网络失败或 5xx/408/429 等保留条目下次补发；
//     400/413/422 表示批次内容被接收端永久拒绝，丢弃该批避免队首长期阻塞后续上报。
//
// 全程不向 stdout/stderr 输出，仅以 slog.Debug 记录。
func (s *Store) Flush(ctx context.Context) (FlushResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var res FlushResult
	if reason := s.UploadSkipReason(); reason != "" {
		res.Skipped = reason
		return res, nil
	}
	if envName, _ := EnvDisableReason(s.getenv); envName != "" {
		res.Skipped = SkipDisabled
		return res, nil
	}

	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return res, err
	}
	sendLock := flock.New(s.flushLockPath())
	locked, err := sendLock.TryLock()
	if err != nil {
		_ = sendLock.Close()
		return res, err
	}
	if !locked {
		_ = sendLock.Close()
		res.Skipped = SkipLocked
		return res, nil
	}
	defer func() { _ = sendLock.Unlock(); _ = sendLock.Close() }()

	s.writeFlushMeta(ctx)

	for res.Batches < DefaultMaxBatchesPerFlush {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		batch, ids, body, enabled, err := s.nextBatch(ctx)
		if err != nil {
			return res, err
		}
		if !enabled {
			res.Skipped = SkipDisabled
			return res, nil
		}
		if len(batch) == 0 {
			if res.Batches == 0 {
				res.Skipped = SkipEmpty
			}
			return res, nil
		}
		res.Batches++
		status, err := s.post(ctx, body)
		switch {
		case err != nil:
			slog.DebugContext(ctx, "埋点上报失败，保留队列下次补发", "error", err)
			return res, err
		case status >= 200 && status < 300:
			if err := s.removeEvents(ctx, ids); err != nil {
				slog.DebugContext(ctx, "截断已上报埋点事件失败", "error", err)
				return res, err
			}
			res.Sent += len(batch)
		case status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge || status == http.StatusUnprocessableEntity:
			if err := s.removeEvents(ctx, ids); err != nil {
				return res, err
			}
			res.Dropped += len(batch)
			slog.DebugContext(ctx, "埋点批次被接收端永久拒绝，已丢弃", "status", status, "count", len(batch))
		default:
			err := fmt.Errorf("%w：HTTP %d", ErrUploadRejected, status)
			slog.DebugContext(ctx, "埋点上报未成功，保留队列下次补发", "status", status)
			return res, err
		}
	}
	return res, nil
}

// nextBatch 在队列锁内读取队首批次，并在同一把锁内读取当前 install_id，
// 与 ResetInstallID（同样先持队列锁再改 state 并清空队列）串行，保证事件与标识的对应关系。
func (s *Store) nextBatch(ctx context.Context) (batch []wireEvent, ids map[string]bool, body []byte, enabled bool, err error) {
	queuePath := s.QueuePath()
	if _, statErr := os.Stat(queuePath); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, nil, nil, s.Enabled(ctx), nil
		}
		return nil, nil, nil, false, statErr
	}
	lockCtx, cancel := s.writeLockContext(ctx)
	defer cancel()
	unlock, err := watchlist.FileLock(lockCtx, queuePath)
	if err != nil {
		return nil, nil, nil, false, err
	}
	defer unlock()

	if envName, _ := EnvDisableReason(s.getenv); envName != "" {
		return nil, nil, nil, false, nil
	}
	// 默认开启：state.json 缺失时在状态锁内二次确认并原子初始化；已存在（含并发写入的 enabled=false）则严格尊重。
	st, _, err := s.ensureStateLocked(lockCtx)
	if err != nil || !st.Enabled || !isValidUUIDv4(st.InstallID) {
		return nil, nil, nil, false, nil
	}

	cutoff := s.now().UTC().Add(-s.queueTTL())
	lines, err := readValidQueueLines(queuePath, cutoff)
	if err != nil {
		return nil, nil, nil, true, err
	}

	// 本地开发构建（app_version=dev）入队的事件只用于本地审计，绝不随正式版上报：发送前从队列移除，
	// 避免开发调试或跑单测产生的事件污染线上数据，也避免它们堵在队首。
	devIDs := make(map[string]bool)
	kept := lines[:0:0]
	for _, line := range lines {
		if line.event.AppVersion == "dev" {
			devIDs[line.event.EventID] = true
			continue
		}
		kept = append(kept, line)
	}
	if len(devIDs) > 0 {
		if err := s.removeEventsLocked(queuePath, devIDs, cutoff); err != nil {
			return nil, nil, nil, true, err
		}
	}
	lines = kept

	maxEvents, maxBytes := s.batchMaxEvents(), s.batchMaxBytes()
	ids = make(map[string]bool)
	for _, line := range lines {
		if len(batch) >= maxEvents {
			break
		}
		ev := line.event
		candidate := append(batch, wireEvent{
			EventID:    ev.EventID,
			InstallID:  st.InstallID,
			Event:      ev.Event,
			Surface:    ev.Surface,
			AppVersion: ev.AppVersion,
			OS:         ev.OS,
			Arch:       ev.Arch,
			IsTTY:      ev.IsTTY,
			Timestamp:  ev.Timestamp,
			Props:      ev.Props,
		})
		encoded, encErr := encodePayload(candidate)
		if encErr != nil {
			return nil, nil, nil, true, encErr
		}
		if len(encoded) > maxBytes {
			if len(batch) == 0 {
				// 单条事件超过批次上限（正常白名单事件不可能出现），丢弃以免永久阻塞队首。
				_ = s.removeEventsLocked(queuePath, map[string]bool{ev.EventID: true}, cutoff)
				continue
			}
			break
		}
		batch = candidate
		body = encoded
		ids[ev.EventID] = true
	}
	return batch, ids, body, true, nil
}

func encodePayload(events []wireEvent) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(wirePayload{Events: events}); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (s *Store) post(ctx context.Context, body []byte) (int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, s.requestTimeout())
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, s.endpoint(), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", utils.UserAgent())
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	return resp.StatusCode, nil
}

// removeEvents 在队列锁内重新读取队列并移除指定 event_id，保留发送期间新追加的事件。
func (s *Store) removeEvents(ctx context.Context, ids map[string]bool) error {
	queuePath := s.QueuePath()
	lockCtx, cancel := s.writeLockContext(ctx)
	defer cancel()
	unlock, err := watchlist.FileLock(lockCtx, queuePath)
	if err != nil {
		return err
	}
	defer unlock()
	return s.removeEventsLocked(queuePath, ids, s.now().UTC().Add(-s.queueTTL()))
}

func (s *Store) removeEventsLocked(queuePath string, ids map[string]bool, cutoff time.Time) error {
	lines, err := readValidQueueLines(queuePath, cutoff)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, line := range lines {
		if ids[line.event.EventID] {
			continue
		}
		buf.Write(line.raw)
	}
	if buf.Len() == 0 {
		if err := os.Remove(queuePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return watchlist.AtomicWrite(queuePath, buf.Bytes())
}

func (s *Store) readFlushMeta() (time.Time, bool) {
	data, err := os.ReadFile(s.FlushMetaPath())
	if err != nil {
		return time.Time{}, false
	}
	var meta flushMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, meta.LastAttemptAt)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

func (s *Store) writeFlushMeta(ctx context.Context) {
	data, err := json.Marshal(flushMeta{LastAttemptAt: s.now().UTC().Format(time.RFC3339)})
	if err != nil {
		return
	}
	if err := watchlist.AtomicWrite(s.FlushMetaPath(), append(data, '\n')); err != nil {
		slog.DebugContext(ctx, "写入埋点 flush.meta 失败", "error", err)
	}
}

// FlushDue 判断是否应触发一次上报：构建门控与开关均允许、队列非空，距上次尝试至少 1 分钟（失败退避），
// 且积压达到阈值（默认 ≥ 10 条）或距上次尝试上报超过间隔（默认 ≥ 10 分钟）；无 flush.meta 记录视为已到期。
func (s *Store) FlushDue(ctx context.Context) bool {
	if s.UploadSkipReason() != "" {
		return false
	}
	if !s.enabledForRecord(ctx) {
		return false
	}
	events, err := s.Inspect(ctx)
	if err != nil || len(events) == 0 {
		return false
	}
	last, ok := s.readFlushMeta()
	if !ok {
		return true
	}
	elapsed := s.now().Sub(last)
	if elapsed < 0 {
		// 系统时钟回拨导致 flush.meta 时间晚于当前时间：视为已到期，避免上报暂停到事件过期。
		return true
	}
	if elapsed < s.flushMinInterval() {
		return false
	}
	return len(events) >= s.flushThreshold() || elapsed >= s.flushInterval()
}

// SpawnFlushIfNeeded 在需要上报时拉起脱离进程组的隐藏子命令 `sec telemetry flush` 并立即返回，主命令零等待退出。
// 拉起前先写入 flush.meta，避免短时间内并发 CLI 进程重复拉起。仅适用于 sec CLI 二进制
// （Desktop / Web / MCP 等长驻进程应在进程内调用 Flush）。所有失败静默返回。
func (s *Store) SpawnFlushIfNeeded(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if !s.FlushDue(ctx) {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		slog.DebugContext(ctx, "定位 sec 可执行文件失败", "error", err)
		return false
	}
	s.writeFlushMeta(ctx)
	if err := startDetached(exe, []string{"telemetry", "flush"}); err != nil {
		slog.DebugContext(ctx, "拉起后台埋点上报失败", "error", err)
		return false
	}
	return true
}

// Flush 使用默认存储目录执行一次上报。
func Flush(ctx context.Context) (FlushResult, error) {
	store, err := DefaultStore()
	if err != nil {
		return FlushResult{}, err
	}
	return store.Flush(ctx)
}

// FlushIfDue 供长驻进程（MCP、Desktop、Web）在进程内按阈值/间隔触发上报。
func FlushIfDue(ctx context.Context) (FlushResult, error) {
	store, err := DefaultStore()
	if err != nil {
		return FlushResult{}, err
	}
	if !store.FlushDue(ctx) {
		return FlushResult{Skipped: SkipEmpty}, nil
	}
	return store.Flush(ctx)
}

// SpawnFlushIfNeeded 使用默认存储目录判定并在需要时拉起后台上报子进程。
func SpawnFlushIfNeeded(ctx context.Context) bool {
	if reason := (&Store{}).UploadSkipReason(); reason != "" {
		return false
	}
	if envName, _ := EnvDisableReason(os.Getenv); envName != "" {
		return false
	}
	store, err := DefaultStore()
	if err != nil {
		return false
	}
	return store.SpawnFlushIfNeeded(ctx)
}
