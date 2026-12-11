package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/quality"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/watchlist"
	"github.com/stretchr/testify/require"
)

func fptr(v float64) *float64 { return &v }

func runWatchCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewWatchCLI()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestWatchNoteTagCheckCLIAndJSON(t *testing.T) {
	store := watchlist.Store{Path: filepath.Join(t.TempDir(), "watchlist.json")}
	prevStore := newWatchStore
	newWatchStore = func() (watchlist.Store, error) { return store, nil }
	defer func() { newWatchStore = prevStore }()

	ctx := context.Background()
	for _, sec := range []sina.BasicSecurity{
		{Code: "600519", ExCode: "SH600519", Name: "贵州茅台", SecurityType: types.SecurityTypeStock},
		{Code: "00700", ExCode: "HK00700", Name: "腾讯控股", SecurityType: types.SecurityTypeStock},
		{Code: "BABA", ExCode: "$BABA", Name: "阿里巴巴", SecurityType: types.SecurityTypeStock},
	} {
		_, _, err := store.Add(ctx, sec)
		require.NoError(t, err)
	}

	// 1. sec watch note：写入投资逻辑与备注，查看单只与列表（文本 + --json）。
	out, err := runWatchCmd(t, "note", "600519", "--thesis", "品牌护城河与提价权", "--note", "年报后复核留存收益")
	require.NoError(t, err)
	require.Contains(t, out, "品牌护城河与提价权")
	require.Contains(t, out, "年报后复核留存收益")

	jsonOut, err := runWatchCmd(t, "note", "SH600519", "--json")
	require.NoError(t, err)
	var noteData map[string]any
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &noteData))
	require.Equal(t, "SH600519", noteData["ex_code"])
	require.Equal(t, "品牌护城河与提价权", noteData["thesis"])
	require.Equal(t, "年报后复核留存收益", noteData["note"])

	listJSON, err := runWatchCmd(t, "note", "--json")
	require.NoError(t, err)
	var noteList map[string]any
	require.NoError(t, json.Unmarshal([]byte(listJSON), &noteList))
	require.Len(t, noteList["results"].([]any), 3)

	// 2. sec watch tag：添加、汇总、移除、替换、清空（文本 + --json）。
	out, err = runWatchCmd(t, "tag", "SH600519", "能力圈内", "消费")
	require.NoError(t, err)
	require.Contains(t, out, "能力圈内, 消费")

	_, err = runWatchCmd(t, "tag", "HK00700", "互联网", "能力圈内")
	require.NoError(t, err)

	tagSumJSON, err := runWatchCmd(t, "tag", "--json")
	require.NoError(t, err)
	var tagSum map[string]any
	require.NoError(t, json.Unmarshal([]byte(tagSumJSON), &tagSum))
	firstTag := tagSum["results"].([]any)[0].(map[string]any)
	require.Equal(t, "能力圈内", firstTag["tag"])
	require.Equal(t, 2.0, firstTag["count"])

	_, err = runWatchCmd(t, "tag", "SH600519", "--remove", "消费")
	require.NoError(t, err)
	singleTagJSON, err := runWatchCmd(t, "tag", "SH600519", "--json")
	require.NoError(t, err)
	var singleTag map[string]any
	require.NoError(t, json.Unmarshal([]byte(singleTagJSON), &singleTag))
	require.Equal(t, []any{"能力圈内"}, singleTag["tags"])

	// 3. sec watch check：模板查看、勾选、单项备注、挂载 sec quality 事实参考、港股与美股外国公司提示暂不支持。
	tplJSON, err := runWatchCmd(t, "check", "--template", "--json")
	require.NoError(t, err)
	var tpl map[string]any
	require.NoError(t, json.Unmarshal([]byte(tplJSON), &tpl))
	require.Len(t, tpl["categories"].([]any), 4)
	require.Len(t, tpl["items"].([]any), 12)

	_, err = runWatchCmd(t, "check", "600519", "--check", "1,fin_roe", "--item", "1", "--note", "高端白酒商业模式简单")
	require.NoError(t, err)

	prevAnalyze := analyzeQuality
	analyzeQuality = func(_ context.Context, exCode string, _ quality.USClient) (*quality.Result, error) {
		if exCode == "$BABA" {
			return nil, fmt.Errorf("美股外国公司（20-F）暂不支持：%w", quality.ErrUnsupported)
		}
		return quality.Compute(quality.Input{
			Code:     exCode,
			Name:     "贵州茅台",
			Market:   "cn",
			Currency: "CNY",
			Years: []quality.Year{
				{Year: "2023", End: "2023-12-31", ROE: fptr(30.2), NetProfit: fptr(747), ParentNetProfit: fptr(747), OperatingCash: fptr(666), GrossMargin: fptr(92), NetMargin: fptr(51)},
				{Year: "2024", End: "2024-12-31", ROE: fptr(31.5), NetProfit: fptr(862), ParentNetProfit: fptr(862), OperatingCash: fptr(924), GrossMargin: fptr(92), NetMargin: fptr(52)},
			},
		}), nil
	}
	defer func() {
		analyzeQuality = prevAnalyze
		_ = edgar.Client{}
	}()

	checkOut, err := runWatchCmd(t, "check", "SH600519")
	require.NoError(t, err)
	require.Contains(t, checkOut, "已勾选 2 / 12 项")
	require.Contains(t, checkOut, "[✓]  1.")
	require.Contains(t, checkOut, "[✓]  7.")
	require.Contains(t, checkOut, "样本不足")
	require.Contains(t, checkOut, "高端白酒商业模式简单")
	require.Contains(t, checkOut, "不构成投资建议")

	// 港股和美股外国公司输出“暂不支持”，且不报错退出。
	hkJSON, err := runWatchCmd(t, "check", "HK00700", "--json")
	require.NoError(t, err)
	var hkView watchlist.ChecklistView
	require.NoError(t, json.Unmarshal([]byte(hkJSON), &hkView))
	require.NotNil(t, hkView.QualitySupported)
	require.False(t, *hkView.QualitySupported)
	require.Contains(t, hkView.QualityNote, "港股暂不支持")

	babaOut, err := runWatchCmd(t, "check", "$BABA")
	require.NoError(t, err)
	require.Contains(t, babaOut, "暂不支持")

	// 错误参数在 --json 模式下保持 stdout 为空。
	errOut, err := runWatchCmd(t, "note", "SH999999", "--json")
	require.ErrorIs(t, err, watchlist.ErrNotFound)
	require.Empty(t, errOut)
}
