package telemetry

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// countQueueIO 统计测试期间队列文件的读写次数。
func countQueueIO(t *testing.T) (reads, writes *int) {
	t.Helper()
	origRead, origWrite := readQueueFile, writeQueueFile
	t.Cleanup(func() { readQueueFile, writeQueueFile = origRead, origWrite })
	var r, w int
	readQueueFile = func(path string) ([]byte, error) { r++; return origRead(path) }
	writeQueueFile = func(path string, data []byte) error { w++; return origWrite(path, data) }
	return &r, &w
}

func batchTestEvents(baseTime time.Time, n int) []Event {
	events := make([]Event, 0, n)
	for i := range n {
		events = append(events, Event{
			Event:     EventCLICommand,
			Surface:   SurfaceCLI,
			Timestamp: baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Props:     map[string]any{"command": "macro cn cpi", "duration_ms": i, "ok": true},
		})
	}
	return events
}

// stripIDs 去掉随机生成的 event_id，便于比较逐条写入与批量写入的结果。
func stripIDs(events []Event) []Event {
	out := make([]Event, len(events))
	for i, ev := range events {
		ev.EventID = ""
		out[i] = ev
	}
	return out
}

func TestRecordBatchSingleReadWriteAndEquivalent(t *testing.T) {
	ctx := context.Background()
	baseTime := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		maxEvents int
		maxBytes  int
		seed, n   int
	}{
		{name: "no pruning", seed: 3, n: 20},
		{name: "event cap", maxEvents: 10, seed: 5, n: 20},
		{name: "byte cap", maxBytes: 1500, seed: 4, n: 25},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			newStore := func() *Store {
				s := newTestStore(t, baseTime.Add(time.Hour))
				if tc.maxEvents > 0 {
					s.MaxQueueEvents = tc.maxEvents
				}
				if tc.maxBytes > 0 {
					s.MaxQueueBytes = tc.maxBytes
				}
				_, err := s.SetEnabled(ctx, true)
				require.NoError(t, err)
				for _, ev := range batchTestEvents(baseTime.Add(-time.Minute), tc.seed) {
					require.NoError(t, s.Record(ctx, ev))
				}
				return s
			}
			events := batchTestEvents(baseTime, tc.n)

			single := newStore()
			for _, ev := range events {
				require.NoError(t, single.Record(ctx, ev))
			}
			batched := newStore()
			reads, writes := countQueueIO(t)
			_, err := batched.RecordBatch(ctx, events)
			require.NoError(t, err)
			require.Equal(t, 1, *reads, "批量写入只读一次队列文件")
			require.Equal(t, 1, *writes, "批量写入只写一次队列文件")

			want, err := single.Inspect(ctx)
			require.NoError(t, err)
			got, err := batched.Inspect(ctx)
			require.NoError(t, err)
			require.NotEmpty(t, got)
			require.Equal(t, stripIDs(want), stripIDs(got))
			if tc.maxEvents > 0 {
				require.Len(t, got, tc.maxEvents)
			}
			if tc.maxBytes > 0 {
				info, err := os.Stat(batched.QueuePath())
				require.NoError(t, err)
				require.LessOrEqual(t, info.Size(), int64(tc.maxBytes))
			}
		})
	}
}

func TestRecordBatchSemantics(t *testing.T) {
	ctx := context.Background()
	baseTime := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

	t.Run("invalid events are skipped and reported", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)
		events := batchTestEvents(baseTime, 3)
		events[1].Props = map[string]any{"symbol": "SH600036"}
		_, err = s.RecordBatch(ctx, events)
		require.ErrorIs(t, err, ErrInvalidEvent)
		got, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, got, 2)
		require.EqualValues(t, 0, got[0].Props["duration_ms"])
		require.EqualValues(t, 2, got[1].Props["duration_ms"])
	})

	t.Run("all invalid touches nothing", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		reads, writes := countQueueIO(t)
		_, err := s.RecordBatch(ctx, []Event{{Event: "bogus", Surface: SurfaceCLI}})
		require.ErrorIs(t, err, ErrInvalidEvent)
		require.Zero(t, *reads)
		require.Zero(t, *writes)
		_, statErr := os.Stat(s.StatePath())
		require.True(t, os.IsNotExist(statErr), "全部无效时不初始化 state.json")
	})

	t.Run("disabled store writes nothing", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		_, err := s.SetEnabled(ctx, false)
		require.NoError(t, err)
		_, err = s.RecordBatch(ctx, batchTestEvents(baseTime, 3))
		require.NoError(t, err)
		_, statErr := os.Stat(s.QueuePath())
		require.True(t, os.IsNotExist(statErr))
	})

	t.Run("env disable writes nothing", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		s.Getenv = func(k string) string {
			if k == "DO_NOT_TRACK" {
				return "1"
			}
			return ""
		}
		initialized, err := s.RecordBatch(ctx, batchTestEvents(baseTime, 3))
		require.NoError(t, err)
		require.False(t, initialized)
		_, statErr := os.Stat(s.StatePath())
		require.True(t, os.IsNotExist(statErr))
	})

	t.Run("corrupt state fails closed", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		require.NoError(t, os.MkdirAll(s.Dir, 0o700))
		require.NoError(t, os.WriteFile(s.StatePath(), []byte("{not json"), 0o600))
		_, err := s.RecordBatch(ctx, batchTestEvents(baseTime, 3))
		require.NoError(t, err)
		_, statErr := os.Stat(s.QueuePath())
		require.True(t, os.IsNotExist(statErr))
	})

	t.Run("first batch initializes state once", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		initialized, err := s.RecordBatch(ctx, batchTestEvents(baseTime, 3))
		require.NoError(t, err)
		require.True(t, initialized)
		initialized, err = s.RecordBatch(ctx, batchTestEvents(baseTime, 2))
		require.NoError(t, err)
		require.False(t, initialized)
		got, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, got, 5)
	})

	t.Run("expired events in batch are dropped", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		_, err := s.SetEnabled(ctx, true)
		require.NoError(t, err)
		events := batchTestEvents(baseTime, 2)
		events[0].Timestamp = baseTime.Add(-DefaultQueueTTL - time.Hour).Format(time.RFC3339)
		_, err = s.RecordBatch(ctx, events)
		require.NoError(t, err)
		got, err := s.Inspect(ctx)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.EqualValues(t, 1, got[0].Props["duration_ms"])
	})

	t.Run("empty batch is a no-op", func(t *testing.T) {
		s := newTestStore(t, baseTime)
		initialized, err := s.RecordBatch(ctx, nil)
		require.NoError(t, err)
		require.False(t, initialized)
		_, statErr := os.Stat(s.StatePath())
		require.True(t, os.IsNotExist(statErr))
	})
}
