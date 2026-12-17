package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/alwqx/sec/utils"
)

const (
	// DefaultMaxQueueEvents 是本地队列允许保留的最大事件条数，超出按 FIFO 丢弃最旧条目。
	DefaultMaxQueueEvents = 500
	// DefaultMaxQueueBytes 是本地队列文件的最大字节数（1 MiB），超出按 FIFO 丢弃最旧条目。
	DefaultMaxQueueBytes = 1 << 20
	// DefaultQueueTTL 是本地队列条目的最长保留时长，超过 7 天自动过滤丢弃。
	DefaultQueueTTL = 7 * 24 * time.Hour
)

func (s *Store) maxQueueEvents() int {
	if s.MaxQueueEvents > 0 {
		return s.MaxQueueEvents
	}
	return DefaultMaxQueueEvents
}

func (s *Store) maxQueueBytes() int {
	if s.MaxQueueBytes > 0 {
		return s.MaxQueueBytes
	}
	return DefaultMaxQueueBytes
}

func (s *Store) queueTTL() time.Duration {
	if s.QueueTTL > 0 {
		return s.QueueTTL
	}
	return DefaultQueueTTL
}

type queueLine struct {
	event Event
	raw   []byte // 经白名单复验并规范化后的单行 JSON，含末尾 '\n'
}

// Record 在埋点启用且事件通过白名单校验后，将其以并发安全的方式追加到本地有界队列。
// 写入时使用短锁超时（默认 300ms）避免拖慢主流程，在获取队列锁后会二次确认开关状态，
// 同时过滤过期与不合规条目，并按 FIFO 裁剪以满足条数（默认 500）与字节数（默认 1 MiB）上限。
// 所有失败仅以 debug 级别记录并返回错误，不向 stdout/stderr 输出噪音，也不影响主流程。
func (s *Store) Record(ctx context.Context, ev Event) error {
	_, err := s.RecordWithInit(ctx, ev)
	return err
}

// RecordWithInit 与 Record 相同，额外返回本次调用是否首次初始化了 state.json（默认开启语义下的首次落盘）。
// 调用方（如 CLI 交互终端）可据此向 stderr 打印一次性透明提示。
func (s *Store) RecordWithInit(ctx context.Context, ev Event) (initialized bool, err error) {
	return s.recordEvents(ctx, []Event{ev})
}

// RecordBatch 一次加锁、一次读写把多条事件追加到本地队列，语义与按顺序逐条调用 Record 等价：
// 白名单校验、Fail-Closed、等锁后二次确认开关、TTL/条数/字节裁剪与首次初始化 state.json 均保持不变。
// 未通过校验或超过单条字节上限的事件会被跳过（其余事件照常写入），对应错误合并后返回。
// 批内事件共用同一时刻补齐缺省的 timestamp，需要保留各自发生时间的调用方应自行填好 Timestamp。
func (s *Store) RecordBatch(ctx context.Context, events []Event) (initialized bool, err error) {
	return s.recordEvents(ctx, events)
}

// 队列文件读写入口，测试可替换以统计读写次数。
var (
	readQueueFile  = os.ReadFile
	writeQueueFile = utils.AtomicWrite
)

func (s *Store) recordEvents(ctx context.Context, events []Event) (initialized bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(events) == 0 || !s.enabledForRecord(ctx) {
		return false, nil
	}
	now := s.now().UTC()
	maxBytes := s.maxQueueBytes()
	incoming := make([]queueLine, 0, len(events))
	var rejected []error
	for _, ev := range events {
		line, err := prepareQueueLine(ctx, ev, now, maxBytes)
		if err != nil {
			rejected = append(rejected, err)
			continue
		}
		incoming = append(incoming, line)
	}
	rejectErr := joinErrors(rejected)
	if len(incoming) == 0 {
		return false, rejectErr
	}

	queuePath := s.QueuePath()
	lockCtx, cancel := s.recordLockContext(ctx)
	defer cancel()
	unlock, err := utils.FileLock(lockCtx, queuePath)
	if err != nil {
		slog.DebugContext(ctx, "锁定埋点队列失败", "error", err)
		return false, joinErrors([]error{rejectErr, err})
	}
	defer unlock()

	// 持有队列锁后再次确认开关状态，避免等锁期间用户执行 off + clear 后仍被落盘；
	// state.json 尚不存在时在状态文件锁内二次确认并原子初始化为默认开启，绝不覆盖并发写入的 enabled=false。
	if envName, _ := EnvDisableReason(s.getenv); envName != "" {
		return false, rejectErr
	}
	st, initialized, err := s.ensureStateLocked(lockCtx)
	if err != nil {
		slog.DebugContext(ctx, "读取或初始化埋点状态文件失败，按 Fail-Closed 跳过", "error", err)
		return false, rejectErr
	}
	if !st.Enabled {
		return initialized, rejectErr
	}

	cutoff := now.Add(-s.queueTTL())
	lines, err := readValidQueueLines(queuePath, cutoff)
	if err != nil {
		slog.DebugContext(ctx, "读取埋点队列失败", "error", err)
		return initialized, joinErrors([]error{rejectErr, err})
	}

	for _, line := range incoming {
		ts, _ := time.Parse(time.RFC3339Nano, line.event.Timestamp)
		if !ts.Before(cutoff) {
			lines = append(lines, line)
		}
	}
	// 只在末尾裁剪一次：FIFO 裁剪保留满足上限的最长后缀，与每追加一条裁剪一次的结果相同。
	lines = pruneQueueLines(lines, s.maxQueueEvents(), maxBytes)

	var buf bytes.Buffer
	for _, line := range lines {
		buf.Write(line.raw)
	}
	if err := writeQueueFile(queuePath, buf.Bytes()); err != nil {
		slog.DebugContext(ctx, "写入埋点队列失败", "error", err)
		return initialized, joinErrors([]error{rejectErr, err})
	}
	return initialized, rejectErr
}

// prepareQueueLine 对新事件做白名单校验、补齐信封字段并序列化为单行 JSON。
func prepareQueueLine(ctx context.Context, ev Event, now time.Time, maxBytes int) (queueLine, error) {
	validated, err := validateEventAt(ev, now)
	if err != nil {
		slog.DebugContext(ctx, "忽略未通过白名单校验的埋点事件", "error", err)
		return queueLine{}, err
	}
	raw, err := marshalQueueLine(validated)
	if err != nil {
		slog.DebugContext(ctx, "序列化埋点事件失败", "error", err)
		return queueLine{}, err
	}
	if len(raw) > maxBytes {
		err = fmt.Errorf("单条埋点事件大小 %d 超过队列字节上限 %d", len(raw), maxBytes)
		slog.DebugContext(ctx, "忽略超限埋点事件", "error", err)
		return queueLine{}, err
	}
	return queueLine{event: validated, raw: raw}, nil
}

// joinErrors 合并非 nil 错误；只有一个时原样返回，保持单条 Record 的错误值不变。
func joinErrors(errs []error) error {
	var kept []error
	for _, err := range errs {
		if err != nil {
			kept = append(kept, err)
		}
	}
	switch len(kept) {
	case 0:
		return nil
	case 1:
		return kept[0]
	default:
		return errors.Join(kept...)
	}
}

// Inspect 以只读方式读取本地队列中所有未过期（默认 7 天内）且通过白名单复验的有效事件，按 FIFO 顺序返回。
func (s *Store) Inspect(ctx context.Context) ([]Event, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	queuePath := s.QueuePath()
	if _, err := os.Stat(queuePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Event{}, nil
		}
		return nil, err
	}
	lockCtx, cancel := s.readLockContext(ctx)
	defer cancel()
	unlock, err := utils.FileLock(lockCtx, queuePath)
	if err != nil {
		return nil, err
	}
	defer unlock()

	cutoff := s.now().UTC().Add(-s.queueTTL())
	lines, err := readValidQueueLines(queuePath, cutoff)
	if err != nil {
		return nil, err
	}
	events := make([]Event, 0, len(lines))
	for _, line := range lines {
		events = append(events, line.event)
	}
	return events, nil
}

// Clear 清空本地待发队列文件（保留独立锁文件以维持跨进程锁语义）。
func (s *Store) Clear(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	queuePath := s.QueuePath()
	if _, err := os.Stat(queuePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	lockCtx, cancel := s.writeLockContext(ctx)
	defer cancel()
	unlock, err := utils.FileLock(lockCtx, queuePath)
	if err != nil {
		return err
	}
	defer unlock()

	if err := os.Remove(queuePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func marshalQueueLine(ev Event) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(ev); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readValidQueueLines 读取并严格复验队列文件：拒绝含未知顶层字段、未通过白名单校验、
// 格式损坏或已过期的行，并重新序列化为干净单行 JSON，确保磁盘内容与审计视图一致。
func readValidQueueLines(path string, cutoff time.Time) ([]queueLine, error) {
	data, err := readQueueFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	rawLines := bytes.Split(data, []byte("\n"))
	out := make([]queueLine, 0, len(rawLines))
	for _, raw := range rawLines {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		dec.UseNumber()
		var ev Event
		if err := dec.Decode(&ev); err != nil {
			continue
		}
		if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			continue
		}
		validated, err := validateStoredEvent(ev)
		if err != nil {
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, validated.Timestamp)
		if err != nil || ts.Before(cutoff) {
			continue
		}
		cleanLine, err := marshalQueueLine(validated)
		if err != nil {
			continue
		}
		out = append(out, queueLine{event: validated, raw: cleanLine})
	}
	return out, nil
}

func pruneQueueLines(lines []queueLine, maxEvents, maxBytes int) []queueLine {
	if maxEvents > 0 && len(lines) > maxEvents {
		lines = lines[len(lines)-maxEvents:]
	}
	if maxBytes > 0 {
		total := 0
		for _, line := range lines {
			total += len(line.raw)
		}
		drop := 0
		for drop < len(lines) && total > maxBytes {
			total -= len(lines[drop].raw)
			drop++
		}
		lines = lines[drop:]
	}
	return lines
}

// Record 使用默认存储目录记录一条本地埋点事件。
func Record(ctx context.Context, ev Event) error {
	_, err := RecordWithInit(ctx, ev)
	return err
}

// RecordWithInit 使用默认存储目录记录事件，并返回本次是否首次初始化了 state.json。
func RecordWithInit(ctx context.Context, ev Event) (bool, error) {
	if envName, _ := EnvDisableReason(os.Getenv); envName != "" {
		return false, nil
	}
	store, err := DefaultStore()
	if err != nil {
		slog.DebugContext(ctx, "定位埋点目录失败", "error", err)
		return false, err
	}
	return store.RecordWithInit(ctx, ev)
}

// Inspect 读取默认本地队列中所有未过期且合规的待发事件。
func Inspect(ctx context.Context) ([]Event, error) {
	store, err := DefaultStore()
	if err != nil {
		return nil, err
	}
	return store.Inspect(ctx)
}

// Clear 清空默认本地队列。
func Clear(ctx context.Context) error {
	store, err := DefaultStore()
	if err != nil {
		return err
	}
	return store.Clear(ctx)
}
