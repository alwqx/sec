// Package macroservice 是宏观指标的服务层：解析查询的默认区间、校验参数、拉取 provider 数据并适配为统一数据集。
//
// CLI（cmd/macro）、Desktop/`sec web` 和 MCP 共用这里的函数；cobra 只负责解析 flag 和渲染，
// 不再通过进程内执行命令树取数。每个已迁移指标提供：
//   - 一个类型化函数（如 USGDP），返回 provider 原始结果，供 CLI 的表格和 --json 使用；
//   - Result.Dataset，供 --standard-json 与 Dataset 使用；
//   - 在 registry 中登记一项，供 Dataset 按 region/command 分发。
//
// 参数错误（区间格式、覆盖范围、选项取值等）都包装为 InvalidQueryError，可用 errors.Is(err, ErrInvalidQuery) 判断，
// 错误文案与 provider 原文一致；上游失败、取消等其他错误原样返回。
//
// 返回切片的类型化函数在无数据时应返回非 nil 空切片，使 --json 输出 [] 而不是 null（与迁移前命令一致）。
package macroservice

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/utils"
)

// ErrInvalidQuery 表示请求的指标、区间或选项无效。
var ErrInvalidQuery = errors.New("无效的宏观指标查询")

// InvalidQueryError 包装参数错误：Error 保留原始文案，errors.Is(err, ErrInvalidQuery) 为真。
type InvalidQueryError struct{ Err error }

func (e *InvalidQueryError) Error() string { return e.Err.Error() }

// Unwrap 返回原始错误。
func (e *InvalidQueryError) Unwrap() error { return e.Err }

// Is 让 errors.Is(err, ErrInvalidQuery) 成立。
func (e *InvalidQueryError) Is(target error) bool { return target == ErrInvalidQuery }

// invalid 把参数错误包装为 InvalidQueryError；nil 原样返回。
func invalid(err error) error {
	if err == nil {
		return nil
	}
	return &InvalidQueryError{Err: err}
}

// Common 是所有指标共用的查询参数。Begin、End 为空时使用指标的默认窗口。
type Common struct {
	Begin, End string
	// Refresh 重新采集并更新磁盘缓存；NoCache 不读写磁盘缓存。
	Refresh, NoCache bool
	// Now 用于计算默认窗口，零值表示当前时间（测试可固定）。
	Now time.Time
}

func (c Common) now() time.Time {
	if c.Now.IsZero() {
		return time.Now()
	}
	return c.Now
}

// cacheDir 返回 provider 的磁盘缓存目录，NoCache 时为空。
func (c Common) cacheDir(provider string) (string, error) {
	if c.NoCache {
		return "", nil
	}
	return utils.SecDir("cache", provider)
}

// Result 是一次指标查询的结果：Value 是 provider 原始结果，Dataset 把它适配为统一数据集。
type Result[T any] struct {
	Value   T
	dataset func() (*macrodata.Dataset, error)
}

// Dataset 返回统一格式数据集（即 --standard-json 的内容，不含 summary）。
func (r *Result[T]) Dataset() (*macrodata.Dataset, error) { return r.dataset() }

// Query 是按 region/command 分发的统一查询，Options 的键是 CLI flag 名（不含 --）。
// 指标清单（展示名、日期格式、选项取值列表）仍在 cmd/macro，调用方先按清单校验；
// Dataset 另外拒绝该指标不支持的选项键，选项取值由类型化函数校验。
type Query struct {
	Region, Command string
	Common
	Options map[string]string
}

type datasetFunc func(context.Context, Query) (*macrodata.Dataset, error)

// entry 是一个已迁移指标：options 列出 fetch 读取的选项键，其他键在 Dataset 中报参数错误。
type entry struct {
	fetch   datasetFunc
	options []string
}

type key struct{ region, command string }

// registry 登记已迁移到服务层的指标；未登记的指标仍由 cmd/macro.Export 走旧路径。
var registry = map[key]entry{
	{"us", "gdp"}:                   {fetch: usGDPDataset},
	{"us", "industrial-production"}: {fetch: usProductionDataset("industrial-production"), options: []string{"sector"}},
	{"us", "capacity-utilization"}:  {fetch: usProductionDataset("capacity-utilization"), options: []string{"sector"}},
	{"cn", "lpr"}:                   {fetch: cnLPRDataset},
}

// Supports 报告指标是否已迁移到服务层。
func Supports(region, command string) bool {
	_, ok := registry[key{region, command}]
	return ok
}

// Commands 返回已迁移指标的 region/command，按 region、command 排序。
func Commands() [][2]string {
	out := make([][2]string, 0, len(registry))
	for k := range registry {
		out = append(out, [2]string{k.region, k.command})
	}
	slices.SortFunc(out, func(a, b [2]string) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	return out
}

// Dataset 查询一个已迁移指标的统一格式数据集。未登记的指标（未知或尚未迁移，服务层不区分，
// 由调用方按指标清单判断）和不支持的选项键返回 ErrInvalidQuery。
func Dataset(ctx context.Context, query Query) (*macrodata.Dataset, error) {
	item, ok := registry[key{query.Region, query.Command}]
	if !ok {
		return nil, invalid(fmt.Errorf("指标 %s %s 不在服务层", query.Region, query.Command))
	}
	for option := range query.Options {
		if !slices.Contains(item.options, option) {
			return nil, invalid(fmt.Errorf("指标 %s %s 不支持选项 %s", query.Region, query.Command, option))
		}
	}
	return item.fetch(ctx, query)
}
