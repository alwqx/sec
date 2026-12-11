package aitool_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/alwqx/sec/aitool"
	"github.com/alwqx/sec/llm"
	"github.com/stretchr/testify/require"
)

// askExample 用预设的模型回复走一遍 sec ask 的工具调用循环：模型先调用 tool，再用 answer(工具结果) 回答。
// 工具是真实的 aitool 工具（数据源换成示例数据），回答里的数字由 llm.Verify 和工具结果核对。
func askExample(t *testing.T, question, tool, input string, answer func(data map[string]any) string) *llm.Answer {
	t.Helper()
	registry := aitool.Default(nil)
	tl, ok := registry.Lookup(tool)
	require.True(t, ok, tool)
	result, err := tl.Call(context.Background(), json.RawMessage(input))
	require.NoError(t, err)
	encoded, err := json.Marshal(result.Data)
	require.NoError(t, err)
	var data map[string]any
	require.NoError(t, json.Unmarshal(encoded, &data))

	fake := &llm.Fake{Replies: []llm.FakeReply{
		llm.FakeToolCalls(llm.ToolCall{ID: "1", Name: tool, Input: json.RawMessage(input)}),
		llm.FakeText(answer(data)),
	}}
	asker := &llm.Asker{Client: fake, Model: llm.Model{Profile: "test", Name: "fake"}, Tools: registry}
	a, err := asker.Ask(context.Background(), question, "")
	require.NoError(t, err)
	require.Len(t, a.Steps, 1)
	require.Equal(t, tool, a.Steps[0].Tool)
	require.Empty(t, a.Steps[0].Error)
	return a
}

func num(data map[string]any, path ...any) float64 {
	var v any = data
	for _, p := range path {
		switch k := p.(type) {
		case string:
			v = v.(map[string]any)[k]
		case int:
			v = v.([]any)[k]
		}
	}
	return v.(float64)
}

// TestAskBuffettExamples 是 SEC-52 的 3 个示例问题：ROE 稳定性、所有者收益、市场隐含增长率。
func TestAskBuffettExamples(t *testing.T) {
	aitool.StubBuffettTools(t)

	roe := askExample(t, "贵州茅台的 ROE 稳定吗？", "get_quality", `{"code":"600519"}`, func(d map[string]any) string {
		s := d["summaries"].([]any)[0].(map[string]any)
		require.Equal(t, "roe", s["key"])
		return fmt.Sprintf("截至 2025 年报，ROE 比较稳定：2016–2025 年 10 年 ROE 都高于 15%%，均值 %.2f%%，最低 %.2f%%（%s 年），最高 %.2f%%，标准差 %.2f 个百分点；同期权益乘数 %.3f。",
			num(s, "mean"), num(s, "min"), s["min_year"], num(s, "max"), num(s, "std_dev"), num(d, "years", 9, "equity_multiplier"))
	})
	require.True(t, roe.Check.OK(), "%+v", roe.Check)
	require.GreaterOrEqual(t, roe.Check.Numbers, 6)

	owner := askExample(t, "贵州茅台的所有者收益是多少？", "get_owner_earnings", `{"code":"600519","wacc_source":"treasury"}`, func(d map[string]any) string {
		return fmt.Sprintf("2025 年报的所有者收益约 %.0f 亿元（归母净利润 %.0f 亿 + 折旧摊销 %.0f 亿 − 维持性资本支出 %.0f 亿），近 3 年平均 %.2f 亿元。"+
			"按 2025-10-27 的市值，所有者收益率 %.2f%%，比 10 年期国债收益率 %.4f%% 高 %.2f 个百分点。",
			num(d, "years", 0, "owner_earnings"), num(d, "years", 0, "net_profit"), num(d, "years", 0, "da"), num(d, "years", 0, "maintenance_capex"),
			num(d, "owner_average"), num(d, "yields", "owner_yield"), num(d, "yields", "treasury_rate"), num(d, "yields", "owner_spread"))
	})
	require.True(t, owner.Check.OK(), "%+v", owner.Check)
	require.Equal(t, []string{"get_owner_earnings 2025-10-27"}, owner.DataDates)

	implied := askExample(t, "按现在的价格，贵州茅台市场隐含的增长率是多少？", "get_owner_earnings", `{"code":"600519","wacc_source":"treasury"}`, func(d map[string]any) string {
		rd := d["reverse_dcf"].(map[string]any)
		return fmt.Sprintf("按 2025-10-27 收盘价 %.0f 元反推，未来 5 年隐含增长率 %.2f%%。假设：现金基数为近 3 年平均所有者收益 %.4f 亿元，折现率取 10 年期国债收益率 %.4f%%，永续增长率 %.1f%%。",
			num(d, "price"), num(rd, "implied_growth"), num(rd, "base_cash"), num(rd, "wacc"), num(rd, "terminal_growth"))
	})
	require.True(t, implied.Check.OK(), "%+v", implied.Check)

	// 数字核对仍然生效：工具结果里没有的数字会被标出来。
	wrong := askExample(t, "贵州茅台的所有者收益是多少？", "get_owner_earnings", `{"code":"600519"}`, func(map[string]any) string {
		return "2025 年所有者收益约 1234 亿元，所有者收益率 12.34%。"
	})
	require.False(t, wrong.Check.OK())
	require.Len(t, wrong.Check.Unsourced, 2)
}

// TestAskPortfolioLookThrough 是 SEC-57 的示例问题：sec ask 调用 get_portfolio_lookthrough，回答里的数字都能在工具结果里找到。
func TestAskPortfolioLookThrough(t *testing.T) {
	aitool.StubPortfolio(t)

	a := askExample(t, "我的持仓一年替我赚了多少钱？", "get_portfolio_lookthrough", `{}`, func(d map[string]any) string {
		b := d["buckets"].([]any)[0].(map[string]any)
		row := d["rows"].([]any)[0].(map[string]any)
		return fmt.Sprintf("按 2025 年报，人民币持仓的看透盈余（应占归母净利润）约 %.2f 元，其中应占现金分红 %.2f 元（税前），应占留存 %.2f 元，分红比例 %.1f%%。"+
			"贵州茅台 %.0f 股贡献了全部看透盈余；沪深300ETF 是基金，不计算盈余，只计入持仓市值。持仓市值 %.2f 元，有净利润数据的部分占 %.2f%%，"+
			"按这部分市值算组合 PE %.2f、盈利收益率 %.2f%%。所有者收益 %.2f 元。",
			num(b, "look_profit"), num(b, "look_dividend"), num(b, "look_retained"), num(b, "payout_ratio"),
			num(row, "shares"), num(b, "market_value"), num(b, "profit_coverage"), num(b, "pe"), num(b, "earnings_yield"), num(b, "look_owner"))
	})
	require.True(t, a.Check.OK(), "%+v", a.Check)
	require.GreaterOrEqual(t, a.Check.Numbers, 10)

	// 数字核对仍然生效，买卖建议也会被标出来。
	wrong := askExample(t, "我的持仓一年替我赚了多少钱？", "get_portfolio_lookthrough", `{}`, func(map[string]any) string {
		return "看透盈余约 12345 元，建议加仓贵州茅台。"
	})
	require.False(t, wrong.Check.OK())
	require.Len(t, wrong.Check.Unsourced, 1)
	require.NotEmpty(t, wrong.Check.AdviceTerms)
}
