package macro

import (
	"encoding/json"
	"io"

	"github.com/alwqx/sec/macroservice"
	"github.com/spf13/cobra"
)

// 已迁移到服务层（macroservice）的指标命令只做两件事：用 serviceCommon 等把 flag 转成查询，
// 再用 renderResult 按 --standard-json、--json 或表格渲染结果。取数、默认窗口和参数校验都在服务层。

// serviceCommon 读取所有指标共用的 --begin、--end、--refresh、--no-cache。
func serviceCommon(cmd *cobra.Command) macroservice.Common {
	begin, _ := cmd.Flags().GetString("begin")
	end, _ := cmd.Flags().GetString("end")
	refresh, _ := cmd.Flags().GetBool("refresh")
	noCache, _ := cmd.Flags().GetBool("no-cache")
	return macroservice.Common{Begin: begin, End: end, Refresh: refresh, NoCache: noCache}
}

// renderResult 输出服务层结果：--standard-json 输出统一数据集，--json 输出 provider 原始结果，否则用 print 渲染表格。
func renderResult[T any](cmd *cobra.Command, result *macroservice.Result[T], print func(io.Writer, T) error) error {
	if standard, _ := cmd.Flags().GetBool("standard-json"); standard {
		dataset, err := result.Dataset()
		return writeDataset(cmd, dataset, err)
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		return encoder.Encode(result.Value)
	}
	return print(cmd.OutOrStdout(), result.Value)
}
