package macroservice

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

func TestCatalogEntriesValid(t *testing.T) {
	categoryIDs := map[string]bool{}
	for _, category := range categories {
		categoryIDs[category.ID] = true
	}
	seen := map[[2]string]bool{}
	for _, indicator := range indicators {
		k := [2]string{indicator.Region, indicator.Command}
		require.False(t, seen[k], "重复指标 %s %s", indicator.Region, indicator.Command)
		seen[k] = true
		require.True(t, categoryIDs[indicator.Category], "%s %s", indicator.Region, indicator.Command)
		require.Contains(t, []string{"month", "quarter", "date"}, indicator.Period, "%s %s", indicator.Region, indicator.Command)
		require.NotEmpty(t, indicator.EarliestBegin, "%s %s 必须声明 EarliestBegin", indicator.Region, indicator.Command)
		require.True(t, validPeriod(indicator.Period, indicator.EarliestBegin), "%s %s EarliestBegin 格式无效: %s", indicator.Region, indicator.Command, indicator.EarliestBegin)
		policy, hasPolicy := macrodata.CatalogStalenessPolicy(indicator.Region, indicator.Command)
		require.True(t, hasPolicy, "%s %s 必须在 macrodata 中显式配置过期滞后窗口或豁免策略", indicator.Region, indicator.Command)
		if !policy.Exempt {
			require.Greater(t, policy.LagDays, 0, "%s %s 非豁免指标必须声明正滞后天数", indicator.Region, indicator.Command)
		}
		publication, hasPublication := macrodata.CatalogPublicationPolicy(indicator.Region, indicator.Command)
		require.True(t, hasPublication, "%s %s 必须在 macrodata 中显式配置观测公布日规则", indicator.Region, indicator.Command)
		require.NotEmpty(t, publication.Basis, "%s %s 必须写明公布日依据", indicator.Region, indicator.Command)
		if publication.Rule != macrodata.RuleSameDay {
			require.NotEmpty(t, publication.UnknownReason, "%s %s 必须写明公布日未知时的原因", indicator.Region, indicator.Command)
		}
		switch indicator.Period {
		case "month":
			require.Equal(t, "monthly", policy.Frequency, "%s %s 频率不匹配", indicator.Region, indicator.Command)
		case "quarter":
			require.Equal(t, "quarterly", policy.Frequency, "%s %s 频率不匹配", indicator.Region, indicator.Command)
		case "date":
			require.Contains(t, []string{"daily", "weekly", "event"}, policy.Frequency, "%s %s 频率不匹配", indicator.Region, indicator.Command)
		}
		if indicator.DefaultBegin != "" {
			require.True(t, validPeriod(indicator.Period, indicator.DefaultBegin), "%s %s DefaultBegin 格式无效", indicator.Region, indicator.Command)
			require.GreaterOrEqual(t, indicator.DefaultBegin, indicator.EarliestBegin, "%s %s DefaultBegin 早于 EarliestBegin", indicator.Region, indicator.Command)
		}
		if indicator.LatestEnd != "" {
			require.True(t, validPeriod(indicator.Period, indicator.LatestEnd), "%s %s LatestEnd 格式无效", indicator.Region, indicator.Command)
			require.GreaterOrEqual(t, indicator.LatestEnd, indicator.EarliestBegin, "%s %s LatestEnd 早于 EarliestBegin", indicator.Region, indicator.Command)
		}
	}
}

// 服务层登记的指标与指标清单一一对应，选项 flag 也与登记的选项键一致。
func TestServiceCommandsMatchCatalog(t *testing.T) {
	var listed [][2]string
	for _, indicator := range indicators {
		listed = append(listed, [2]string{indicator.Region, indicator.Command})
	}
	slices.SortFunc(listed, func(a, b [2]string) int {
		if a[0] != b[0] {
			return strings.Compare(a[0], b[0])
		}
		return strings.Compare(a[1], b[1])
	})
	require.Equal(t, listed, Commands())
	for _, indicator := range indicators {
		var flags []string
		for _, option := range indicator.Options {
			flags = append(flags, option.Flag)
		}
		slices.Sort(flags)
		registered := Options(indicator.Region, indicator.Command)
		slices.Sort(registered)
		require.Equal(t, flags, registered, "%s %s", indicator.Region, indicator.Command)
	}
}

func TestExportRejectsUnlistedQuery(t *testing.T) {
	for name, query := range map[string]ExportQuery{
		"unknown region":  {Region: "uk", Command: "cpi"},
		"unknown command": {Region: "us", Command: "nope"},
		"bad value":       {Region: "us", Command: "trade", Options: map[string]string{"component": "--json"}},
		"bad switch":      {Region: "cn", Command: "unemployment", Options: map[string]string{"age-groups": "yes"}},
		"bad month":       {Region: "cn", Command: "cpi", Begin: "2026/01"},
		"month 13":        {Region: "cn", Command: "cpi", End: "202613"},
		"bad quarter":     {Region: "us", Command: "gdp", Begin: "2026Q5"},
		"bad date":        {Region: "us", Command: "treasury", Begin: "20260230"},
		"reversed":        {Region: "us", Command: "treasury", Begin: "20260201", End: "20260101"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Export(context.Background(), query)
			require.ErrorIs(t, err, ErrInvalidQuery)
		})
	}
}

// 覆盖范围等参数错误由服务层返回，可用 errors.Is 判断，文案保留原文。
func TestExportServiceInvalidQuery(t *testing.T) {
	for _, query := range []ExportQuery{
		{Region: "us", Command: "gdp", Begin: "1946Q4", End: "1947Q1"},
		{Region: "us", Command: "capacity-utilization", Begin: "196612", End: "196701"},
		{Region: "cn", Command: "lpr", Begin: "201907", End: "201908"},
	} {
		_, err := Export(context.Background(), query)
		require.ErrorIs(t, err, ErrInvalidQuery, query.Command)
		require.NotContains(t, err.Error(), ErrInvalidQuery.Error())
	}
}

func TestOverviewRange(t *testing.T) {
	now := time.Date(2025, 7, 10, 0, 0, 0, 0, time.UTC)
	find := func(region, command string) Indicator {
		item, ok := findIndicator(region, command)
		require.True(t, ok, "missing %s %s", region, command)
		return item
	}
	begin, end := OverviewRange(find("cn", "retail"), now)
	require.Equal(t, "202410", begin)
	require.Empty(t, end)
	begin, _ = OverviewRange(find("us", "gdp"), now)
	require.Equal(t, "2023Q3", begin)
	begin, _ = OverviewRange(find("cn", "treasury"), now)
	require.Equal(t, "20250302", begin, "日度覆盖约三个月窗口，不超过中债单次 364 天")
	begin, _ = OverviewRange(find("us", "target-rate"), now)
	require.Equal(t, "20081216", begin, "事件型使用目录默认开始日期")
	// 已封存序列从截至日往前推算。
	item := find("cn", "reverse-repo-history")
	begin, end = OverviewRange(item, now)
	require.Equal(t, item.LatestEnd, end)
	require.Less(t, begin, end)
	// 不早于 EarliestBegin。
	begin, _ = OverviewRange(find("cn", "investment"), now)
	require.Equal(t, "202510", begin)
}
