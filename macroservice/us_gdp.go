package macroservice

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/macrodata"
)

// USGDPQuery 是美国实际GDP查询；Begin、End 为 YYYYQn。
type USGDPQuery struct {
	Common
	// Vintages 附带 BEA 官方发布版本档案（仅 CLI 表格与 --json 展示，统一数据集不使用）。
	Vintages bool
}

// USGDP 查询美国实际GDP（BEA，经FRED转接）。
func USGDP(ctx context.Context, query USGDPQuery) (*Result[*fred.GDPResult], error) {
	begin, end, err := usGDPQuarters(query.Begin, query.End, query.now())
	if err != nil {
		return nil, invalid(err)
	}
	cacheDir, err := query.cacheDir("fred")
	if err != nil {
		return nil, err
	}
	client := fred.NewClient(cacheDir)
	client.Refresh = query.Refresh
	result, err := client.GDP(ctx, &fred.GDPRequest{Begin: begin, End: end, Vintages: query.Vintages})
	if err != nil {
		return nil, err
	}
	return &Result[*fred.GDPResult]{Value: result, dataset: func() (*macrodata.Dataset, error) { return macrodata.USGDP(result) }}, nil
}

func usGDPDataset(ctx context.Context, query Query) (*macrodata.Dataset, error) {
	result, err := USGDP(ctx, USGDPQuery{Common: query.Common})
	if err != nil {
		return nil, err
	}
	return result.Dataset()
}

// usGDPQuarters 补全默认窗口：截至UTC上一个已结束季度，开始为截至季度前7个季度（不早于1947Q1）。
func usGDPQuarters(begin, end string, now time.Time) (string, string, error) {
	if end == "" {
		now = now.UTC()
		q := now.Year()*4 + (int(now.Month())-1)/3 - 1
		end = fmt.Sprintf("%04dQ%d", q/4, q%4+1)
	}
	if err := (&fred.GDPRequest{Begin: end, End: end}).Validate(); err != nil {
		return "", "", err
	}
	if begin == "" {
		year, _ := strconv.Atoi(end[:4])
		q := year*4 + int(end[5]-'1') - 7
		begin = fmt.Sprintf("%04dQ%d", q/4, q%4+1)
		if begin < "1947Q1" {
			begin = "1947Q1"
		}
	}
	if err := (&fred.GDPRequest{Begin: begin, End: end}).Validate(); err != nil {
		return "", "", err
	}
	return begin, end, nil
}
