package macro

import (
	"encoding/json"
	"io"

	"github.com/alwqx/sec/macroservice"
	"github.com/spf13/cobra"
)

// 指标命令只做两件事：把 flag 转成服务层（macroservice）查询，再按 --standard-json、--json 或表格渲染结果。
// 取数、默认窗口和参数校验都在服务层；newIndicatorCLI 负责其余样板（通用 flag、--standard-json/--summary、输出分支）。

// indicatorCommand 描述一个指标命令中各不相同的部分。
type indicatorCommand[T any] struct {
	use, short, long string
	aliases          []string
	// standardUsage 是 --standard-json 的说明。
	standardUsage string
	// fetch 读取命令自己的 flag，连同通用查询参数调用服务层。
	fetch func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[T], error)
	// prepare 可选，在输出原始结果（--json、表格）前校验或裁剪，--standard-json 不经过它。
	prepare func(cmd *cobra.Command, value T) (T, error)
	// print 渲染表格。
	print func(cmd *cobra.Command, value T) error
	// json 可选，返回 --json 输出的内容；为空时输出 provider 原始结果。
	json func(value T) any
}

// newIndicatorCLI 用通用 flag 创建指标命令；调用方再按需调整 flag 说明或添加命令自己的 flag。
func newIndicatorCLI[T any](spec indicatorCommand[T]) *cobra.Command {
	command := &cobra.Command{Use: spec.use, Aliases: spec.aliases, Short: spec.short, Long: spec.long, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		result, err := spec.fetch(cmd, serviceCommon(cmd))
		if err != nil {
			return err
		}
		return renderResult(cmd, result, spec)
	}}
	addQueryFlags(command)
	addStandardJSONFlag(command, spec.standardUsage)
	return command
}

// printTo 把只需要输出流的表格函数适配为 indicatorCommand.print。
func printTo[T any](print func(io.Writer, T) error) func(*cobra.Command, T) error {
	return func(cmd *cobra.Command, value T) error { return print(cmd.OutOrStdout(), value) }
}

// serviceCommon 读取所有指标共用的 --begin、--end、--refresh、--no-cache。
func serviceCommon(cmd *cobra.Command) macroservice.Common {
	begin, _ := cmd.Flags().GetString("begin")
	end, _ := cmd.Flags().GetString("end")
	refresh, _ := cmd.Flags().GetBool("refresh")
	noCache, _ := cmd.Flags().GetBool("no-cache")
	return macroservice.Common{Begin: begin, End: end, Refresh: refresh, NoCache: noCache}
}

// renderResult 输出服务层结果：--standard-json 输出统一数据集，--json 输出 provider 原始结果，否则渲染表格。
// 只用到 spec 的 prepare、print、json。
func renderResult[T any](cmd *cobra.Command, result *macroservice.Result[T], spec indicatorCommand[T]) error {
	if standard, _ := cmd.Flags().GetBool("standard-json"); standard {
		dataset, err := result.Dataset()
		return writeDataset(cmd, dataset, err)
	}
	value := result.Value
	if spec.prepare != nil {
		var err error
		if value, err = spec.prepare(cmd, value); err != nil {
			return err
		}
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		if spec.json != nil {
			return encoder.Encode(spec.json(value))
		}
		return encoder.Encode(value)
	}
	return spec.print(cmd, value)
}

// flagString、flagBool 读取命令自己的 flag；flag 已在命令上注册，忽略错误。
func flagString(cmd *cobra.Command, name string) string {
	value, _ := cmd.Flags().GetString(name)
	return value
}

func flagBool(cmd *cobra.Command, name string) bool {
	value, _ := cmd.Flags().GetBool(name)
	return value
}
