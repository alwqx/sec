package valuation

import (
	"bytes"
	"testing"

	"github.com/alwqx/sec/provider/eastmoney"
	shared "github.com/alwqx/sec/valuation"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func num(value float64) *float64 { return &value }

func sampleResult(pe float64) *shared.Result {
	points := make([]*eastmoney.ValuationPoint, 0, 300)
	for i := 0; i < 300; i++ {
		points = append(points, &eastmoney.ValuationPoint{
			Date: "2026-01-01", Name: "招商银行", Board: "银行Ⅱ", Close: 50, MarketCap: 5e9, Shares: 1e8,
			PE: num(pe), PB: num(2), PS: num(3),
		})
	}
	reports := []*eastmoney.PerformanceReport{
		{Date: "2025-12-31", EPS: num(5), BPS: num(25), ROE: num(20), Revenue: num(1e9), Profit: num(144)},
		{Date: "2023-12-31", EPS: num(4), Profit: num(100)},
	}
	result := shared.Compute(points, reports, shared.DefaultDCFParams())
	result.Code = "SH600036"
	return result
}

func TestRenderMethods(t *testing.T) {
	for method, want := range map[string]string{
		"overview": "【规则汇总】", "pe": "【估值情景】", "pb": "每股净资产", "ps": "营业收入",
		"peg": "【历年归母净利润】", "graham": "格雷厄姆数", "dcf": "金融行业",
	} {
		var out bytes.Buffer
		render(&out, method, sampleResult(10))
		require.Contains(t, out.String(), want, method)
		require.Contains(t, out.String(), "不构成投资建议", method)
	}
}

func TestUnknownMethodFailsBeforeRequests(t *testing.T) {
	defer gock.Off()
	gock.CleanUnmatchedRequest()
	gock.Intercept()
	cmd := NewValuationCLI()
	cmd.SetArgs([]string{"600036", "-m", "gramham"})
	require.ErrorContains(t, cmd.Execute(), "不支持的估值方法 gramham")
	require.False(t, gock.HasUnmatchedRequest(), "校验失败时不发请求")
}

func TestRenderShortHistory(t *testing.T) {
	points := []*eastmoney.ValuationPoint{{Date: "2026-01-01", Close: 50, PE: num(10), PB: num(2), PS: num(3)}}
	var out bytes.Buffer
	render(&out, "overview", shared.Compute(points, nil, shared.DefaultDCFParams()))
	require.Contains(t, out.String(), "样本不足")
	require.NotContains(t, out.String(), "100%")
}

func TestRenderLoss(t *testing.T) {
	var out bytes.Buffer
	render(&out, "dcf", sampleResult(-10))
	require.Contains(t, out.String(), "DCF 不适用")
	out.Reset()
	render(&out, "graham", sampleResult(-10))
	require.Contains(t, out.String(), "不适用")
	out.Reset()
	render(&out, "overview", sampleResult(-10))
	require.Contains(t, out.String(), "亏损或净资产为负")
}

func TestRenderPeersNote(t *testing.T) {
	r := sampleResult(10)
	r.PeersNote = "同行业数据获取失败，规则汇总未计入行业规则"
	for _, method := range []string{"overview", "peers"} {
		var out bytes.Buffer
		render(&out, method, r)
		require.Contains(t, out.String(), r.PeersNote, method)
	}
}

func TestRenderDividend(t *testing.T) {
	r := sampleResult(10)
	var out bytes.Buffer
	r.DividendsNote = "分红数据获取失败，规则汇总未计入股息率"
	render(&out, "dividend", r)
	require.Contains(t, out.String(), r.DividendsNote)

	r = sampleResult(10)
	r.DividendsNote = ""
	r.Dividends = &shared.Dividends{Yield: num(4.5), PerShare: 2, FiscalYear: "2025", ConsecutiveYears: 3, Years: []shared.DividendYear{{Year: "2025", PerShare: 2, EPS: num(5), Payout: num(40)}}, Pending: []shared.PendingDividend{{Report: "2026-06-30", Progress: "董事会决议通过", Plan: "10派5元"}}}
	out.Reset()
	render(&out, "dividend", r)
	for _, text := range []string{"4.50%", "3 个财年", "40.0%", "10派5元"} {
		require.Contains(t, out.String(), text)
	}
	out.Reset()
	render(&out, "overview", r)
	require.Contains(t, out.String(), "股息率")
}

func TestRenderHKMultipleNotes(t *testing.T) {
	r := sampleResult(10)
	r.Code = "HK00005"
	r.Currency = "HKD"
	r.PE = shared.Multiple{Note: "金融机构不适用"}
	r.PS = shared.Multiple{Note: "港股暂不计算"}

	var out bytes.Buffer
	render(&out, "overview", r)
	require.Contains(t, out.String(), "金融机构不适用")
	require.Contains(t, out.String(), "港股暂不计算")
	require.NotContains(t, out.String(), "上游缺失")

	out.Reset()
	render(&out, "pe", r)
	require.Contains(t, out.String(), "当前 PE 不可用: 金融机构不适用")

	// 未设置 Note 且 Current/Raw 均为空时仍提示上游缺失。
	r.PE = shared.Multiple{}
	out.Reset()
	render(&out, "overview", r)
	require.Contains(t, out.String(), "上游缺失")
}
