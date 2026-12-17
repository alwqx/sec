package macroservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/utils"
)

// compareExport、compareNow 便于测试替换；compareExport 为 nil 时调用 Export。
var (
	compareExport func(context.Context, ExportQuery) ([]byte, error)
	compareNow    = func() time.Time { return time.Now().In(beijing) }
)

// StubCompare 在测试中替换 Compare 使用的导出函数与当前时间（nil 参数保持原实现），返回恢复原实现的函数。
// 仅供测试使用；它修改包级变量，调用它的测试不能并行运行。
func StubCompare(export func(context.Context, ExportQuery) ([]byte, error), now func() time.Time) (restore func()) {
	oldExport, oldNow := compareExport, compareNow
	if export != nil {
		compareExport = export
	}
	if now != nil {
		compareNow = now
	}
	return func() {
		compareExport, compareNow = oldExport, oldNow
	}
}

// ComparisonPairIDs 返回全部可选配对 ID，以顿号分隔，供 CLI 帮助和错误提示复用。
func ComparisonPairIDs() string {
	ids := []string{}
	for _, pair := range macrodata.ComparisonPairs() {
		ids = append(ids, pair.ID)
	}
	return strings.Join(ids, "、")
}

// compareConcurrency 是同时运行的指标查询数；provider 缓存用临时文件加原子重命名写入，可以并发。
const compareConcurrency = 6

// compareDeadlineMargin 是 ctx 有截止时间时为组装结果预留的时间：到点仍未返回的指标记为超时，其余配对照常返回。
// MCP、sec ask 的单次工具超时是 30 秒，不留余量时整次结果会被丢弃。测试中可调小。
var compareDeadlineMargin = 3 * time.Second

// errCompareTimeout 是查询截止时仍未返回的指标的错误。
var errCompareTimeout = errors.New("查询超时，未在截止时间前返回；可稍后重试或用 --pair 只查一组")

// Compare 查询中美配对的对照结果；pairID 为空时返回全部配对。去重后的指标有限并发查询，每个只查一次，供多个配对共用。
// ctx 有截止时间时提前 compareDeadlineMargin 收尾：未返回的指标写进对应序列的 error，已查到的配对照常返回。
// 只有 ctx 被取消（不是超时）时才整体返回错误。
func Compare(ctx context.Context, pairID string, refresh bool) ([]macrodata.Comparison, error) {
	pairs := macrodata.ComparisonPairs()
	if pairID != "" {
		pairs = slices.DeleteFunc(pairs, func(pair macrodata.ComparisonPair) bool { return pair.ID != pairID })
		if len(pairs) == 0 {
			return nil, fmt.Errorf("%w: 未知配对 %s，可选：%s", ErrInvalidQuery, pairID, ComparisonPairIDs())
		}
	}
	keys := []string{}
	for _, pair := range pairs {
		for _, leg := range append(slices.Clone(pair.CN), pair.US...) {
			if k := leg.Region + "/" + leg.Command; !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	queryCtx, cancel := context.WithCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		cancel()
		queryCtx, cancel = context.WithDeadline(ctx, deadline.Add(-compareDeadlineMargin))
	}
	defer cancel()
	type result struct {
		key     string
		dataset *macrodata.Dataset
		err     error
	}
	// 缓冲足够大：收尾后仍在运行的查询写入结果不会阻塞，也不会泄漏。
	results := make(chan result, len(keys))
	slots := make(chan struct{}, compareConcurrency)
	now := compareNow()
	// 在启动查询前取定导出函数，截止后仍在运行的查询不再读包级变量。
	export := compareExport
	if export == nil {
		export = Export
	}
	for _, k := range keys {
		go func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-queryCtx.Done():
				results <- result{key: k, err: errCompareTimeout}
				return
			}
			// 查询跑在新 goroutine 里，外层工具的 recover 管不到；panic 记为该指标的错误，并且照常发送结果，
			// 否则没有截止时间的 CLI 会一直等待。
			var dataset *macrodata.Dataset
			err := utils.Recover(queryCtx, "macro compare "+k, func() error {
				var err error
				dataset, err = compareQuery(queryCtx, export, k, now, refresh)
				return err
			})
			switch {
			case errors.Is(err, utils.ErrPanic):
				dataset, err = nil, fmt.Errorf("查询出错：%w", err)
			case err != nil && queryCtx.Err() != nil:
				err = errCompareTimeout
			}
			results <- result{key: k, dataset: dataset, err: err}
		}()
	}
	done := map[string]result{}
	// 部分上游可能不响应 ctx，截止后不再等待，未返回的指标按超时处理。
collect:
	for len(done) < len(keys) {
		select {
		case r := <-results:
			done[r.key] = r
		case <-queryCtx.Done():
			break collect
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}
	load := func(region, command string) (*macrodata.Dataset, error) {
		r, ok := done[region+"/"+command]
		if !ok {
			return nil, errCompareTimeout
		}
		return r.dataset, r.err
	}
	out := make([]macrodata.Comparison, 0, len(pairs))
	for _, pair := range pairs {
		out = append(out, macrodata.BuildComparison(pair, load))
	}
	return out, nil
}

// compareQuery 用 overview 的区间导出一个指标的统一格式数据集并附带摘要。
func compareQuery(ctx context.Context, export func(context.Context, ExportQuery) ([]byte, error), k string, now time.Time, refresh bool) (*macrodata.Dataset, error) {
	region, command, _ := strings.Cut(k, "/")
	item, ok := findIndicator(region, command)
	if !ok {
		return nil, fmt.Errorf("未知指标 %s %s", region, command)
	}
	begin, end := OverviewRange(item, now)
	raw, err := export(ctx, ExportQuery{Region: region, Command: command, Begin: begin, End: end, Refresh: refresh, Summary: true})
	if err != nil {
		return nil, err
	}
	dataset := &macrodata.Dataset{}
	if err := json.Unmarshal(raw, dataset); err != nil {
		return nil, err
	}
	return dataset, nil
}
