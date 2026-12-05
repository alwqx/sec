package aitool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/alwqx/sec/crossasset"
)

// align_cross_asset 的输出预算：最近 20 行，每条宏观序列最近 8 期公布记录。
const (
	crossAssetRows     = 20
	crossAssetReleases = 8
)

// CrossAssetQuery 是一次跨资产联合观察。Assets 第一个是锚；Macros 写作 region/command[:series_id]；Begin、End 为 YYYYMMDD，可为空。
type CrossAssetQuery struct {
	Assets, Macros []string
	Begin, End     string
}

// CrossAssetAligner 提供跨资产对齐（sec macro cross-asset）。MacroSource 同时实现它时，Default 注册 align_cross_asset。
type CrossAssetAligner interface {
	AlignCrossAsset(ctx context.Context, query CrossAssetQuery) (*crossasset.Result, error)
}

const crossAssetSchema = `{
  "type": "object",
  "properties": {
    "assets": {
      "type": "array", "minItems": 1, "maxItems": 4,
      "items": {"type": "string"},
      "description": "资产，第一个是锚（行即它的交易日）。写法：stock:<代码>（沪深、港股、美股，如 stock:600519、stock:$AAPL）、fx:USD/CNY 或 fx:USD/HKD（纽约 12:00 汇率）、gold:Au99.99 或 gold:Ag99.99（上海金交所）、bond:<期限>（美债收益率，1m、3m、6m、1y、2y、3y、5y、7y、10y、20y、30y）"
    },
    "macros": {
      "type": "array", "maxItems": 4,
      "items": {"type": "string"},
      "description": "宏观序列，写作 region/command[:series_id]，如 us/effr、us/target-rate、cn/lpr、cn/money:cn.m2.pbc-m2.yoy_percent；command 同 get_macro_series 的指标，series_id 省略时取第一条序列"
    },
    "begin": {"type": "string", "description": "开始日期 YYYY-MM-DD，默认结束日期前一年"},
    "end": {"type": "string", "description": "结束日期 YYYY-MM-DD，默认北京时间今天"}
  },
  "required": ["assets"],
  "additionalProperties": false
}`

// CrossAssetTool 返回 align_cross_asset：按可得时刻把宏观序列和多个资产对齐到锚资产的交易日上。
func CrossAssetTool(source CrossAssetAligner) Tool {
	return Tool{
		Name: "align_cross_asset",
		Description: "跨资产联合观察：把宏观数据与股票、汇率、黄金、美债日序列对齐到第一个资产（锚）的交易日上，每行取锚市场当日收盘或定盘时刻已经知道的最新值，" +
			"跨时区按绝对时刻比较（如纽约 12:00 汇率晚于当日 A 股收盘）。宏观按公布时点而不是所属期对齐，避免前视偏差；公布日未知的观测不参与对齐，excluded_reasons 写明原因。" +
			"返回最近 20 行和每条宏观序列最近几期的公布时点、生效日。宏观值是当前修订值，不是当时首次公布的版本，回答时应说明。",
		InputSchema: json.RawMessage(crossAssetSchema),
		Call: func(ctx context.Context, input json.RawMessage) (*Result, error) {
			var in struct {
				Assets []string `json:"assets"`
				Macros []string `json:"macros"`
				Begin  string   `json:"begin"`
				End    string   `json:"end"`
			}
			if err := Decode(input, &in); err != nil {
				return nil, err
			}
			if len(in.Assets) == 0 {
				return nil, Inputf("assets 至少要有一个资产，第一个是锚")
			}
			query := CrossAssetQuery{Assets: in.Assets, Macros: in.Macros}
			for _, field := range []struct {
				name, value string
				dst         *string
			}{{"begin", in.Begin, &query.Begin}, {"end", in.End, &query.End}} {
				if field.value == "" {
					continue
				}
				date, err := time.Parse(time.DateOnly, strings.TrimSpace(field.value))
				if err != nil {
					return nil, Inputf("%s 应为 YYYY-MM-DD：%s", field.name, field.value)
				}
				*field.dst = date.Format("20060102")
			}
			result, err := source.AlignCrossAsset(ctx, query)
			if err != nil {
				if IsInputError(err) {
					return nil, err
				}
				return nil, fmt.Errorf("跨资产对齐失败：%w", err)
			}
			return crossAssetResult(result), nil
		},
	}
}

type crossAssetMacro struct {
	ID               string               `json:"id"`
	SeriesID         string               `json:"series_id"`
	Definition       string               `json:"definition,omitempty"`
	Unit             string               `json:"unit"`
	Frequency        string               `json:"frequency"`
	PublicationBasis string               `json:"publication_basis,omitempty"`
	PointInTime      bool                 `json:"point_in_time"`
	AlignedCount     int                  `json:"aligned_count"`
	ExcludedCount    int                  `json:"excluded_count"`
	ExcludedReasons  []string             `json:"excluded_reasons,omitempty"`
	RecentReleases   []crossasset.Release `json:"recent_releases"`
}

type crossAssetData struct {
	Begin       string                  `json:"begin"`
	End         string                  `json:"end"`
	Anchor      string                  `json:"anchor"`
	Markets     []crossasset.MarketInfo `json:"markets"`
	Assets      []crossasset.Asset      `json:"assets"`
	Macros      []crossAssetMacro       `json:"macros"`
	TotalRows   int                     `json:"total_rows"`
	Rows        []crossasset.Row        `json:"rows"`
	RowsOmitted int                     `json:"rows_omitted,omitempty"`
}

func crossAssetResult(r *crossasset.Result) *Result {
	data := crossAssetData{Begin: r.Begin, End: r.End, Anchor: r.Anchor, Markets: r.Markets, Assets: r.Assets, TotalRows: len(r.Rows), Macros: []crossAssetMacro{}, Rows: r.Rows}
	if len(data.Rows) > crossAssetRows {
		data.RowsOmitted = len(data.Rows) - crossAssetRows
		data.Rows = data.Rows[data.RowsOmitted:]
	}
	for _, m := range r.Macros {
		releases := m.Releases
		if len(releases) > crossAssetReleases {
			releases = releases[len(releases)-crossAssetReleases:]
		}
		data.Macros = append(data.Macros, crossAssetMacro{ID: m.ID, SeriesID: m.SeriesID, Definition: m.Definition, Unit: m.Unit, Frequency: m.Frequency,
			PublicationBasis: m.PublicationBasis, PointInTime: m.PointInTime, AlignedCount: m.AlignedCount, ExcludedCount: m.ExcludedCount,
			ExcludedReasons: m.ExcludedReasons, RecentReleases: releases})
	}
	result := NewResult("align_cross_asset", "东方财富、美联储 H.10（FRED）、上海黄金交易所、美国财政部及各宏观官方来源", data)
	result.AsOf = r.End
	result.Notes = append(result.Notes, r.Notes...)
	result.Notes = append(result.Notes, "每行的资产值 date 和宏观值 period 标明实际所属日或所属期；effective_date 是该期在锚市场第一次可用的交易日，由后端计算，直接引用")
	if data.RowsOmitted > 0 {
		result.Notes = append(result.Notes, fmt.Sprintf("共 %d 行，只返回最近 %d 行；需要更早的行请缩短区间", data.TotalRows, crossAssetRows))
	}
	return result
}
