package macroservice

import (
	"context"
	"fmt"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/pbc"
)

// CNLPRQuery 是 LPR 月度报价查询；Begin、End 为 YYYYMM。
type CNLPRQuery struct{ Common }

// CNLPR 查询1年期、5年期以上LPR月度报价（人民银行授权全国银行间同业拆借中心公布）。
func CNLPR(ctx context.Context, query CNLPRQuery) (*Result[[]pbc.LPRObservation], error) {
	begin, end, err := cnMonths(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	req := pbc.LPRRequest{Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return nil, invalid(err)
	}
	cacheDir, err := query.cacheDir("pbc")
	if err != nil {
		return nil, err
	}
	client := pbc.NewClient(cacheDir)
	client.Refresh = query.Refresh
	items, err := client.LPR(ctx, req)
	if err != nil {
		return nil, err
	}
	return &Result[[]pbc.LPRObservation]{Value: items, dataset: func() (*macrodata.Dataset, error) { return macrodata.LPR(items, begin, end) }}, nil
}

func cnLPRDataset(ctx context.Context, query Query) (*macrodata.Dataset, error) {
	result, err := CNLPR(ctx, CNLPRQuery{Common: query.Common})
	if err != nil {
		return nil, err
	}
	return result.Dataset()
}

// cnMonths 补全中国月度指标的默认窗口：截至本地时区上个月，开始为截至月份前11个月。
func cnMonths(begin, end string, now time.Time) (string, string, error) {
	if end == "" {
		end = now.AddDate(0, 0, -now.Day()).Format("200601")
	}
	if begin == "" {
		date, err := time.Parse("200601", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至月份: %s", end)
		}
		begin = date.AddDate(0, -11, 0).Format("200601")
	}
	return begin, end, nil
}
