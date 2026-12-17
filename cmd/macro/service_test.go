package macro

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"testing"

	"github.com/alwqx/sec/macroservice"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// fetchedAt 是每次采集的时间戳，比较两条路径的输出时忽略。
var fetchedAt = regexp.MustCompile(`"fetched_at": "[^"]*"`)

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
