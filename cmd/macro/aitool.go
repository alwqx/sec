package macro

import (
	"context"
	"errors"

	"github.com/alwqx/sec/aitool"
	"github.com/alwqx/sec/crossasset"
	"github.com/alwqx/sec/provider/macrodata"
)

// AISource 把宏观目录和统一导出交给 aitool 的 get_macro_series，sec mcp 和以后的 sec ask、Desktop 对话共用。
func AISource() aitool.MacroSource { return aiSource{} }

type aiSource struct{}

func (aiSource) Indicators() []aitool.MacroIndicator {
	titles := map[string]string{}
	for _, category := range categories {
		titles[category.ID] = category.Title
	}
	out := make([]aitool.MacroIndicator, 0, len(indicators))
	for _, item := range indicators {
		indicator := aitool.MacroIndicator{
			Region: item.Region, Command: item.Command, Title: item.Title, Category: titles[item.Category],
			Period: item.Period, DefaultBegin: item.DefaultBegin, LatestEnd: item.LatestEnd, EarliestBegin: item.EarliestBegin, MaxDays: item.MaxDays,
		}
		for _, option := range item.Options {
			values := []string{}
			for _, value := range option.Values {
				values = append(values, value.Value)
			}
			indicator.Options = append(indicator.Options, aitool.MacroOption{Flag: option.Flag, Label: option.Label, Values: values})
		}
		out = append(out, indicator)
	}
	return out
}

// Export 运行指标命令的 --standard-json；指标或选项不在清单内时返回参数错误。
func (aiSource) Export(ctx context.Context, query aitool.MacroQuery) ([]byte, error) {
	raw, err := Export(ctx, ExportQuery{Region: query.Region, Command: query.Command, Begin: query.Begin, End: query.End, Options: query.Options, Summary: true})
	if errors.Is(err, ErrInvalidQuery) {
		return nil, aitool.Inputf("%v", err)
	}
	return raw, err
}

// CompareMacro 运行中美对照（sec macro compare），供 compare_cn_us_macro 使用。
func (aiSource) CompareMacro(ctx context.Context, pair string) ([]macrodata.Comparison, error) {
	items, err := Compare(ctx, pair, false)
	if errors.Is(err, ErrInvalidQuery) {
		return nil, aitool.Inputf("%v", err)
	}
	return items, err
}

// AlignCrossAsset 运行跨资产联合观察（sec macro cross-asset），供 align_cross_asset 使用。
func (aiSource) AlignCrossAsset(ctx context.Context, query aitool.CrossAssetQuery) (*crossasset.Result, error) {
	result, err := CrossAsset(ctx, CrossAssetQuery{Assets: query.Assets, Macros: query.Macros, Begin: query.Begin, End: query.End})
	if errors.Is(err, ErrInvalidQuery) {
		return nil, aitool.Inputf("%v", err)
	}
	return result, err
}
