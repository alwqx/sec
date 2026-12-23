package aitool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/alwqx/sec/backtest"
	"github.com/alwqx/sec/holding"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/stretchr/testify/require"
)

// stubSimulate 替换搜索和模拟；calls 记录传给 holding.Simulate 的参数。
func stubSimulate(t *testing.T, secs []*sina.BasicSecurity, result *backtest.HoldResult, simErr error) *[]backtest.HoldOptions {
	t.Helper()
	savedSim, savedResolve := simulateHolding, resolveSimulate
	t.Cleanup(func() { simulateHolding, resolveSimulate = savedSim, savedResolve })
	calls := &[]backtest.HoldOptions{}
	resolveSimulate = func(context.Context, string) ([]*sina.BasicSecurity, error) { return secs, nil }
	simulateHolding = func(_ context.Context, exCode string, order backtest.Order, end string, opts backtest.HoldOptions) (*backtest.HoldResult, error) {
		*calls = append(*calls, opts)
		if simErr != nil {
			return nil, simErr
		}
		r := *result
		r.Order, r.Options = order, opts
		if opts.Lot == 0 {
			r.Options.Lot = holding.Lot(exCode)
		}
		return &r, nil
	}
	return calls
}

func sampleHold(years int) *backtest.HoldResult {
	annual := 12.3456
	r := &backtest.HoldResult{
		Summary: backtest.HoldSummary{
			Performance: backtest.Performance{TotalReturn: 50, Annualized: &annual, MaxDrawdown: 20, FinalEquity: 150000},
			Begin:       "2021-01-04", End: "2025-12-31", Invested: 100000, InitialShares: 200, FinalShares: 200, Dividends: 5000, Tax: "none",
		},
		Ledger:    []backtest.HoldEvent{{Date: "2021-01-04", Type: backtest.HoldBuy}},
		Curve:     []backtest.HoldPoint{{Date: "2021-01-04", Equity: 100000}},
		Reference: &backtest.Performance{TotalReturn: 52},
		Warnings:  []string{"2023-01-05 实物分派没有计入"},
	}
	for i := 0; i < years; i++ {
		r.Years = append(r.Years, backtest.HoldYear{Year: fmt.Sprint(2000 + i)})
	}
	return r
}

func callSimulate(t *testing.T, input string) (*Result, *simulateData, error) {
	t.Helper()
	result, err := SimulateHoldingTool().Call(context.Background(), json.RawMessage(input))
	if err != nil {
		return nil, nil, err
	}
	data, ok := result.Data.(*simulateData)
	require.True(t, ok)
	return result, data, nil
}

func TestSimulateHolding(t *testing.T) {
	hk := []*sina.BasicSecurity{{Code: "00700", ExCode: "HK00700", Name: "腾讯控股", SecurityType: types.SecurityTypeStock}}
	calls := stubSimulate(t, hk, sampleHold(5), nil)
	result, data, err := callSimulate(t, `{"code":"00700","date":"2021-01-04","end":"2025-12-31","cash":100000,"reinvest":true,"tax":"0.2"}`)
	require.NoError(t, err)
	require.Equal(t, "simulate_holding", result.Tool)
	require.Equal(t, "2025-12-31", result.AsOf)
	require.NotEmpty(t, result.Disclaimer)
	require.Contains(t, result.Source, "港股分红派息")
	require.Equal(t, "HK00700", data.ExCode)
	require.Equal(t, "HKD", data.Currency)
	require.Len(t, data.Years, 5)
	require.Equal(t, []string{"2023-01-05 实物分派没有计入"}, data.Warnings)
	require.Equal(t, 12.35, *data.Summary.Annualized, "比率保留 2 位小数")

	// 传给模拟的参数：港股默认印花税 0.1%，税制规范化。
	require.Len(t, *calls, 1)
	opts := (*calls)[0]
	require.True(t, opts.Reinvest)
	require.Equal(t, "0.2", opts.Tax)
	require.InDelta(t, 0.001, opts.Fees.StampTax, 1e-12)
	require.InDelta(t, backtest.DefaultConfig().Commission, opts.Fees.Commission, 1e-12)
	require.Zero(t, opts.Fees.Slippage)

	// 口径写进 notes：不复权加逐笔事件、税制、币种。
	joined := fmt.Sprint(result.Notes)
	require.Contains(t, joined, "不复权日线")
	require.Contains(t, joined, "税制")
	require.Contains(t, joined, "港币（HKD）")
	require.Contains(t, joined, "买入和分红再投入的印花税")

	// 输出不含每日曲线和流水。
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var shape struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(raw, &shape))
	for _, key := range []string{"ex_code", "name", "currency", "order", "lot", "reinvest", "summary", "years", "reference", "warnings"} {
		require.Contains(t, shape.Data, key)
	}
	require.NotContains(t, shape.Data, "curve")
	require.NotContains(t, shape.Data, "ledger")
}

func TestSimulateHoldingTruncatesYears(t *testing.T) {
	stubSimulate(t, []*sina.BasicSecurity{{Code: "600036", ExCode: "SH600036", Name: "招商银行", SecurityType: types.SecurityTypeStock}}, sampleHold(25), nil)
	result, data, err := callSimulate(t, `{"code":"SH600036","date":"2000-01-04","shares":100}`)
	require.NoError(t, err)
	require.Len(t, data.Years, simulateMaxYears)
	require.Equal(t, "2005", data.Years[0].Year)
	require.Contains(t, result.Notes[0], "只列最近 20 年")
	require.Equal(t, "CNY", data.Currency)
}

func TestSimulateHoldingInput(t *testing.T) {
	cmb := []*sina.BasicSecurity{{Code: "600036", ExCode: "SH600036", Name: "招商银行", SecurityType: types.SecurityTypeStock}}
	for _, c := range []struct{ input, want string }{
		{`{}`, "code 不能为空"},
		{`{"code":"SH600036"}`, "date 不能为空"},
		{`{"code":"SH600036","date":"2021/01/04","shares":100}`, "date 的格式"},
		{`{"code":"SH600036","date":"2021-01-04","end":"2020-01-01","shares":100}`, "不能早于"},
		{`{"code":"SH600036","date":"2021-01-04","end":"bad","shares":100}`, "end 的格式"},
		{`{"code":"SH600036","date":"2021-01-04"}`, "shares 和 cash 至少给一个"},
		{`{"code":"SH600036","date":"2021-01-04","shares":-100}`, "不能为负数"},
		{`{"code":"SH600036","date":"2021-01-04","shares":100,"tax":"abc"}`, "红利税"},
		{`{"code":"SH600036","date":"2021-01-04","shares":100,"fees":1}`, "参数格式不正确"},
		{`{"code":"SH600036","date":"2021-01-04","shares":"100"}`, "参数格式不正确"},
	} {
		calls := stubSimulate(t, cmb, sampleHold(1), nil)
		_, _, err := callSimulate(t, c.input)
		require.Error(t, err, c.input)
		require.True(t, IsInputError(err), c.input)
		require.ErrorContains(t, err, c.want, c.input)
		require.Empty(t, *calls, "参数错误不联网模拟: %s", c.input)
	}

	// 没搜到、指数、不支持的市场是参数错误。
	stubSimulate(t, nil, sampleHold(1), nil)
	_, _, err := callSimulate(t, `{"code":"不存在","date":"2021-01-04","shares":100}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "没有找到证券")
	stubSimulate(t, []*sina.BasicSecurity{{Code: "000001", ExCode: "SH000001", Name: "上证指数", SecurityType: types.SecurityTypeIndex}}, sampleHold(1), nil)
	_, _, err = callSimulate(t, `{"code":"000001","date":"2021-01-04","shares":100}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "指数")
	stubSimulate(t, []*sina.BasicSecurity{{Code: "830799", ExCode: "BJ830799", Name: "艾融软件", SecurityType: types.SecurityTypeStock}}, sampleHold(1), nil)
	_, _, err = callSimulate(t, `{"code":"830799","date":"2021-01-04","shares":100}`)
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "北交所")

	// 模拟时的输入问题（整手、现金不足）是参数错误，取数失败不是。
	stubSimulate(t, cmb, nil, errors.New("买入股数须为 100 股的整数倍"))
	_, _, err = callSimulate(t, `{"code":"SH600036","date":"2021-01-04","shares":150}`)
	require.True(t, IsInputError(err))
	stubSimulate(t, cmb, nil, &holding.LoadError{Err: errors.New("查询不复权日线失败: timeout")})
	_, _, err = callSimulate(t, `{"code":"SH600036","date":"2021-01-04","shares":100}`)
	require.Error(t, err)
	require.False(t, IsInputError(err))
	require.ErrorContains(t, err, "取数失败")
}

// 沪深基金：新浪搜索返回的 OF 别名换成场内代码，免印花税。
func TestSimulateHoldingFund(t *testing.T) {
	calls := stubSimulate(t, []*sina.BasicSecurity{{Code: "510300", ExCode: "OF510300", Name: "沪深300ETF", SecurityType: types.SecurityTypeFund}}, sampleHold(1), nil)
	_, data, err := callSimulate(t, `{"code":"510300","date":"2021-01-04","cash":100000}`)
	require.NoError(t, err)
	require.Equal(t, "SH510300", data.ExCode)
	require.Zero(t, (*calls)[0].Fees.StampTax)
}
