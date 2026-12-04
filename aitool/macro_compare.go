package aitool

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alwqx/sec/provider/macrodata"
)

// MacroComparer 提供中美宏观指标对照（sec macro compare）。MacroSource 同时实现它时，Default 注册 compare_cn_us_macro。
type MacroComparer interface {
	CompareMacro(ctx context.Context, pair string) ([]macrodata.Comparison, error)
}

// MacroCompareTool 返回 compare_cn_us_macro：中美配对指标的最新值、近期变化、口径差异说明和（仅可比配对的）中美差值。
func MacroCompareTool(source MacroComparer) Tool {
	pairs := macrodata.ComparisonPairs()
	ids := make([]string, 0, len(pairs))
	var list strings.Builder
	for i, pair := range pairs {
		ids = append(ids, pair.ID)
		if i > 0 {
			list.WriteString("、")
		}
		mark := "不可比"
		if pair.Comparable {
			mark = "可比"
		}
		fmt.Fprintf(&list, "%s %s（%s）", pair.ID, pair.Title, mark)
	}
	schema, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pair": map[string]any{
				"type": "string", "enum": ids,
				"description": "只看一组配对，不传时返回全部：" + list.String(),
			},
		},
		"additionalProperties": false,
	})
	return Tool{
		Name: "compare_cn_us_macro",
		Description: "并排对照中国和美国的同类宏观指标（GDP、工业、CPI、就业、消费、M2、政策利率、10年期国债），返回两侧最新值、前值和近期变化，以及每组的口径差异说明。" +
			"comparable 为 false 的配对口径不同（如美国 GDP 环比折年率 vs 中国同比、美国实际 PCE vs 中国名义社零），只能并排描述，不要计算中美差值或比较高低；" +
			"comparable 为 true 时 spread 是后端按同一所属期算出的中国减美国差值，直接引用，不要自行相减。回答时应说明 methodology。",
		InputSchema: schema,
		Call: func(ctx context.Context, input json.RawMessage) (*Result, error) {
			var in struct {
				Pair string `json:"pair"`
			}
			if err := Decode(input, &in); err != nil {
				return nil, err
			}
			pair := strings.ToLower(strings.TrimSpace(in.Pair))
			if pair != "" && !slices.Contains(ids, pair) {
				return nil, Inputf("没有配对 %s，可选：%s", in.Pair, strings.Join(ids, "、"))
			}
			items, err := source.CompareMacro(ctx, pair)
			if err != nil {
				if IsInputError(err) {
					return nil, err
				}
				return nil, fmt.Errorf("中美宏观对照查询失败：%w", err)
			}
			return macroCompareResult(items), nil
		},
	}
}

type macroCompareValue struct {
	Label              string        `json:"label"`
	SeriesID           string        `json:"series_id"`
	Unit               string        `json:"unit,omitempty"`
	SeasonalAdjustment string        `json:"seasonal_adjustment,omitempty"`
	Latest             *float64      `json:"latest"`
	Preliminary        bool          `json:"preliminary,omitempty"`
	Stale              bool          `json:"stale,omitempty"`
	Summary            *macroSummary `json:"summary,omitempty"`
	Error              string        `json:"error,omitempty"`
}

type macroCompareSpread struct {
	Period      string   `json:"period"`
	CNMinusUS   *float64 `json:"cn_minus_us"`
	Unit        string   `json:"unit"`
	BasisPoints *float64 `json:"basis_points,omitempty"`
	Higher      string   `json:"higher"`
	Preliminary bool     `json:"preliminary,omitempty"`
	Note        string   `json:"note,omitempty"`
}

type macroCompareItem struct {
	ID                  string              `json:"id"`
	Title               string              `json:"title"`
	Comparable          bool                `json:"comparable"`
	Methodology         string              `json:"methodology"`
	NotComparableReason string              `json:"not_comparable_reason,omitempty"`
	CN                  []macroCompareValue `json:"cn"`
	US                  []macroCompareValue `json:"us"`
	Spread              *macroCompareSpread `json:"spread"`
	NoSpreadReason      string              `json:"no_spread_reason,omitempty"`
}

func macroCompareResult(items []macrodata.Comparison) *Result {
	data := make([]macroCompareItem, 0, len(items))
	stale := false
	for _, item := range items {
		out := macroCompareItem{ID: item.ID, Title: item.Title, Comparable: item.Comparable, Methodology: item.Methodology,
			NotComparableReason: item.NotComparableReason, CN: compareValues(item.CNValues), US: compareValues(item.USValues), NoSpreadReason: item.SpreadReasonText}
		if s := item.Spread; s != nil {
			out.Spread = &macroCompareSpread{Period: macroPeriodText(s.Period), CNMinusUS: rounded(&s.CNMinusUS, 2), Unit: s.Unit,
				BasisPoints: rounded(s.BasisPoints, 1), Higher: s.Higher, Preliminary: s.DerivedFromPreliminary, Note: s.Note}
		}
		for _, v := range append(append([]macrodata.ComparisonValue{}, item.CNValues...), item.USValues...) {
			stale = stale || v.Stale
		}
		data = append(data, out)
	}
	result := NewResult("compare_cn_us_macro", "国家统计局、人民银行、中债、BEA、BLS、美联储、美国财政部等官方数据", data)
	result.Notes = append(result.Notes,
		"comparable 为 false 的配对只能并排描述，不要计算中美差值、不要说哪国更高；口径差异见 methodology 和 not_comparable_reason",
		"spread 由后端按同一所属期计算（中国减美国），两侧最新期不同时取共同最新所属期并在 note 说明；为 null 时见 no_spread_reason",
		"summary 的变化量由后端计算：利率、增速类为百分点，水平值附涨跌幅；change 为 null 时 reason 说明原因")
	if stale {
		result.Notes = append(result.Notes, "stale 为 true 的序列可能尚未发布最新一期或缓存未刷新")
	}
	return result
}

func compareValues(values []macrodata.ComparisonValue) []macroCompareValue {
	out := make([]macroCompareValue, 0, len(values))
	for _, v := range values {
		item := macroCompareValue{Label: v.Label, SeriesID: v.SeriesID, Unit: v.Unit, SeasonalAdjustment: v.SeasonalAdjustment, Stale: v.Stale, Error: v.Error, Summary: newMacroSummary(v.Summary)}
		if v.Summary != nil && v.Summary.Latest != nil {
			p := v.Summary.Latest
			item.Latest = rounded(p.Value, 4)
			item.Preliminary = (p.Preliminary != nil && *p.Preliminary) || (p.DerivedFromPreliminary != nil && *p.DerivedFromPreliminary)
		}
		out = append(out, item)
	}
	return out
}
