package cmd

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alwqx/sec/aitool"
	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/cmd/macro"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/telemetry"
	"github.com/alwqx/sec/types"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestPrintSecs(t *testing.T) {
	// 1. empty
	printSecs(os.Stdout, nil)
	printSecs(os.Stdout, []*sina.BasicSecurity{})

	// 2. common
	secs := []*sina.BasicSecurity{
		{
			Name:   "龙芯中科",
			ExCode: "SH688047",
		},
		{
			Name:   "立讯精密",
			ExCode: "SZ002475",
		},
	}
	printSecs(os.Stdout, secs)
}

func TestPrintDividends(t *testing.T) {
	// 1. nil or empty
	printDividends(os.Stdout, nil)
	printDividends(os.Stdout, []sina.Dividend{})

	dids := []sina.Dividend{
		{
			PublicDate:     "2024-07-04",
			RecordDate:     "2024-07-10",
			DividendedDate: "2024-07-11",
			Shares:         12,
			AddShares:      2.45,
			Bonus:          2.3,
		},
		{
			PublicDate:     "2023-07-04",
			RecordDate:     "2023-07-10",
			DividendedDate: "2023-07-11",
			Shares:         22,
			AddShares:      3.05,
			Bonus:          0.3,
		},
	}
	printDividends(os.Stdout, dids)
}

func TestVersionHandler(t *testing.T) {
	// version.Version=
	versionHandler(nil, nil)
}

// A 股的 --json 带今天的申万行业；查询失败时是 null 加说明。
func TestInfoJSONSWIndustry(t *testing.T) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	a := &classify.Assignment{Scheme: classify.SW2021, Code: "270107", Levels: []classify.Industry{
		{Code: "270000", Name: "电子", Level: 1}, {Code: "270100", Name: "半导体", Level: 2, ParentCode: "270000"},
		{Code: "270107", Name: "集成电路封测", Level: 3, ParentCode: "270100"}}}
	require.NoError(t, printInfoJSON(cmd, "SH600584", &sina.CorpProfile{Name: "长电科技"}, &types.InfoOptions{ExCode: "SH600584"}, a, "", &classify.GICSMapping{Sector: classify.GICSInfoTech, From: classify.SW2021, SourceCode: "270000", SourceName: "电子"}))
	var data struct {
		SWIndustry *classify.Assignment  `json:"sw_industry"`
		Note       *string               `json:"sw_industry_note"`
		GICS       *classify.GICSMapping `json:"gics"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &data))
	require.Equal(t, "集成电路封测", data.SWIndustry.Level(3))
	require.Nil(t, data.Note)
	require.Equal(t, "45", data.GICS.Sector.Code)

	out.Reset()
	require.NoError(t, printInfoJSON(cmd, "SH600584", &sina.CorpProfile{Name: "长电科技"}, &types.InfoOptions{ExCode: "SH600584"}, nil, "申万行业查询失败：超时", nil))
	var raw map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &raw))
	require.Contains(t, raw, "sw_industry")
	require.Nil(t, raw["sw_industry"])
	require.Equal(t, "申万行业查询失败：超时", raw["sw_industry_note"])
	require.Contains(t, raw, "gics")
	require.Nil(t, raw["gics"])
}

func TestTelemetryCommandsRegistered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("SEC_TELEMETRY", "")
	t.Setenv("CI", "")

	for _, args := range [][]string{
		{"config", "telemetry", "status", "--json"},
		{"telemetry", "inspect", "--json"},
	} {
		root := NewCLI()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(args)
		require.NoError(t, root.Execute(), "args=%v", args)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(out.Bytes(), &decoded), "args=%v", args)
	}
}

// TestTelemetryWhitelistSync 确保 telemetry 包中的 CLI 命令、MCP 工具和 Desktop/Web API 路由白名单
// 与实际注册表保持 1:1 同步，防止新增或删除入口后产生漂移。
func TestTelemetryWhitelistSync(t *testing.T) {
	t.Run("cli commands", func(t *testing.T) {
		root := NewCLI()
		var got []string
		var walk func(*cobra.Command)
		walk = func(c *cobra.Command) {
			for _, sub := range c.Commands() {
				got = append(got, strings.TrimPrefix(sub.CommandPath(), "sec "))
				walk(sub)
			}
		}
		walk(root)
		slices.Sort(got)
		require.Equal(t, telemetry.AllowedCLICommands(), got, "新增或修改 CLI 命令时请同步更新 telemetry.allowedCLICommands")
	})

	t.Run("mcp tools", func(t *testing.T) {
		reg := aitool.Default(macro.AISource())
		var got []string
		for _, tool := range reg.Tools() {
			got = append(got, tool.Name)
		}
		slices.Sort(got)
		require.Equal(t, telemetry.AllowedMCPTools(), got, "新增或修改 MCP 工具时请同步更新 telemetry.allowedMCPTools")
	})

	t.Run("desktop api routes", func(t *testing.T) {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, filepath.Join("..", "desktop", "app", "server.go"), nil, 0)
		require.NoError(t, err)
		var got []string
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Handle" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if strings.Contains(pattern, " /api/v1/") {
				got = append(got, pattern)
			}
			return true
		})
		slices.Sort(got)
		require.Equal(t, telemetry.AllowedAPIRoutes(), got, "新增或修改 desktop/app /api/v1/* 路由时请同步更新 telemetry.allowedAPIRoutes")
	})
}
