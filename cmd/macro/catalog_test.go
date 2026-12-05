package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// 新增或改名的命令必须同步到指标清单，选项也必须是命令实际支持的参数。
func TestIndicatorsMatchCommands(t *testing.T) {
	root := NewMacroCLI()
	categoryIDs := map[string]bool{}
	for _, category := range Categories() {
		categoryIDs[category.ID] = true
	}
	for _, region := range []string{"cn", "us"} {
		parent, _, err := root.Find([]string{region})
		require.NoError(t, err)
		listed := map[string]bool{}
		for _, indicator := range Indicators() {
			if indicator.Region != region {
				continue
			}
			require.False(t, listed[indicator.Command], "重复指标 %s", indicator.Command)
			listed[indicator.Command] = true
			require.True(t, categoryIDs[indicator.Category], indicator.Command)
			require.Contains(t, []string{"month", "quarter", "date"}, indicator.Period, indicator.Command)
			require.NotEmpty(t, indicator.EarliestBegin, "%s %s 必须声明 EarliestBegin", region, indicator.Command)
			require.True(t, validPeriod(indicator.Period, indicator.EarliestBegin), "%s %s EarliestBegin 格式无效: %s", region, indicator.Command, indicator.EarliestBegin)
			policy, hasPolicy := macrodata.CatalogStalenessPolicy(indicator.Region, indicator.Command)
			require.True(t, hasPolicy, "%s %s 必须在 macrodata 中显式配置过期滞后窗口或豁免策略", region, indicator.Command)
			if !policy.Exempt {
				require.Greater(t, policy.LagDays, 0, "%s %s 非豁免指标必须声明正滞后天数", region, indicator.Command)
			}
			publication, hasPublication := macrodata.CatalogPublicationPolicy(indicator.Region, indicator.Command)
			require.True(t, hasPublication, "%s %s 必须在 macrodata 中显式配置观测公布日规则", region, indicator.Command)
			require.NotEmpty(t, publication.Basis, "%s %s 必须写明公布日依据", region, indicator.Command)
			if publication.Rule != macrodata.RuleSameDay {
				require.NotEmpty(t, publication.UnknownReason, "%s %s 必须写明公布日未知时的原因", region, indicator.Command)
			}
			switch indicator.Period {
			case "month":
				require.Equal(t, "monthly", policy.Frequency, "%s %s 频率不匹配", region, indicator.Command)
			case "quarter":
				require.Equal(t, "quarterly", policy.Frequency, "%s %s 频率不匹配", region, indicator.Command)
			case "date":
				require.Contains(t, []string{"daily", "weekly", "event"}, policy.Frequency, "%s %s 频率不匹配", region, indicator.Command)
			}
			if indicator.DefaultBegin != "" {
				require.True(t, validPeriod(indicator.Period, indicator.DefaultBegin), "%s %s DefaultBegin 格式无效", region, indicator.Command)
				require.GreaterOrEqual(t, indicator.DefaultBegin, indicator.EarliestBegin, "%s %s DefaultBegin 早于 EarliestBegin", region, indicator.Command)
			}
			if indicator.LatestEnd != "" {
				require.True(t, validPeriod(indicator.Period, indicator.LatestEnd), "%s %s LatestEnd 格式无效", region, indicator.Command)
				require.GreaterOrEqual(t, indicator.LatestEnd, indicator.EarliestBegin, "%s %s LatestEnd 早于 EarliestBegin", region, indicator.Command)
			}
			command, _, err := parent.Find([]string{indicator.Command})
			require.NoError(t, err)
			require.Equal(t, indicator.Command, command.Name())
			require.Equal(t, indicator.Category, command.GroupID)
			require.NotNil(t, command.Flags().Lookup("standard-json"), indicator.Command)
			require.NotNil(t, command.Flags().Lookup("summary"), "%s %s 必须支持 --summary", region, indicator.Command)
			require.NotNil(t, command.Flags().Lookup("refresh"), "%s %s 必须支持 --refresh", region, indicator.Command)
			require.NotNil(t, command.Flags().Lookup("no-cache"), "%s %s 必须支持 --no-cache", region, indicator.Command)
			for _, option := range indicator.Options {
				flag := command.Flags().Lookup(option.Flag)
				require.NotNil(t, flag, "%s --%s", indicator.Command, option.Flag)
				// 页面未改动选项时不传参数，显示的第一项必须就是命令默认值。
				if len(option.Values) > 0 {
					require.Equal(t, flag.DefValue, option.Values[0].Value, "%s --%s", indicator.Command, option.Flag)
				}
			}
		}
		for _, command := range parent.Commands() {
			if command.Name() == "overview" {
				continue
			}
			require.True(t, listed[command.Name()], "%s %s 不在指标清单内", region, command.Name())
		}
	}
}

func TestHelpGroupsIndicatorsByCategory(t *testing.T) {
	root := NewMacroCLI()
	parent, _, err := root.Find([]string{"us"})
	require.NoError(t, err)
	require.Contains(t, parent.UsageString(), "利率与收益率:")
}

func TestExportRunsStandardJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	defer gock.Off()
	mockUSTreasuryYear("2026", 200, usTreasuryFeed)
	raw, err := Export(context.Background(), ExportQuery{Region: "us", Command: "treasury", Begin: "20260101", End: "20260131", Refresh: true})
	require.NoError(t, err)
	var dataset struct {
		Region       string           `json:"region"`
		Observations []map[string]any `json:"observations"`
	}
	require.NoError(t, json.Unmarshal(raw, &dataset))
	requirePublicationJSON(t, raw)
	require.Equal(t, "US", dataset.Region)
	require.Len(t, dataset.Observations, 11)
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

func TestExportSummary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	defer gock.Off()
	mockUSTreasuryYear("2026", 200, usTreasuryFeed)
	raw, err := Export(context.Background(), ExportQuery{Region: "us", Command: "treasury", Begin: "20260101", End: "20260131", Summary: true})
	require.NoError(t, err)
	var dataset macrodata.Dataset
	require.NoError(t, json.Unmarshal(raw, &dataset))
	requirePublicationJSON(t, raw)
	require.Len(t, dataset.Summary, len(dataset.Series))
	for _, summary := range dataset.Summary {
		require.Equal(t, "daily", summary.Frequency)
		require.Equal(t, macrodata.ChangeRate, summary.ChangeKind)
	}

	// 不请求时不输出 summary。
	raw, err = Export(context.Background(), ExportQuery{Region: "us", Command: "treasury", Begin: "20260101", End: "20260131"})
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"summary"`)
}

func TestSummaryFlagRequiresStandardJSON(t *testing.T) {
	root := NewMacroCLI()
	root.SetArgs([]string{"us", "treasury", "--summary"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err := root.Execute()
	require.ErrorContains(t, err, "--summary 需要与 --standard-json 一起使用")
}

// 未列入清单的选项不会传给命令。
func TestExportIgnoresUnlistedOptions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	defer gock.Off()
	mockUSTreasuryYear("2026", 200, usTreasuryFeed)
	raw, err := Export(context.Background(), ExportQuery{Region: "us", Command: "treasury", Begin: "20260101", End: "20260131", Options: map[string]string{"json": "true"}})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"schema_version"`)
}

// 请求摘要且未指定 --begin 时，周度指标默认区间也能算出近13周变化（命令自身默认只取 12 个周六）。
func TestSummaryDefaultRangeCoversWeeklyWindow(t *testing.T) {
	defer gock.Off()
	raw, err := os.ReadFile("../../provider/fred/testdata/jobless-claims.csv")
	require.NoError(t, err)
	gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").MatchParam("id", "ICSA,CCSA").Reply(200).BodyString(string(raw))
	root := NewMacroCLI()
	root.SetArgs([]string{"us", "initial-claims", "--end", "20261017", "--standard-json", "--summary", "--no-cache"})
	var out bytes.Buffer
	root.SetOut(&out)
	require.NoError(t, root.Execute())
	var dataset macrodata.Dataset
	require.NoError(t, json.Unmarshal(out.Bytes(), &dataset))
	requirePublicationJSON(t, out.Bytes())
	require.Equal(t, "20260609", dataset.Begin)
	found := false
	for _, summary := range dataset.Summary {
		if summary.Latest == nil || summary.Latest.Period != "20261017" {
			continue
		}
		found = true
		require.Equal(t, "20260718", summary.Recent.Base.Period, summary.SeriesID)
		require.NotNil(t, summary.Recent.Change, "%s %s", summary.SeriesID, summary.Recent.ReasonText)
	}
	require.True(t, found)
}

func TestWidenSummaryBegin(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	find := func(args ...string) *cobra.Command {
		command, _, err := NewMacroCLI().Find(args)
		require.NoError(t, err)
		return command
	}
	for _, args := range [][]string{{"cn", "treasury"}, {"us", "treasury"}, {"us", "effr"}, {"us", "debt"}, {"us", "debt-cash"}, {"us", "continued-claims"}} {
		command := find(args...)
		require.NoError(t, widenSummaryBegin(command, now))
		begin, _ := command.Flags().GetString("begin")
		require.Equal(t, "20260726", begin, args)
	}
	// 显式 --end 时从截至日往前推。
	command := find("cn", "treasury")
	require.NoError(t, command.Flags().Set("end", "20260630"))
	require.NoError(t, widenSummaryBegin(command, now))
	begin, _ := command.Flags().GetString("begin")
	require.Equal(t, "20260220", begin)
	// 用户给出 --begin 时不改动。
	command = find("us", "effr")
	require.NoError(t, command.Flags().Set("begin", "20261101"))
	require.NoError(t, widenSummaryBegin(command, now))
	begin, _ = command.Flags().GetString("begin")
	require.Equal(t, "20261101", begin)
	// 月度、季度、事件型沿用命令默认值。
	for _, args := range [][]string{{"cn", "cpi"}, {"us", "gdp"}, {"us", "target-rate"}, {"us", "auctions"}, {"cn", "reverse-repo-history"}} {
		command := find(args...)
		require.NoError(t, widenSummaryBegin(command, now))
		require.False(t, command.Flags().Lookup("begin").Changed, args)
	}
}

// requirePublicationResolved 断言统一导出的每个观测都有公布日，或带原因的未知/不适用标记。
func requirePublicationResolved(t *testing.T, result macrodata.Dataset) {
	t.Helper()
	for _, s := range result.Series {
		require.NotEmpty(t, s.PublicationBasis, "序列 %s 缺少公布日依据", s.ID)
	}
	for _, o := range result.Observations {
		switch o.PublishedDateStatus {
		case macrodata.PublishedReported:
			require.NotNil(t, o.PublishedDate, "%s %s", o.SeriesID, o.Period)
		case macrodata.PublishedConvention:
			require.NotNil(t, o.PublishedDate, "%s %s", o.SeriesID, o.Period)
			require.NotNil(t, o.PublishedDateNote, "%s %s", o.SeriesID, o.Period)
		case macrodata.PublishedUnknown, macrodata.PublishedNotApplicable:
			require.Nil(t, o.PublishedDate, "%s %s", o.SeriesID, o.Period)
			require.NotNil(t, o.PublishedDateNote, "%s %s 未知公布日必须写明原因", o.SeriesID, o.Period)
		default:
			require.Failf(t, "公布日状态无效", "%s %s: %q", o.SeriesID, o.Period, o.PublishedDateStatus)
		}
	}
}

// requirePublicationJSON 对统一导出 JSON 执行 requirePublicationResolved；其他输出（原 --json、表格）忽略。
func requirePublicationJSON(t *testing.T, raw []byte) {
	t.Helper()
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil || probe["schema_version"] == nil || probe["observations"] == nil {
		return
	}
	var result macrodata.Dataset
	require.NoError(t, json.Unmarshal(raw, &result))
	requirePublicationResolved(t, result)
}
