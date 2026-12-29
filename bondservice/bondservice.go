// Package bondservice 是美国国债收益率查询的服务层：解析缓存目录、补全日期区间、
// 按年份拉取 provider 数据并整理成收益率曲线。
//
// CLI（cmd/bond）和 Desktop/`sec web`（desktop/app）共用这里的函数；cobra 和 HTTP handler
// 只负责解析参数和渲染。参数错误的文案与迁移前保持一致。
package bondservice

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/utils"
)

// ErrInvalidQuery 表示查询参数无效；errors.Is(err, ErrInvalidQuery) 为真时按参数错误处理。
var ErrInvalidQuery = errors.New("无效的美债收益率查询")

// InvalidQueryError 是参数错误，Error() 只返回原始文案，方便直接展示给用户。
type InvalidQueryError struct{ msg string }

func (e *InvalidQueryError) Error() string { return e.msg }

// Is 让 errors.Is(err, ErrInvalidQuery) 成立。
func (e *InvalidQueryError) Is(target error) bool { return target == ErrInvalidQuery }

func invalid(msg string) error { return &InvalidQueryError{msg: msg} }

// Common 是所有美债查询共用的参数。
type Common struct {
	// Refresh 重新采集并更新磁盘缓存；NoCache 不读写磁盘缓存。
	Refresh, NoCache bool
	// Now 用于计算默认日期，零值表示当前时间（测试可固定）。
	Now time.Time
}

func (c Common) now() time.Time {
	if c.Now.IsZero() {
		return time.Now()
	}
	return c.Now
}

// clock 返回传给 provider 的 Now：Now 为零值时为 nil（provider 使用当前时间），
// 固定 Now 时缓存 TTL、当年判定与查询日期使用同一时间口径。
func (c Common) clock() func() time.Time {
	if c.Now.IsZero() {
		return nil
	}
	now := c.Now
	return func() time.Time { return now }
}

// CacheDir 返回美债磁盘缓存目录 ~/.sec/cache/bond；NoCache 时为空，
// 目录无法创建时记录警告并降级为无缓存，不把缓存写到工作目录。
func (c Common) CacheDir(ctx context.Context) string {
	if c.NoCache {
		return ""
	}
	dir, err := utils.SecDir("cache", "bond")
	if err != nil {
		slog.WarnContext(ctx, "创建美债缓存目录失败，降级为无缓存模式", "error", err)
		return ""
	}
	return dir
}

// latestWindow 是查询最新收益率时回看的天数，覆盖长假等连续休市。
const latestWindow = 10 * 24 * time.Hour

// Latest 返回截至今天最近 10 天内的最新一条收益率，没有数据时返回 nil。
// 前值与变动由 provider 按已拉取年度的全部记录计算后再裁剪到窗口，所以窗口内第一条记录的前值
// 可以是窗口外（同年或已拉取的前一年）的前一交易日；只有已拉取最早年份的首个交易日 YClose 为 -1。
func Latest(ctx context.Context, query Common) (*bond.BondYieldItem, error) {
	end := query.now()
	resp, err := bond.QueryBond(ctx, &bond.QueryBondReq{
		Start:    end.Add(-latestWindow).Format(utils.LayoutYYMMDD),
		End:      end.Format(utils.LayoutYYMMDD),
		CacheDir: query.CacheDir(ctx),
		Refresh:  query.Refresh,
		Now:      query.clock(),
	})
	if err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return nil, nil
	}
	return resp.Data[len(resp.Data)-1], nil
}

// HistoryQuery 是收益率历史查询。
type HistoryQuery struct {
	Common
	// Start、End 为 YYYY-MM-DD（含两端）。
	Start, End string
}

// History 返回 [Start, End] 内每个交易日的收益率，按日期升序。
func History(ctx context.Context, query HistoryQuery) ([]*bond.BondYieldItem, error) {
	resp, err := bond.QueryBond(ctx, &bond.QueryBondReq{
		Start:    query.Start,
		End:      query.End,
		CacheDir: query.CacheDir(ctx),
		Refresh:  query.Refresh,
		Now:      query.clock(),
	})
	if err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// Tenor 是一个官方期限。
type Tenor struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Months int    `json:"months"`
}

// Tenors 是财政部公布的期限，按期限从短到长。
var Tenors = []Tenor{
	{"1m", "1个月", 1}, {"3m", "3个月", 3}, {"6m", "6个月", 6}, {"1y", "1年", 12},
	{"2y", "2年", 24}, {"3y", "3年", 36}, {"5y", "5年", 60}, {"7y", "7年", 84},
	{"10y", "10年", 120}, {"20y", "20年", 240}, {"30y", "30年", 360},
}

// Yields 把一条记录转为期限 → 收益率（%）；上游未公布的期限为 nil，真实的 0% 保留为 0。
func Yields(item *bond.BondYieldItem) map[string]*float64 {
	values := []float64{item.BC1Month, item.BC3Month, item.BC6Month, item.BC1Year, item.BC2Year, item.BC3Year,
		item.BC5Year, item.BC7Year, item.BC10Year, item.BC20Year, item.BC30Year}
	yields := make(map[string]*float64, len(Tenors))
	for i, tenor := range Tenors {
		value := values[i]
		// provider 已把非有限值记为缺失，这里再兜底，避免 JSON 编码失败。
		if item.MissingTenors[tenor.Key] || math.IsNaN(value) || math.IsInf(value, 0) {
			yields[tenor.Key] = nil
			continue
		}
		yields[tenor.Key] = &value
	}
	return yields
}
