package aitool

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/valuation"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// sampleCashFlows 是近 3 个年报的现金科目（从新到旧），单位元。
func sampleCashFlows() []valuation.CashFlowYear {
	return []valuation.CashFlowYear{
		{Year: "2025", NetProfit: fp(900e8), DA: fp(30e8), Capex: fp(50e8), OCF: fp(950e8)},
		{Year: "2024", NetProfit: fp(850e8), DA: fp(28e8), Capex: fp(20e8), OCF: fp(800e8)},
		{Year: "2023", NetProfit: fp(800e8), DA: fp(25e8), Capex: fp(30e8), OCF: fp(780e8)},
		{Year: "2022", NetProfit: fp(700e8), DA: fp(20e8), Capex: fp(20e8), OCF: fp(700e8)},
	}
}

// sampleOwnerValuation 是带年报现金流和国债收益率的估值：市值 1 万亿，收盘价 40，PE 39.9。
func sampleOwnerValuation(params valuation.DCFParams) *valuation.Result {
	day := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	points := make([]*eastmoney.ValuationPoint, 0, 300)
	for i := range 300 {
		pe, pb, ps := 10+float64(i)/10, 2.0, 3.0
		points = append(points, &eastmoney.ValuationPoint{
			Date: day.AddDate(0, 0, i).Format(time.DateOnly), Name: "贵州茅台", Board: "酿酒行业", Close: 40, MarketCap: 1e12, Shares: 25e9, PE: &pe, PB: &pb, PS: &ps,
		})
	}
	r := valuation.ComputeWith(points, nil, params, valuation.DCFInputs{
		CashFlows: sampleCashFlows(), Treasury: &valuation.TreasuryYield{Rate: 1.8567, Date: "2025-10-27", Source: "中债"},
	})
	r.Code = "SH600519"
	return r
}

func TestOwnerEarningsTool(t *testing.T) {
	defer gock.Off()
	suggestKey("600519").Reply(200).BodyString(`var suggestvalue="贵州茅台,11,600519,sh600519,贵州茅台,,贵州茅台,99,1,ESG,,,";`)
	var got valuation.DCFParams
	stubValuation(t, func(ctx context.Context, exCode string, params valuation.DCFParams) (*valuation.Result, error) {
		require.Equal(t, "SH600519", exCode)
		got = params
		return sampleOwnerValuation(params), nil
	}, nil)

	result, err := OwnerEarningsTool().Call(context.Background(), json.RawMessage(`{"code":"600519","wacc_source":"treasury"}`))
	require.NoError(t, err)
	require.Equal(t, valuation.BaseOwner, got.Base, "默认按所有者收益")
	require.True(t, got.Treasury())
	require.Equal(t, "get_owner_earnings", result.Tool)
	require.Equal(t, "2025-10-27", result.AsOf)
	require.NotEmpty(t, result.Disclaimer)

	data := result.Data.(*ownerEarningsData)
	require.Equal(t, "贵州茅台", data.Name)
	require.Equal(t, 10000.0, data.MarketCap)
	require.Len(t, data.Years, 3, "只返回近 3 个年报")
	latest := data.Years[0]
	require.Equal(t, "2025", latest.Year)
	require.Equal(t, 30.0, *latest.Maintenance, "维持性资本支出 = min(折旧摊销, 资本支出)")
	require.Equal(t, 900.0, *latest.Owner, "900 + 30 − 30")
	require.Equal(t, 900.0, *latest.FCF, "950 − 50")
	require.Equal(t, 858.0, *data.Years[1].Owner, "850 + 28 − 20")
	require.Equal(t, 800.0, *data.Years[2].Owner, "800 + 25 − 25")
	require.Equal(t, 852.6667, *data.OwnerAverage)
	require.Equal(t, 810.0, *data.FCFAverage, "(900 + 780 + 750) ÷ 3")

	y := data.Yields
	require.NotNil(t, y)
	require.Equal(t, "2025", y.CashYear)
	require.Equal(t, 9.0, *y.OwnerYield, "900 亿 ÷ 1 万亿")
	require.Equal(t, 2.51, *y.EarningsYield, "100 ÷ 39.9")
	require.Equal(t, 1.8567, *y.TreasuryRate)
	require.Equal(t, 7.14, *y.OwnerSpread)
	require.Equal(t, 0.65, *y.EarningsSpread)

	rd := data.ReverseDCF
	require.Equal(t, valuation.BaseOwner, rd.Base)
	require.Equal(t, 852.6667, *rd.BaseCash)
	require.Equal(t, 1.8567, rd.WACC)
	require.Equal(t, "2025-10-27", rd.TreasuryDate)
	require.Equal(t, 0.8, rd.TerminalGrowth, "国债收益率偏低时永续增长率自动下调")
	require.NotEmpty(t, rd.TerminalGrowthSource)
	require.NotNil(t, rd.ImpliedGrowth)

	text, err := json.Marshal(result)
	require.NoError(t, err)
	require.Less(t, len(text), 4096, "输出精简")
	notes := strings.Join(result.Notes, "\n")
	for _, want := range []string{"金额单位是亿元", "维持性资本支出不公开披露", "不是增长预测"} {
		require.Contains(t, notes, want)
	}
}

func TestOwnerEarningsNotApplicable(t *testing.T) {
	params := valuation.DefaultDCFParams()
	r := sampleOwnerValuation(params)
	// 没有年报现金流：逐年为空，收益率为 null 并说明原因，反向 DCF 说明不适用。
	r.DCF = valuation.DCF{Params: params, Note: "没有年报现金流量表，无法计算所有者收益，DCF 不适用", BaseYears: []valuation.CashFlowYear{}}
	r.Yields.OwnerYield, r.Yields.OwnerYieldNote = nil, "没有年报现金流量表"
	result := OwnerEarningsResult("SH600519", "贵州茅台", r)
	data := result.Data.(*ownerEarningsData)
	require.Empty(t, data.Years)
	require.NotNil(t, data.Years, "空数组，不是 null")
	require.Nil(t, data.OwnerAverage)
	require.Nil(t, data.ReverseDCF.ImpliedGrowth)
	require.Contains(t, data.ReverseDCF.Note, "DCF 不适用")
	require.Nil(t, data.Yields.OwnerYield)
	require.Equal(t, "没有年报现金流量表", data.Yields.OwnerYieldNote)
}

func TestOwnerEarningsToolErrors(t *testing.T) {
	stubValuation(t, func(context.Context, string, valuation.DCFParams) (*valuation.Result, error) {
		t.Fatal("参数错误时不计算")
		return nil, nil
	}, nil)
	for input, want := range map[string]string{
		`{}`:                                    "code 不能为空",
		`{"code":"x","dcf_base":"profit"}`:      "dcf_base 须为 owner 或 fcf",
		`{"code":"x","wacc_source":"market"}`:   "DCF 参数不合法",
		`{"code":"x","wacc":3}`:                 "DCF 参数不合法",
		`{"code":"x","margin_of_safety":20}`:    "参数格式不正确",
		`{"code":"x","growth":5}`:               "参数格式不正确",
		`{"code":"x","terminal_growth":"high"}`: "参数格式不正确",
	} {
		_, err := OwnerEarningsTool().Call(context.Background(), json.RawMessage(input))
		require.True(t, IsInputError(err), input)
		require.ErrorContains(t, err, want, input)
	}

	// 港股暂不支持，不计算估值。
	defer gock.Off()
	suggestKey("00700").Reply(200).BodyString(`var suggestvalue="腾讯控股,31,00700,00700,腾讯控股,,腾讯控股,99,1,,,,";`)
	origHK := analyzeHK
	t.Cleanup(func() { analyzeHK = origHK })
	analyzeHK = func(context.Context, string, valuation.DCFParams) (*valuation.Result, error) {
		t.Fatal("港股不计算")
		return nil, nil
	}
	_, err := OwnerEarningsTool().Call(context.Background(), json.RawMessage(`{"code":"00700"}`))
	require.True(t, IsInputError(err))
	require.ErrorContains(t, err, "港股暂不支持")
}

func TestValuationYields(t *testing.T) {
	r := sampleOwnerValuation(valuation.DefaultDCFParams())
	data := ValuationResult(&sina.BasicSecurity{ExCode: "SH600519", Name: "贵州茅台"}, r).Data.(*valuationData)
	require.NotNil(t, data.Yields)
	require.Equal(t, 900.0, *data.Yields.OwnerEarnings, "金额换成亿")
	require.Equal(t, 9.0, *data.Yields.FCFYield)
	require.Equal(t, 7.14, *data.Yields.FCFSpread)

	// 港股：收益率对照为 null，说明暂不支持。
	r.Yields = &valuation.Yields{Note: "港股暂不支持收益率对照"}
	result := ValuationResult(&sina.BasicSecurity{ExCode: "HK00700"}, r)
	require.Nil(t, result.Data.(*valuationData).Yields)
	require.Contains(t, result.Notes, "港股暂不支持收益率对照")
}
