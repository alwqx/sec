package macroservice

import (
	"context"
	"fmt"
	"time"

	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/macrodata"
)

// USProductionQuery 是美国工业生产（industrial-production）或产能利用率（capacity-utilization）查询；Begin、End 为 YYYYMM。
type USProductionQuery struct {
	Common
	Indicator string
	// Sector 为 total 或 manufacturing。
	Sector string
}

// USProduction 查询美联储 G.17 工业生产指数或产能利用率（经FRED转接）。
func USProduction(ctx context.Context, query USProductionQuery) (*Result[*fred.ProductionResult], error) {
	req := &fred.ProductionRequest{Indicator: query.Indicator, Sector: query.Sector}
	start, err := req.EarliestMonth()
	if err != nil {
		return nil, invalid(err)
	}
	req.Begin, req.End, err = usMonths(query.Begin, query.End, query.now(), start)
	if err != nil {
		return nil, invalid(err)
	}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	cacheDir, err := query.cacheDir("fred")
	if err != nil {
		return nil, err
	}
	client := fred.NewClient(cacheDir)
	client.Refresh = query.Refresh
	result, err := client.Production(ctx, req)
	if err != nil {
		return nil, err
	}
	return &Result[*fred.ProductionResult]{Value: result, dataset: func() (*macrodata.Dataset, error) { return macrodata.Production(result) }}, nil
}

func usProductionDataset(indicator string) datasetFunc {
	return func(ctx context.Context, query Query) (*macrodata.Dataset, error) {
		sector := query.Options["sector"]
		if sector == "" {
			sector = "total"
		}
		result, err := USProduction(ctx, USProductionQuery{Common: query.Common, Indicator: indicator, Sector: sector})
		if err != nil {
			return nil, err
		}
		return result.Dataset()
	}
}

// usMonths 补全美国月度指标的默认窗口：截至UTC上个月，开始为截至月份前11个月（不早于 earliest）。
func usMonths(begin, end string, now time.Time, earliest string) (string, string, error) {
	if end == "" {
		now = now.UTC()
		end = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0).Format("200601")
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
