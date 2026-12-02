package cmd

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/cmd/internal/termtable"
	"github.com/alwqx/sec/provider/eastmoney"
)

// queryHKDividends 在测试中替换。
var queryHKDividends = eastmoney.GetHKDividends

// hkDividends 查询港股分配，code 是 5 位港股代码。没有记录时返回空列表（不是 nil），JSON 输出 []。
func hkDividends(ctx context.Context, code string) ([]*eastmoney.HKDividend, error) {
	dividends, err := queryHKDividends(ctx, code)
	if err != nil {
		return nil, err
	}
	if dividends == nil {
		dividends = []*eastmoney.HKDividend{}
	}
	return dividends, nil
}

// printHKDividends 输出港股分配表。现金分配列出派息币种的每股金额和折合港币，
// 东方财富按汇率折算的港币金额前加 ≈；实物分派、送股等没有金额，列出方案原文。
func printHKDividends(out io.Writer, dividends []*eastmoney.HKDividend) {
	if len(dividends) == 0 {
		fmt.Fprintln(out, "东方财富没有这只港股的分配记录")
		return
	}
	data := make([][]string, 0, len(dividends))
	for _, d := range dividends {
		plan, hkd := d.Plan, "-"
		if d.Amount != nil {
			plan = d.Currency + " " + strconv.FormatFloat(*d.Amount, 'f', -1, 64)
			if d.Scrip {
				plan += "（可选以股代息）"
			}
		}
		if d.HKDAmount != nil {
			hkd = strconv.FormatFloat(*d.HKDAmount, 'f', -1, 64)
			if d.HKDEstimated {
				hkd = "≈" + hkd
			}
		}
		data = append(data, []string{d.NoticeDate, d.FiscalYear, d.Type, plan, hkd, dash(d.ExDate), dash(d.PayDate)})
	}
	headers := []string{"公告日期", "财年", "类型", "每股派息", "折合港币", "除净日", "派息日"}
	table := termtable.New(out, headers, termtable.LeftHeader, termtable.Compact)
	table.AppendBulk(data)
	table.Render()
	fmt.Fprintln(out, "东方财富港股分红派息；≈ 表示东方财富按汇率折算的港币金额，不是公司公告的派息汇率；未派发的期间不列出。")
}
