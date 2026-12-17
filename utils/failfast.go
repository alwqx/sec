package utils

import (
	"context"

	"golang.org/x/sync/errgroup"
)

// FailFast 并发执行一组上游请求：任一必需请求失败时立即取消其余请求（含可选请求），不必等它们超时或重试结束。
// 每个请求都带 Recover 的 panic 保护。各请求的结果写入调用方自己的变量，Wait 返回后再读取。
type FailFast struct {
	parent context.Context
	ctx    context.Context
	g      *errgroup.Group
}

// NewFailFast 基于 ctx 创建一组请求。
func NewFailFast(ctx context.Context) *FailFast {
	g, gctx := errgroup.WithContext(ctx)
	return &FailFast{parent: ctx, ctx: gctx, g: g}
}

// Required 启动一个必需请求：fn 返回错误时取消其余请求，错误写入 *errp。
// fn 若只是因为另一个必需请求先失败、请求被取消才出错，*errp 保持 nil，
// 这样调用方仍可按原来的顺序检查各个错误，报告的是真正的失败原因；此时至少有一个必需请求的 *errp 非 nil。
// 外层 ctx 被取消导致的错误照常写入。errp 不能为 nil，否则调用方无法区分成功和失败。
func (f *FailFast) Required(task string, errp *error, fn func(ctx context.Context) error) {
	if errp == nil {
		// 在调用方的 goroutine 里 panic，而不是在没有 Recover 保护的子 goroutine 里让进程退出。
		panic("utils.FailFast.Required: errp is nil (task " + task + ")")
	}
	f.g.Go(func() error {
		err := Recover(f.ctx, task, func() error { return fn(f.ctx) })
		if err != nil && f.aborted() {
			return err
		}
		*errp = err
		return err
	})
}

// Optional 启动一个可选请求：失败不取消其他请求，错误写入 *errp（errp 可为 nil）。必需请求失败时它的 ctx 同样被取消。
func (f *FailFast) Optional(task string, errp *error, fn func(ctx context.Context) error) {
	f.g.Go(func() error {
		err := Recover(f.ctx, task, func() error { return fn(f.ctx) })
		if errp != nil {
			*errp = err
		}
		return nil
	})
}

// Wait 等待全部请求结束。Wait 返回后传给 fn 的 ctx 也会被取消，后续请求应使用外层 ctx。
func (f *FailFast) Wait() {
	_ = f.g.Wait()
}

// aborted 表示这组请求已被另一个失败的必需请求取消，而外层 ctx 仍然有效。
func (f *FailFast) aborted() bool {
	return f.ctx.Err() != nil && f.parent.Err() == nil
}
