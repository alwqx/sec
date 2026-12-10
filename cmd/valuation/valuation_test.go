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

func TestRenderDCFOwnerEarnings(t *testing.T) {
	points := []*eastmoney.ValuationPoint{{Date: "2026-01-01", Name: "测试", Close: 50, MarketCap: 5e9, Shares: 1e8, PE: num(10), PB: num(2), PS: num(3)}}
	years := []shared.CashFlowYear{
		{Year: "2025", NetProfit: num(5e8), DA: num(2e8), Capex: num(1e8), OCF: num(6e8)},
		{Year: "2024", NetProfit: num(4e8), DA: num(1e8), Capex: num(3e8), OCF: num(5e8)},
		{Year: "2023", NetProfit: num(3e8), DA: num(1e8), Capex: num(1e8), OCF: num(2e8)},
	}
	params := shared.DefaultDCFParams()
	params.WACCMode, params.TerminalGrowth = shared.WACCTreasury, 2
	result := shared.ComputeWith(points, nil, params, shared.DCFInputs{CashFlows: years, Treasury: &shared.TreasuryYield{Rate: 4.2, Date: "2026-12-08", Source: "美国财政部国债收益率曲线"}})
	var out bytes.Buffer
	render(&out, "dcf", result)
	for _, text := range []string{"所有者收益 = 归母净利润", "【现金基数逐年科目】", "2023–2025 年报 3 年平均", "--dcf-base owner", "4.20%", "treasury，美国财政部", "2026-12-08", "反向 DCF 隐含 5 年增长率"} {
		require.Contains(t, out.String(), text)
	}

	result = shared.ComputeWith(points, nil, shared.DefaultDCFParams(), shared.DCFInputs{CashFlowsNote: "年报现金流量表获取失败"})
	out.Reset()
	render(&out, "dcf", result)
	require.Contains(t, out.String(), "年报现金流量表获取失败")
	require.Contains(t, out.String(), "DCF 不适用")

	// 国债收益率偏低自动下调永续增长率，以及适用 DCF 但带说明（如港股回退）时，CLI 均输出对应提示。
	autoParams := shared.DefaultDCFParams()
	autoParams.WACCMode = shared.WACCTreasury
	result = shared.ComputeWith(points, nil, autoParams, shared.DCFInputs{CashFlows: years, Treasury: &shared.TreasuryYield{Rate: 1.54, Date: "2026-12-08", Source: "中债国债收益率曲线"}})
	result.DCF.Note = "港股暂只支持 profit 口径，已按 TTM 归母净利润 × 70% 计算"
	out.Reset()
	render(&out, "dcf", result)
	require.Contains(t, out.String(), "说明: 港股暂只支持 profit 口径")
	require.Contains(t, out.String(), "0.5%")
	require.Contains(t, out.String(), "自动下调")
}

// -m yield 并列收益率和国债收益率；缺失时显示原因，港股说明暂不支持。
func TestRenderYields(t *testing.T) {
	r := sampleResult(10)
	r.Yields.Treasury = &shared.TreasuryYield{Rate: 1.8, Date: "2026-01-01", Source: "中债国债收益率曲线"}
	r.Yields.EarningsSpread = num(8.2)
	r.Yields.History = &shared.YieldHistory{Series: []*float64{num(8.2)}, Stats: &shared.History{Since: "2026-01-01", Samples: 1, Min: 8.2, Median: 8.2, Max: 8.2, Short: true},
		TreasuryStart: "2025-12-22", TreasuryEnd: "2026-01-01", Rule: "规则"}
	var out bytes.Buffer
	render(&out, "yield", r)
	for _, want := range []string{"盈利收益率", "10.00%", "+8.20", "1.80%", "中债国债收益率曲线，2026-01-01", "没有年报现金流量表", "【盈利收益率减国债收益率的历史】", "样本不足", "不构成投资建议"} {
		require.Contains(t, out.String(), want)
	}
	out.Reset()
	render(&out, "overview", r)
	require.Contains(t, out.String(), "收益率对照: 盈利收益率 10.00%")

	out.Reset()
	loss := sampleResult(-10)
	render(&out, "yield", loss)
	require.Contains(t, out.String(), "亏损")
	require.Contains(t, out.String(), "不计算利差")

	out.Reset()
	loss.Yields = &shared.Yields{Note: "港股暂不支持盈利收益率、所有者收益率与国债收益率对照"}
	render(&out, "yield", loss)
	require.Contains(t, out.String(), "港股暂不支持")

	// 金融行业提示、市值不可用与空历史序列均安全渲染。
	out.Reset()
	edge := sampleResult(10)
	edge.Yields.Warning = "金融行业的经营现金流受存贷款等资金往来主导，所有者收益率与 FCF 收益率参考价值很低；盈利收益率不受影响。"
	edge.Yields.MarketCap = 0
	edge.Yields.History = &shared.YieldHistory{
		Series:        []*float64{},
		Stats:         &shared.History{Since: "2026-01-01", Samples: 1, Min: 8.2, Median: 8.2, Max: 8.2, Short: true},
		TreasuryStart: "2025-12-22",
		TreasuryEnd:   "2026-01-01",
		Rule:          "规则",
	}
	render(&out, "yield", edge)
	require.Contains(t, out.String(), "注意: 金融行业")
	require.Contains(t, out.String(), "市值: 不可用")
	require.NotContains(t, out.String(), "市值: 0.00")
}
