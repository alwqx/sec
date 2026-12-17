package macroservice

import (
	"context"
	"testing"

	"github.com/alwqx/sec/aitool"
	"github.com/stretchr/testify/require"
)

func TestAISource(t *testing.T) {
	source := AISource()
	got := source.Indicators()
	require.Len(t, got, len(indicators))
	require.Equal(t, aitool.MacroIndicator{Region: "cn", Command: "gdp", Title: "实际GDP", Category: "增长与产出", Period: "quarter", EarliestBegin: "1992Q1"}, got[0], "分类换成中文名")
	for _, item := range got {
		require.NotEmpty(t, item.EarliestBegin, "%s.%s 必须透传 EarliestBegin", item.Region, item.Command)
		if item.Region == "us" && item.Command == "target-rate" {
			require.Equal(t, "20081216", item.DefaultBegin)
		}
		if item.Region == "cn" && item.Command == "reverse-repo-history" {
			require.Equal(t, "20240719", item.LatestEnd)
			require.Equal(t, "20150122", item.EarliestBegin)
		}
		if item.Region == "cn" && item.Command == "rrr" {
			require.Equal(t, "20060101", item.DefaultBegin)
			require.Equal(t, "20060101", item.EarliestBegin)
		}
		if item.Region == "cn" && item.Command == "treasury" {
			require.Equal(t, 364, item.MaxDays)
			require.Equal(t, "20060301", item.EarliestBegin)
		}
		if item.Region == "cn" && item.Command == "investment" {
			require.Equal(t, "202510", item.EarliestBegin)
			require.Equal(t, []aitool.MacroOption{{Flag: "sector", Label: "分项", Values: []string{"total", "manufacturing", "infrastructure", "real-estate"}}}, item.Options)
		}
	}

	_, err := source.Export(context.Background(), aitool.MacroQuery{Region: "cn", Command: "nosuch"})
	require.True(t, aitool.IsInputError(err), "清单外的指标是参数错误")
	require.ErrorContains(t, err, "未知指标")
}
