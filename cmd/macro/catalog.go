package macro

import (
	"context"

	"github.com/alwqx/sec/macroservice"
	"github.com/spf13/cobra"
)

// ErrInvalidQuery 表示请求的指标、区间或选项无效；与 macroservice.ErrInvalidQuery 是同一个哨兵。
var ErrInvalidQuery = macroservice.ErrInvalidQuery

// 指标目录与统一导出类型，定义在 macroservice。
type (
	Category    = macroservice.Category
	OptionValue = macroservice.OptionValue
	Option      = macroservice.Option
	Indicator   = macroservice.Indicator
	ExportQuery = macroservice.ExportQuery
)

// Categories 返回全部主题分类。
func Categories() []Category { return macroservice.Categories() }

// Indicators 返回全部宏观指标，按分类和展示顺序排列。
func Indicators() []Indicator { return macroservice.Indicators() }

// Export 返回指标的统一格式 JSON（与命令的 --standard-json 输出一致）。
func Export(ctx context.Context, query ExportQuery) ([]byte, error) {
	return macroservice.Export(ctx, query)
}

// applyCategoryGroups 让 --help 按主题分类列出 parent 下的指标命令。
func applyCategoryGroups(parent *cobra.Command, region string) {
	for _, category := range macroservice.Categories() {
		parent.AddGroup(&cobra.Group{ID: category.ID, Title: category.Title + ":"})
	}
	for _, indicator := range macroservice.Indicators() {
		if indicator.Region != region {
			continue
		}
		for _, command := range parent.Commands() {
			if command.Name() == indicator.Command {
				command.GroupID = indicator.Category
			}
		}
	}
}
