package macroservice

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/alwqx/sec/provider/bls"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/pbc"
)

// quarterPattern 匹配 YYYYQ1 至 YYYYQ4。
var quarterPattern = regexp.MustCompile(`^\d{4}Q[1-4]$`)

// beijing 是中国指标默认窗口使用的时区。
var beijing = time.FixedZone("CST", 8*60*60)

// NewResult 包装 provider 结果和统一数据集适配函数；服务函数用它返回结果，调用方测试渲染时也可直接构造。
func NewResult[T any](value T, dataset func() (*macrodata.Dataset, error)) *Result[T] {
	return &Result[T]{Value: value, dataset: dataset}
}

// nonNil 把 nil 切片换成空切片，使 --json 输出 [] 而不是 null。
func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func (c Common) nbsClient() (*nbs.Client, error) {
	dir, err := c.cacheDir("nbs")
	if err != nil {
		return nil, err
	}
	client := nbs.NewClient(dir)
	client.Refresh = c.Refresh
	return client, nil
}

func (c Common) pbcClient() (*pbc.Client, error) {
	dir, err := c.cacheDir("pbc")
	if err != nil {
		return nil, err
	}
	client := pbc.NewClient(dir)
	client.Refresh = c.Refresh
	return client, nil
}

func (c Common) fredClient() (*fred.Client, error) {
	dir, err := c.cacheDir("fred")
	if err != nil {
		return nil, err
	}
	client := fred.NewClient(dir)
	client.Refresh = c.Refresh
	return client, nil
}

func (c Common) blsClient() (*bls.Client, error) {
	dir, err := c.cacheDir("bls")
	if err != nil {
		return nil, err
	}
	client := bls.NewClient(dir)
	client.Refresh = c.Refresh
	return client, nil
}

// lastMonth 是 now 所在时区的上一个月 YYYYMM。
func lastMonth(now time.Time) string {
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0).Format("200601")
}

// monthsBack 补全月度默认窗口：end 为空时用 defaultEnd，begin 为空时取截至月份前11个月（不早于 earliest）。
func monthsBack(begin, end, defaultEnd, earliest string) (string, string, error) {
	if end == "" {
		end = defaultEnd
	}
	if begin == "" {
		date, err := time.Parse("200601", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至月份: %s", end)
		}
		begin = date.AddDate(0, -11, 0).Format("200601")
		if begin < earliest {
			begin = earliest
		}
	}
	return begin, end, nil
}

// cstMonths 补全按北京时间计算的中国月度默认窗口：截至上个月，开始为截至月份前11个月（不早于 earliest）。
func cstMonths(begin, end string, now time.Time, earliest string) (string, string, error) {
	return monthsBack(begin, end, lastMonth(now.In(beijing)), earliest)
}

// lastQuarter 是 now 所在时区上一个已结束的季度 YYYYQn。
func lastQuarter(now time.Time) string {
	q := now.Year()*4 + (int(now.Month())-1)/3 - 1
	return fmt.Sprintf("%04dQ%d", q/4, q%4+1)
}

// quarters 补全季度默认窗口：end 为空时取 now 所在时区上一个已结束季度，begin 为空时取截至季度前7个季度（不早于 earliest）。
// validate 先校验截至季度，再校验整个区间，错误文案来自 provider。
func quarters(begin, end string, now time.Time, earliest string, validate func(begin, end string) error) (string, string, error) {
	if end == "" {
		end = lastQuarter(now)
	}
	if err := validate(end, end); err != nil {
		return "", "", err
	}
	if begin == "" {
		year, _ := strconv.Atoi(end[:4])
		q := year*4 + int(end[5]-'1') - 7
		begin = fmt.Sprintf("%04dQ%d", q/4, q%4+1)
		if begin < earliest {
			begin = earliest
		}
	}
	if err := validate(begin, end); err != nil {
		return "", "", err
	}
	return begin, end, nil
}

// usDays 补全美国日度默认窗口：截至 UTC 今天，开始为截至日期前29天（不早于 earliest）；截至日期格式错误时报错。
func usDays(begin, end string, now time.Time, earliest string) (string, string, error) {
	if end == "" {
		end = now.UTC().Format("20060102")
	}
	date, err := time.Parse("20060102", end)
	if err != nil || date.Format("20060102") != end {
		return "", "", fmt.Errorf("无效截至日期 %q，请使用YYYYMMDD", end)
	}
	if begin == "" {
		begin = date.AddDate(0, 0, -29).Format("20060102")
		if begin < earliest {
			begin = earliest
		}
	}
	return begin, end, nil
}

// monthly 是美国月度指标的通用流程：按 UTC 补全默认窗口（不早于 earliest），校验请求，取数并适配统一数据集。
func monthly[C, T any](ctx context.Context, query Common, earliest string, validate func(begin, end string) error,
	client func(Common) (C, error), fetch func(C, context.Context, string, string) (T, error), adapt func(T) (*macrodata.Dataset, error)) (*Result[T], error) {
	begin, end, err := usMonths(query.Begin, query.End, query.now(), earliest)
	if err != nil {
		return nil, invalid(err)
	}
	return fetchRange(ctx, query, begin, end, validate, client, fetch, adapt)
}

// fetchRange 校验已补全的区间（错误包装为参数错误），创建 provider 客户端，取数并适配统一数据集。
func fetchRange[C, T any](ctx context.Context, query Common, begin, end string, validate func(begin, end string) error,
	client func(Common) (C, error), fetch func(C, context.Context, string, string) (T, error), adapt func(T) (*macrodata.Dataset, error)) (*Result[T], error) {
	if err := validate(begin, end); err != nil {
		return nil, invalid(err)
	}
	c, err := client(query)
	if err != nil {
		return nil, err
	}
	result, err := fetch(c, ctx, begin, end)
	if err != nil {
		return nil, err
	}
	return NewResult(result, func() (*macrodata.Dataset, error) { return adapt(result) }), nil
}
