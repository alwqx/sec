package macro

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alwqx/sec/macroservice"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// fetchedAt 是每次采集的时间戳，比较两条路径的输出时忽略。
var fetchedAt = regexp.MustCompile(`"fetched_at": "[^"]*"`)

// 服务层登记的指标与指标清单一一对应，Export 不再有进程内执行命令的旧路径。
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
	require.Equal(t, listed, macroservice.Commands())
	// 清单中的选项 flag 与服务层登记的选项键一致，避免增删选项时两边漂移。
	for _, indicator := range indicators {
		var flags []string
		for _, option := range indicator.Options {
			flags = append(flags, option.Flag)
		}
		slices.Sort(flags)
		registered := macroservice.Options(indicator.Region, indicator.Command)
		slices.Sort(registered)
		require.Equal(t, flags, registered, "%s %s", indicator.Region, indicator.Command)
	}
}

// TestExportServiceMatchesCommand 比较 Export 与 CLI --standard-json [--summary] 的输出，逐字节一致（忽略 fetched_at）。
// 两者都调用服务层，这里验证的是 Export 与命令包装层（flag 解析、--summary 放宽、渲染）一致；
// 与迁移前实现的一致性在 PR 中用 main 分支逐字节对比过。
func TestExportServiceMatchesCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	defer gock.Off()
	fred := func(name string) func() {
		raw, err := os.ReadFile("../../provider/fred/testdata/" + name)
		require.NoError(t, err)
		return func() {
			gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").Reply(200).BodyString(string(raw))
		}
	}
	for _, test := range []struct {
		name  string
		mock  func()
		query ExportQuery
	}{
		{"gdp", fred("us-gdp.csv"), ExportQuery{Region: "us", Command: "gdp", Begin: "2026Q1", End: "2026Q2"}},
		{"industrial-production", fred("production.csv"), ExportQuery{Region: "us", Command: "industrial-production", Begin: "202401", End: "202402"}},
		{"capacity-utilization manufacturing", fred("production.csv"), ExportQuery{Region: "us", Command: "capacity-utilization", Begin: "202402", End: "202402", Options: map[string]string{"sector": "manufacturing"}}},
		{"lpr", func() { mockLPR(t) }, ExportQuery{Region: "cn", Command: "lpr", Begin: "202505", End: "202505"}},
		// 不指定区间时走默认窗口（及 --summary 的开始日期放宽判断）。
		{"industrial-production default window", fred("production.csv"), ExportQuery{Region: "us", Command: "industrial-production"}},
	} {
		for _, summary := range []bool{false, true} {
			query := test.query
			query.Summary, query.Refresh = summary, true
			require.True(t, macroservice.Supports(query.Region, query.Command))
			test.mock()
			got, err := Export(context.Background(), query)
			require.NoError(t, err, test.name)

			// CLI 的 --standard-json 与 Export 输出一致。
			test.mock()
			args := []string{query.Region, query.Command, "--standard-json", "--refresh"}
			if query.Begin != "" {
				args = append(args, "--begin", query.Begin)
			}
			if query.End != "" {
				args = append(args, "--end", query.End)
			}
			if summary {
				args = append(args, "--summary")
			}
			for flag, value := range query.Options {
				args = append(args, "--"+flag, value)
			}
			root := NewMacroCLI()
			var out bytes.Buffer
			root.SetArgs(args)
			root.SetOut(&out)
			require.NoError(t, root.Execute())
			require.Equal(t, string(fetchedAt.ReplaceAll(out.Bytes(), nil)), string(fetchedAt.ReplaceAll(got, nil)), "%s summary=%v", test.name, summary)
		}
	}
	require.True(t, gock.IsDone())
}

// 已迁移指标的覆盖范围等参数错误由服务层返回，可用 errors.Is 判断，文案与命令一致。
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
