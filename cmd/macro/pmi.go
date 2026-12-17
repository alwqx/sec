package macro

import (
	"fmt"
	"io"
	"strconv"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newPMICLI() *cobra.Command {
	return newPMIQueryCLI("pmi", "制造业采购经理指数及生产、订单、出口订单、就业分项", printTo(printPMI))
}

// newPMIQueryCLI 创建制造业（pmi）或非制造业（nonmanufacturing-pmi）PMI 命令。
func newPMIQueryCLI(use, short string, print func(*cobra.Command, []nbs.PMIObservation) error) *cobra.Command {
	return newIndicatorCLI(indicatorCommand[[]nbs.PMIObservation]{
		use: use, short: short, standardUsage: "按统一宏观序列格式输出JSON，保留季调扩散指数和调查范围",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[[]nbs.PMIObservation], error) {
			return macroservice.CNPMI(cmd.Context(), macroservice.IndicatorQuery{Common: common, Indicator: use})
		},
		print: print,
	})
}

func printPMI(out io.Writer, items []nbs.PMIObservation) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(out, "所选月份暂无制造业 PMI 数据")
		return err
	}
	keys := []string{"manufacturing-pmi", "production", "new-orders", "new-export-orders", "employment"}
	printPMITable(out, items, keys, []string{"月份", "制造业 PMI", "生产", "新订单", "新出口订单", "从业人员"})
	_, err := fmt.Fprintln(out, "来源：国家统计局；季调扩散指数，单位 %，50 为临界点；指数水平不是产出增速，不减 100。空值显示为 —，缺少的月份不补值。")
	return err
}

func printPMITable(out io.Writer, items []nbs.PMIObservation, keys, headers []string) {
	rows := map[string]map[string]*float64{}
	var months []string
	for _, item := range items {
		if rows[item.Period] == nil {
			months = append(months, item.Period)
			rows[item.Period] = map[string]*float64{}
		}
		rows[item.Period][item.Indicator] = item.Index
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader(headers)
	for _, month := range months {
		row := []string{month}
		for _, key := range keys {
			value := "—"
			if n := rows[month][key]; n != nil {
				value = strconv.FormatFloat(*n, 'f', 1, 64)
			}
			row = append(row, value)
		}
		table.Append(row)
	}
	table.Render()
}
