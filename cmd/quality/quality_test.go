package quality

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/alwqx/sec/provider/sina"
	shared "github.com/alwqx/sec/quality"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func ptr(v float64) *float64 { return &v }
func intPtr(v int) *int      { return &v }

func samplePanel() *shared.Result {
	r := shared.Compute(shared.Input{
		Code:     "SH600519",
		Name:     "贵州茅台",
		Industry: "白酒Ⅱ",
		Market:   "cn",
		Currency: "CNY",
		Source:   "东方财富 F10",
		Years: []shared.Year{
			{
				Year: "2025", End: "2025-12-31", ROE: ptr(32.5), GrossMargin: ptr(91.2), NetMargin: ptr(49.6),
				Revenue: ptr(1700), NetProfit: ptr(850), ParentNetProfit: ptr(823), TotalAssets: ptr(3000),
				TotalEquity: ptr(2500), ParentEquity: ptr(2400), OperatingCash: ptr(615), Dividends: ptr(650),
			},
		},
	})
	return r
}

func TestQualityCLITextAndJSONWithPeers(t *testing.T) {
	defer gock.Off()
	savedAnalyze := analyze
	savedPeers := loadPeers
	t.Cleanup(func() {
		analyze = savedAnalyze
		loadPeers = savedPeers
	})

	analyze = func(_ context.Context, exCode string, _ shared.USClient) (*shared.Result, error) {
		require.Equal(t, "SH600519", exCode)
		return samplePanel(), nil
	}
	peersCalled := 0
	loadPeers = func(_ context.Context, r *shared.Result, opts shared.PeerOptions) {
		peersCalled++
		require.Equal(t, "2026-12-10", opts.Date)
		r.Peers = &shared.Peers{
			Scheme:       "sw2021",
			SchemeLabel:  "申万2021二级",
			IndustryCode: "340500",
			Industry:     "食品饮料 > 白酒Ⅱ",
			Date:         opts.Date,
			DataDate:     "2026-12-09",
			Year:         "2025",
			Total:        20,
			Available:    20,
			Metrics: []shared.PeerMetric{
				{Key: "roe", Name: "ROE", Unit: "%", Value: ptr(32.5), Samples: 20, Excluded: 0, Median: ptr(21.4), Rank: intPtr(1), Percentile: ptr(97.5), Rule: "2025 年报同行业 20 家有效样本，中位数 21.4%"},
				{Key: "gross_margin", Name: "毛利率", Unit: "%", Value: ptr(91.2), Samples: 4, Excluded: 16, Short: true, Note: "有效样本仅 4 家（少于 5 家），样本不足"},
			},
			Items: []shared.PeerItem{
				{Code: "SH600519", Name: "贵州茅台", Self: true, Year: "2025", ROE: ptr(32.5), GrossMargin: ptr(91.2), NetMargin: ptr(49.6), CashToProfit: ptr(0.72)},
			},
			Notes: []string{"A 股同行按查询日期的申万 2021 二级行业归属"},
		}
	}

	suggest := `var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,,,";`
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).BodyString(suggest)

	cmd := NewQualityCLI()
	var textOut bytes.Buffer
	cmd.SetOut(&textOut)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"SH600519", "--date", "20261210"})
	require.NoError(t, cmd.Execute())
	require.Equal(t, 1, peersCalled)
	rendered := textOut.String()
	require.Contains(t, rendered, "【行业内质量分位】申万2021二级：食品饮料 > 白酒Ⅱ（340500）")
	require.Contains(t, rendered, "数据年份: 2025")
	require.Contains(t, rendered, "1 / 20")
	require.Contains(t, rendered, "98%")
	require.Contains(t, rendered, "样本不足")
	require.Contains(t, rendered, "▶ 贵州茅台")

	// --json 输出完整 Peers 结构。
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).BodyString(suggest)
	cmdJSON := NewQualityCLI()
	var jsonOut bytes.Buffer
	cmdJSON.SetOut(&jsonOut)
	cmdJSON.SetErr(&bytes.Buffer{})
	cmdJSON.SetArgs([]string{"SH600519", "--peers", "--date", "2026-12-10", "--json"})
	require.NoError(t, cmdJSON.Execute())
	var parsed shared.Result
	require.NoError(t, json.Unmarshal(jsonOut.Bytes(), &parsed))
	require.NotNil(t, parsed.Peers)
	require.Equal(t, "340500", parsed.Peers.IndustryCode)
	require.Equal(t, "2025", parsed.Peers.Year)

	// --peers=false 跳过同行加载。
	peersCalled = 0
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).BodyString(suggest)
	cmdSkip := NewQualityCLI()
	var skipOut bytes.Buffer
	cmdSkip.SetOut(&skipOut)
	cmdSkip.SetErr(&bytes.Buffer{})
	cmdSkip.SetArgs([]string{"SH600519", "--peers=false", "--json"})
	require.NoError(t, cmdSkip.Execute())
	require.Equal(t, 0, peersCalled)
	var skipParsed shared.Result
	require.NoError(t, json.Unmarshal(skipOut.Bytes(), &skipParsed))
	require.Nil(t, skipParsed.Peers)

	// --date 格式错误应在联网前直接返回错误，stdout 为空。
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(500)
	cmdBadDate := NewQualityCLI()
	var badOut bytes.Buffer
	cmdBadDate.SetOut(&badOut)
	cmdBadDate.SetErr(&bytes.Buffer{})
	cmdBadDate.SetArgs([]string{"SH600519", "--date", "not-a-date", "--json"})
	err := cmdBadDate.Execute()
	require.ErrorContains(t, err, "--date")
	require.Empty(t, badOut.String())
	gock.Off()

	// Peers 为 nil、PeersNote 非空时，文本模式显示说明。
	var noteOut bytes.Buffer
	panelWithNote := samplePanel()
	panelWithNote.PeersNote = "查询日期早于申万 2021 版实施日"
	Render(&noteOut, panelWithNote)
	require.Contains(t, noteOut.String(), "查询日期早于申万 2021 版实施日")
	_ = sina.BasicSecurity{}
}
