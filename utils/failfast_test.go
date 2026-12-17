package utils

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// slowUntilCanceled 模拟慢请求：ctx 取消时立即返回 ctx.Err()，否则 5 秒后成功。canceled 记录是否被取消。
func slowUntilCanceled(canceled *bool) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			*canceled = true
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return nil
		}
	}
}

func TestFailFastRequiredFailureCancelsOthers(t *testing.T) {
	boom := errors.New("boom")
	var (
		errA, errB, errOpt     error
		canceledB, canceledOpt bool
	)
	start := time.Now()
	ff := NewFailFast(context.Background())
	ff.Required("b", &errB, slowUntilCanceled(&canceledB))
	ff.Optional("opt", &errOpt, slowUntilCanceled(&canceledOpt))
	ff.Required("a", &errA, func(context.Context) error {
		time.Sleep(20 * time.Millisecond)
		return boom
	})
	ff.Wait()

	require.Less(t, time.Since(start), time.Second, "必需请求失败后应很快返回")
	require.ErrorIs(t, errA, boom)
	require.True(t, canceledB, "其余必需请求应被取消")
	require.NoError(t, errB, "被连带取消的必需请求不报错，调用方报告的是真正的失败原因")
	require.True(t, canceledOpt, "可选请求也应被取消")
	require.ErrorIs(t, errOpt, context.Canceled)
}

func TestFailFastOptionalFailureDoesNotCancel(t *testing.T) {
	var errReq, errOpt error
	ranReq := false
	ff := NewFailFast(context.Background())
	ff.Optional("opt", &errOpt, func(context.Context) error { return errors.New("optional boom") })
	ff.Required("req", &errReq, func(ctx context.Context) error {
		time.Sleep(50 * time.Millisecond)
		ranReq = true
		return ctx.Err()
	})
	ff.Wait()
	require.EqualError(t, errOpt, "optional boom")
	require.NoError(t, errReq)
	require.True(t, ranReq)
	// errp 为 nil 的可选请求也能运行。
	ff = NewFailFast(context.Background())
	ff.Optional("nil errp", nil, func(context.Context) error { return errors.New("ignored") })
	ff.Wait()
}

func TestFailFastPanic(t *testing.T) {
	var errReq, errOther, errOpt error
	canceled := false
	ff := NewFailFast(context.Background())
	ff.Optional("opt", &errOpt, func(context.Context) error { panic("optional boom") })
	ff.Required("other", &errOther, slowUntilCanceled(&canceled))
	ff.Required("req", &errReq, func(context.Context) error {
		time.Sleep(20 * time.Millisecond)
		panic("required boom")
	})
	ff.Wait()
	require.ErrorIs(t, errOpt, ErrPanic)
	require.ErrorIs(t, errReq, ErrPanic, "必需请求 panic 也算失败")
	require.True(t, canceled)
	require.NoError(t, errOther)
}

func TestFailFastParentCanceledKeepsErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var errA, errB error
	var canceledA, canceledB bool
	ff := NewFailFast(ctx)
	ff.Required("a", &errA, slowUntilCanceled(&canceledA))
	ff.Required("b", &errB, slowUntilCanceled(&canceledB))
	time.AfterFunc(20*time.Millisecond, cancel)
	ff.Wait()
	require.True(t, canceledA)
	require.True(t, canceledB)
	// 外层取消不是连带失败，错误照常返回，调用方能识别取消。
	require.ErrorIs(t, errA, context.Canceled)
	require.ErrorIs(t, errB, context.Canceled)
}

func TestFailFastSuccessDoesNotCancelEarly(t *testing.T) {
	var errA, errOpt error
	ff := NewFailFast(context.Background())
	ff.Required("a", &errA, func(context.Context) error { return nil })
	ff.Optional("opt", &errOpt, func(ctx context.Context) error {
		// 必需请求都已成功时，可选请求不受影响。
		time.Sleep(50 * time.Millisecond)
		return ctx.Err()
	})
	ff.Wait()
	require.NoError(t, errA)
	require.NoError(t, errOpt)
}

func TestFailFastRequiredNilErrp(t *testing.T) {
	ff := NewFailFast(context.Background())
	require.PanicsWithValue(t, "utils.FailFast.Required: errp is nil (task req)", func() {
		ff.Required("req", nil, func(context.Context) error { return nil })
	})
	ff.Wait()
}
