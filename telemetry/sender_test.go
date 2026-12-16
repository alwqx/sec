package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alwqx/sec/version"
	"github.com/gofrs/flock"
	"github.com/stretchr/testify/require"
)

// newSenderStore 返回已开启统计、指向 endpoint 且版本为正式版的测试 Store（时钟固定为当前时间，避免 TTL 过滤）。
func newSenderStore(t *testing.T, endpoint string) *Store {
	t.Helper()
	// 模拟正式版构建入队（dev 构建入队的事件在发送前会被移除）。
	origVersion := version.Version
	version.Version = "v0.4.18"
	t.Cleanup(func() { version.Version = origVersion })
	s := NewStore(filepath.Join(t.TempDir(), "telemetry"))
	s.Getenv = func(string) string { return "" }
	ver := "v0.4.18"
	s.Endpoint = &endpoint
	s.Version = &ver
	_, err := s.SetEnabled(context.Background(), true)
	require.NoError(t, err)
	return s
}

func recordN(t *testing.T, s *Store, n int) []string {
	t.Helper()
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		id, err := newUUIDv4()
		require.NoError(t, err)
		require.NoError(t, s.Record(context.Background(), Event{
			EventID: id,
			Event:   EventCLICommand,
			Surface: SurfaceCLI,
			Props:   map[string]any{"command": "quote", "duration_ms": 12, "ok": true},
		}))
		ids = append(ids, id)
	}
	return ids
}

func queueIDs(t *testing.T, s *Store) []string {
	t.Helper()
	events, err := s.Inspect(context.Background())
	require.NoError(t, err)
	ids := make([]string, 0, len(events))
	for _, ev := range events {
		ids = append(ids, ev.EventID)
	}
	return ids
}

type capturedRequest struct {
	contentType string
	body        []byte
	payload     map[string][]map[string]any
}

func captureServer(t *testing.T, status int) (*httptest.Server, func() []capturedRequest) {
	t.Helper()
	var mu sync.Mutex
	var reqs []capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string][]map[string]any
		_ = json.Unmarshal(body, &payload)
		mu.Lock()
		reqs = append(reqs, capturedRequest{contentType: r.Header.Get("Content-Type"), body: body, payload: payload})
		mu.Unlock()
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/events", r.URL.Path)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []capturedRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]capturedRequest(nil), reqs...)
	}
}

func TestFlushBatchesAndTruncatesOn2xx(t *testing.T) {
	srv, requests := captureServer(t, http.StatusAccepted)
	s := newSenderStore(t, srv.URL+"/v1/events")
	recordN(t, s, 120)

	res, err := s.Flush(context.Background())
	require.NoError(t, err)
	require.Equal(t, 120, res.Sent)
	require.Equal(t, 3, res.Batches)
	require.Empty(t, queueIDs(t, s), "2xx 后应截断全部已发送条目")
	_, statErr := os.Stat(s.QueuePath())
	require.True(t, os.IsNotExist(statErr))

	reqs := requests()
	require.Len(t, reqs, 3)
	require.Len(t, reqs[0].payload["events"], 50)
	require.Len(t, reqs[1].payload["events"], 50)
	require.Len(t, reqs[2].payload["events"], 20)

	st, _, err := s.readState(context.Background())
	require.NoError(t, err)
	uuidRe := regexp.MustCompile(`^[0-9a-f-]{36}$`)
	for _, req := range reqs {
		require.Equal(t, "application/json", req.contentType)
		require.LessOrEqual(t, len(req.body), DefaultBatchMaxBytes)
		for _, ev := range req.payload["events"] {
			require.Equal(t, st.InstallID, ev["install_id"], "发送时附加当前 install_id")
			require.Regexp(t, uuidRe, ev["event_id"])
			require.Equal(t, "cli_command", ev["event"])
			require.Equal(t, "cli", ev["surface"])
			require.Equal(t, "v0.4.18", ev["app_version"], "app_version 原样取自入队时的构建版本")
			for k := range ev {
				require.Contains(t, []string{"event_id", "install_id", "event", "surface", "app_version", "os", "arch", "is_tty", "timestamp", "props"}, k)
			}
		}
	}
	_, ok := s.readFlushMeta()
	require.True(t, ok, "Flush 应记录 flush.meta")
}

func TestFlushBatchByteLimit(t *testing.T) {
	srv, requests := captureServer(t, http.StatusOK)
	s := newSenderStore(t, srv.URL+"/v1/events")
	s.BatchMaxBytes = 2048
	recordN(t, s, 30)

	res, err := s.Flush(context.Background())
	require.NoError(t, err)
	require.Equal(t, 30, res.Sent)
	require.Greater(t, res.Batches, 1)
	for _, req := range requests() {
		require.LessOrEqual(t, len(req.body), 2048)
	}
}

func TestFlushKeepsQueueOnFailure(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv, requests := captureServer(t, status)
			s := newSenderStore(t, srv.URL+"/v1/events")
			ids := recordN(t, s, 60)

			res, err := s.Flush(context.Background())
			require.ErrorIs(t, err, ErrUploadRejected)
			require.Equal(t, 0, res.Sent)
			require.Len(t, requests(), 1, "失败后不应继续重试或发送后续批次")
			require.Equal(t, ids, queueIDs(t, s), "非 2xx 时保留全部条目下次补发")
		})
	}

	t.Run("timeout", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() { close(release); srv.Close() })
		s := newSenderStore(t, srv.URL+"/v1/events")
		s.RequestTimeout = 100 * time.Millisecond
		ids := recordN(t, s, 5)

		start := time.Now()
		_, err := s.Flush(context.Background())
		require.Error(t, err)
		require.Less(t, time.Since(start), 2*time.Second, "超时后应立即返回，不长阻塞重试")
		require.Equal(t, ids, queueIDs(t, s))
	})

	t.Run("network error", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL + "/v1/events"
		srv.Close()
		s := newSenderStore(t, url)
		ids := recordN(t, s, 3)
		_, err := s.Flush(context.Background())
		require.Error(t, err)
		require.Equal(t, ids, queueIDs(t, s))
	})
}

func TestFlushDropsPermanentlyRejectedBatch(t *testing.T) {
	srv, _ := captureServer(t, http.StatusBadRequest)
	s := newSenderStore(t, srv.URL+"/v1/events")
	recordN(t, s, 5)
	res, err := s.Flush(context.Background())
	require.NoError(t, err)
	require.Equal(t, 5, res.Dropped)
	require.Empty(t, queueIDs(t, s), "400 表示内容被永久拒绝，丢弃以免队首长期阻塞")
}

func TestFlushPreservesEventsRecordedDuringUpload(t *testing.T) {
	var s *Store
	var lateIDs []string
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { lateIDs = recordN(t, s, 2) })
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	s = newSenderStore(t, srv.URL+"/v1/events")
	s.BatchMaxEvents = 3
	recordN(t, s, 3)

	res, err := s.Flush(context.Background())
	require.NoError(t, err)
	require.Equal(t, 5, res.Sent, "发送期间新追加的事件在后续批次中发送")
	require.Empty(t, queueIDs(t, s))
	require.Len(t, lateIDs, 2)
}

func TestFlushHardGates(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	url := srv.URL + "/v1/events"

	cases := map[string]struct {
		setup  func(s *Store)
		reason string
	}{
		"no endpoint":    {func(s *Store) { empty := ""; s.Endpoint = &empty }, SkipNoEndpoint},
		"empty version":  {func(s *Store) { v := ""; s.Version = &v }, SkipDevBuild},
		"dev version":    {func(s *Store) { v := "dev"; s.Version = &v }, SkipDevBuild},
		"do not track":   {func(s *Store) { s.Getenv = envMap(map[string]string{EnvDoNotTrack: "1"}) }, SkipDisabled},
		"ci":             {func(s *Store) { s.Getenv = envMap(map[string]string{EnvCI: "true"}) }, SkipDisabled},
		"config off":     {func(s *Store) { _, _ = s.SetEnabled(context.Background(), false) }, SkipDisabled},
		"corrupt config": {func(s *Store) { _ = os.WriteFile(s.StatePath(), []byte("{"), 0600) }, SkipDisabled},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSenderStore(t, url)
			ids := recordN(t, s, 12)
			tc.setup(s)
			res, err := s.Flush(context.Background())
			require.NoError(t, err)
			require.Equal(t, tc.reason, res.Skipped)
			require.False(t, s.FlushDue(context.Background()))
			require.Equal(t, ids, queueIDs(t, s))
		})
	}
	require.Zero(t, hits.Load(), "任何门控生效时都不得发出网络请求")

	t.Run("package default endpoint is empty", func(t *testing.T) {
		require.Empty(t, Endpoint, "Endpoint 只能由 Release 构建通过 -ldflags 注入")
		s := NewStore(t.TempDir())
		require.Equal(t, SkipNoEndpoint, s.UploadSkipReason())
	})
}

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestFlushConcurrentTryLockDedup(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	s := newSenderStore(t, srv.URL+"/v1/events")
	recordN(t, s, 5)

	t.Run("held lock skips immediately", func(t *testing.T) {
		other := flock.New(s.flushLockPath())
		locked, err := other.TryLock()
		require.NoError(t, err)
		require.True(t, locked)
		start := time.Now()
		res, err := s.Flush(context.Background())
		require.NoError(t, err)
		require.Equal(t, SkipLocked, res.Skipped)
		require.Less(t, time.Since(start), 500*time.Millisecond, "拿不到发送锁应立即退出")
		require.NoError(t, other.Unlock())
		require.Zero(t, hits.Load())
	})

	t.Run("parallel flushes send each event once", func(t *testing.T) {
		var wg sync.WaitGroup
		var sent atomic.Int32
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				clone := *s
				res, err := clone.Flush(context.Background())
				require.NoError(t, err)
				sent.Add(int32(res.Sent))
			}()
		}
		wg.Wait()
		require.EqualValues(t, 5, sent.Load())
		require.EqualValues(t, 1, hits.Load())
		require.Empty(t, queueIDs(t, s))
	})
}

func TestFlushDueThresholdAndInterval(t *testing.T) {
	now := time.Now().UTC()
	s := newSenderStore(t, "https://telemetry.example/v1/events")
	s.Now = func() time.Time { return now }
	ctx := context.Background()

	require.False(t, s.FlushDue(ctx), "空队列不触发")
	recordN(t, s, 1)
	require.True(t, s.FlushDue(ctx), "无 flush.meta 记录时视为已到期")

	s.writeFlushMeta(ctx)
	require.False(t, s.FlushDue(ctx), "刚尝试过且未达阈值时不触发")

	now = now.Add(DefaultFlushInterval)
	require.True(t, s.FlushDue(ctx), "超过间隔后触发")

	s.writeFlushMeta(ctx)
	recordN(t, s, DefaultFlushQueueThreshold-1)
	require.False(t, s.FlushDue(ctx), "积压达到阈值但距上次尝试不足 1 分钟时退避")

	now = now.Add(DefaultFlushMinInterval)
	require.True(t, s.FlushDue(ctx), "积压达到阈值且超过最小间隔时触发")

	s.writeFlushMeta(ctx)
	now = now.Add(-time.Hour)
	require.True(t, s.FlushDue(ctx), "时钟回拨（flush.meta 晚于当前时间）时视为到期，不暂停上报")
}

func TestFlushDropsDevBuildEvents(t *testing.T) {
	srv, requests := captureServer(t, http.StatusAccepted)
	s := newSenderStore(t, srv.URL+"/v1/events")
	releaseIDs := recordN(t, s, 2)
	version.Version = "dev"
	recordN(t, s, 3)
	version.Version = ""
	recordN(t, s, 1)
	version.Version = "v0.4.18"
	releaseIDs = append(releaseIDs, recordN(t, s, 1)...)

	res, err := s.Flush(context.Background())
	require.NoError(t, err)
	require.Equal(t, 3, res.Sent)
	reqs := requests()
	require.Len(t, reqs, 1)
	var sent []string
	for _, ev := range reqs[0].payload["events"] {
		require.NotEqual(t, "dev", ev["app_version"])
		sent = append(sent, ev["event_id"].(string))
	}
	require.Equal(t, releaseIDs, sent)
	require.Empty(t, queueIDs(t, s), "dev 构建事件发送前从队列移除，不会堵在队首")

	t.Run("only dev events sends nothing", func(t *testing.T) {
		version.Version = "dev"
		recordN(t, s, 4)
		version.Version = "v0.4.18"
		res, err := s.Flush(context.Background())
		require.NoError(t, err)
		require.Equal(t, SkipEmpty, res.Skipped)
		require.Len(t, requests(), 1)
		require.Empty(t, queueIDs(t, s))
	})
}

func TestFlushDoesNotFollowRedirect(t *testing.T) {
	var posts, gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
		posts.Add(1)
		http.Redirect(w, r, "/landing", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	s := newSenderStore(t, srv.URL+"/v1/events")
	ids := recordN(t, s, 3)

	res, err := s.Flush(context.Background())
	require.ErrorIs(t, err, ErrUploadRejected)
	require.Equal(t, 0, res.Sent)
	require.EqualValues(t, 1, posts.Load())
	require.Zero(t, gets.Load(), "不得跟随重定向把 POST 改成 GET")
	require.Equal(t, ids, queueIDs(t, s), "3xx 保留队列下次补发")
}

func TestResetInstallIDKeepsOldIDWhenQueueRemovalFails(t *testing.T) {
	s := newSenderStore(t, "https://telemetry.example/v1/events")
	before, _, err := s.readState(context.Background())
	require.NoError(t, err)
	// 用非空目录占住队列路径，模拟 Windows 上文件被占用导致删除失败。
	require.NoError(t, os.MkdirAll(filepath.Join(s.QueuePath(), "busy"), 0700))

	_, err = s.ResetInstallID(context.Background())
	require.Error(t, err)
	after, _, err := s.readState(context.Background())
	require.NoError(t, err)
	require.Equal(t, before.InstallID, after.InstallID, "清空队列失败时不写入新标识")
}

func TestSpawnFlushIfNeededStartsDetachedFlush(t *testing.T) {
	s := newSenderStore(t, "https://telemetry.example/v1/events")
	recordN(t, s, DefaultFlushQueueThreshold)

	var calls [][]string
	orig := startDetached
	startDetached = func(exe string, args []string) error {
		require.NotEmpty(t, exe)
		calls = append(calls, args)
		return nil
	}
	t.Cleanup(func() { startDetached = orig })

	require.True(t, s.SpawnFlushIfNeeded(context.Background()))
	require.Equal(t, [][]string{{"telemetry", "flush"}}, calls)
	_, ok := s.readFlushMeta()
	require.True(t, ok, "拉起前写入 flush.meta，避免并发进程重复拉起")

	dev := "dev"
	s.Version = &dev
	require.False(t, s.SpawnFlushIfNeeded(context.Background()))
	require.Len(t, calls, 1)
}

func TestSpawnFlushIfNeededPackageGate(t *testing.T) {
	isolateTelemetryEnv(t)
	_, err := SetEnabled(context.Background(), true)
	require.NoError(t, err)
	orig := startDetached
	startDetached = func(string, []string) error { t.Fatal("未注入 Endpoint 时不应拉起子进程"); return nil }
	t.Cleanup(func() { startDetached = orig })
	require.False(t, SpawnFlushIfNeeded(context.Background()))
}

func TestResetInstallIDClearsPendingQueue(t *testing.T) {
	srv, requests := captureServer(t, http.StatusAccepted)
	s := newSenderStore(t, srv.URL+"/v1/events")
	recordN(t, s, 3)
	before, _, err := s.readState(context.Background())
	require.NoError(t, err)

	after, err := s.ResetInstallID(context.Background())
	require.NoError(t, err)
	require.NotEqual(t, before.InstallID, after.InstallID)
	require.True(t, after.Enabled)
	require.Empty(t, queueIDs(t, s), "重置标识时清空待发队列，旧事件不会以新标识上报")

	recordN(t, s, 1)
	_, err = s.Flush(context.Background())
	require.NoError(t, err)
	reqs := requests()
	require.Len(t, reqs, 1)
	require.Len(t, reqs[0].payload["events"], 1)
	require.Equal(t, after.InstallID, reqs[0].payload["events"][0]["install_id"])
	require.NotContains(t, string(reqs[0].body), before.InstallID)
}

func TestFlushPayloadHasNoSensitiveFields(t *testing.T) {
	srv, requests := captureServer(t, http.StatusAccepted)
	s := newSenderStore(t, srv.URL+"/v1/events")
	recordN(t, s, 1)
	_, err := s.Flush(context.Background())
	require.NoError(t, err)
	body := string(requests()[0].body)
	home, _ := os.UserHomeDir()
	if home != "" {
		require.NotContains(t, body, home)
	}
	require.False(t, strings.Contains(body, s.Dir))
}

func TestFlushInitializesMissingStateAndRespectsOff(t *testing.T) {
	ctx := context.Background()
	srv, requests := captureServer(t, http.StatusOK)
	s := newSenderStore(t, srv.URL+"/v1/events")
	recordN(t, s, 3)
	// 模拟队列已有事件但 state.json 被删除（默认开启语义）：Flush 在锁内初始化后正常上报。
	require.NoError(t, os.Remove(s.StatePath()))
	require.True(t, s.Enabled(ctx))
	res, err := s.Flush(ctx)
	require.NoError(t, err)
	require.Equal(t, 3, res.Sent)
	st, exists, err := s.readState(ctx)
	require.NoError(t, err)
	require.True(t, exists)
	require.True(t, st.Enabled)
	reqs := requests()
	require.Len(t, reqs, 1)
	require.Equal(t, st.InstallID, reqs[0].payload["events"][0]["install_id"])

	// 显式关闭后不再上报。
	recordN(t, s, 2)
	_, err = s.SetEnabled(ctx, false)
	require.NoError(t, err)
	res, err = s.Flush(ctx)
	require.NoError(t, err)
	require.Equal(t, SkipDisabled, res.Skipped)
	require.Len(t, requests(), 1)
}
