package quality

import (
	"fmt"
	"math"
	"testing"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

// withShares 给一年加上股数、调整倍数和回购。
func withShares(y Year, shares, factor, buyback float64) Year {
	y.Shares, y.SharesDate, y.ShareFactor, y.Buyback = ptr(shares), y.End, ptr(factor), ptr(buyback)
	return y
}

// 中间缺一年时，缺口两侧不算逐年变化，复合变化率按实际年数计算。
func TestShareChangeMissingYear(t *testing.T) {
	years := []Year{
		withShares(general(2020, 20, 10, 5, 100), 100, 1, 0),
		withShares(general(2021, 20, 10, 5, 110), 102, 1, 0),
		withShares(general(2023, 20, 10, 5, 120), 99, 1, 3), // 2022 缺失
		withShares(general(2024, 20, 10, 5, 130), 98, 1, 0),
	}
	years[3].Shares = nil // 2024 没有股数
	r := Compute(Input{Code: "SH600000", Years: years})
	s := r.Shares
	require.InDelta(t, 2, *s.Years[1].Change, 1e-9)
	require.Equal(t, "diluted", s.Years[1].Direction)
	require.Nil(t, s.Years[2].Change, "上一财年缺失，不算逐年变化")
	require.Nil(t, s.Years[3].Adjusted)
	require.Equal(t, []string{"2021"}, s.Diluted)
	require.Equal(t, "2020", s.FromYear)
	require.Equal(t, "2023", s.ToYear)
	require.InDelta(t, -1, *s.Change, 1e-9)
	require.InDelta(t, (math.Pow(0.99, 1.0/3)-1)*100, *s.CAGR, 1e-9)
	// 4 年有 PE，少于 5 年，不计算分位。
	require.NotNil(t, s.Years[0].PE)
	require.Nil(t, s.Years[0].PEPercentile)
	require.Contains(t, s.BuybackRule, "2023 年 分位缺失")
}

// 拆股前的股数乘以调整倍数后和拆股后可比；分位按不高于当年的年份占比计算。
func TestShareChangeSplitAndPercentile(t *testing.T) {
	years := []Year{}
	for i, cap := range []float64{100, 200, 150, 300, 250} {
		y := general(2021+i, 20, 10, 5, cap)
		factor := 1.0
		shares := 400.0 - float64(i)*4
		if i < 2 {
			factor, shares = 4, shares/4 // 2023 年 1 拆 4 之前
		}
		years = append(years, withShares(y, shares, factor, 1))
	}
	r := Compute(Input{Code: "$AAPL", Years: years, ShareEvents: []ShareEvent{{Date: "2023-08-31", Kind: "split", Ratio: 4}, {Date: "2019-01-01", Kind: "split", Ratio: 2}}})
	s := r.Shares
	require.Len(t, s.Events, 1, "面板第一年之前的拆股不列出")
	require.InDelta(t, 400, *s.Years[0].Adjusted, 1e-9)
	require.InDelta(t, -1, *s.Years[1].Change, 1e-9)
	require.Equal(t, "shrunk", s.Years[2].Direction)
	require.Len(t, s.Shrunk, 4)
	// PE = 市值 ÷ 10：10、20、15、30、25；2021 年最低，分位 20%，2024 年最高，分位 100%。
	require.InDelta(t, 10, *s.Years[0].PE, 1e-9)
	require.InDelta(t, 20, *s.Years[0].PEPercentile, 1e-9)
	require.InDelta(t, 100, *s.Years[3].PEPercentile, 1e-9)
	require.InDelta(t, 40, *s.Years[2].PEPercentile, 1e-9)
	// PB = 市值 ÷ 50。
	require.InDelta(t, 2, *s.Years[0].PB, 1e-9)
	require.InDelta(t, 5, *s.BuybackTotal, 1e-9)
	require.Len(t, s.BuybackYears, 5)
}

// 亏损年份没有 PE；没有股数时不计算股本变化。
func TestShareChangeLossAndNoShares(t *testing.T) {
	y := general(2024, -5, -10, 0, 100)
	y.ParentEquity = ptr(50)
	r := Compute(Input{Code: "SH600000", Years: []Year{general(2023, 20, 10, 5, 100), y}})
	require.Nil(t, r.Shares.Years[1].PE)
	require.NotNil(t, r.Shares.Years[1].PB)
	require.Equal(t, "可比股数不足 2 个财年，不计算股本变化", r.Shares.Note)
	require.Nil(t, r.Shares.CAGR)
	require.Nil(t, r.Shares.BuybackTotal)
	require.Empty(t, r.Shares.BuybackRule)
}

func TestBuybackPurpose(t *testing.T) {
	require.Equal(t, "注销", buybackPurpose("回购股份将用于注销并减少公司注册资本"))
	require.Equal(t, "股权激励或员工持股", buybackPurpose("用于员工持股计划"))
	require.Equal(t, "其他", buybackPurpose(""))
}

// usShares 用日线跳变和封面股数识别拆股，调整封面股数；回购均价按财年末的股本口径。
func TestUSShares(t *testing.T) {
	body := `{"entityName":"Split Inc.","facts":{"dei":{"EntityCommonStockSharesOutstanding":{"units":{"shares":[
 {"end":"2019-10-18","val":100,"accn":"a1","filed":"2019-10-30","form":"10-K"},
 {"end":"2020-10-16","val":396,"accn":"a2","filed":"2020-10-30","form":"10-K"},
 {"end":"2021-10-15","val":380,"accn":"a3","filed":"2021-10-29","form":"10-K"}]}}},
"us-gaap":{
"NetIncomeLoss":{"units":{"USD":[{"start":"2020-09-27","end":"2021-09-25","val":10,"fp":"FY","form":"10-K","filed":"2021-10-29"}]}},
"StockRepurchasedDuringPeriodShares":{"units":{"shares":[
 {"start":"2018-09-30","end":"2019-09-28","val":2,"fp":"FY","form":"10-K","filed":"2019-10-30"},
 {"start":"2019-09-29","end":"2020-09-26","val":16,"fp":"FY","form":"10-K","filed":"2020-10-30"}]}}}}}`
	facts, err := edgar.ParseFacts(1, []byte(body))
	require.NoError(t, err)
	in := Input{Years: []Year{
		{Year: "2021", End: "2021-09-25", Shares: ptr(380), SharesDate: "2021-10-15", Buyback: ptr(100)},
		{Year: "2020", End: "2020-09-26", Shares: ptr(396), SharesDate: "2020-10-16", Buyback: ptr(1600)},
		{Year: "2019", End: "2019-09-28", Shares: ptr(100), SharesDate: "2019-10-18", Buyback: ptr(800)},
	}}
	// 2020-08-31 收盘价从 400 跌到 100：1 拆 4，封面股数 100 → 396 核对通过。
	bars := []*sina.Bar{{Date: "2019-10-18", Close: 380}, {Date: "2020-08-28", Close: 400}, {Date: "2020-08-31", Close: 100}, {Date: "2021-10-15", Close: 150}}
	usShares(&in, facts, bars, nil)
	require.Equal(t, []ShareEvent{{Date: "2020-08-31", Kind: "split", Ratio: 4, Detail: "1 拆 4"}}, in.ShareEvents)
	byYear := map[string]Year{}
	for _, y := range in.Years {
		byYear[y.Year] = y
	}
	require.InDelta(t, 4, *byYear["2019"].ShareFactor, 1e-9)
	require.InDelta(t, 1, *byYear["2020"].ShareFactor, 1e-9)
	require.InDelta(t, 400, *byYear["2019"].BuybackPrice, 1e-9, "2019 财年申报在拆股前，800 ÷ 2")
	require.InDelta(t, 100, *byYear["2020"].BuybackPrice, 1e-9, "2020 财年申报的股数已按拆股调整，1600 ÷ 16")
	require.Nil(t, byYear["2021"].BuybackPrice)
	require.Contains(t, fmt.Sprint(in.ShareNotes), "2021 年没有申报回购股数")

	// 日线失败时不调整拆股，也不算均价。
	in2 := Input{Years: []Year{{Year: "2019", End: "2019-09-28", Shares: ptr(100), SharesDate: "2019-10-18", Buyback: ptr(800)}}}
	usShares(&in2, facts, nil, fmt.Errorf("boom"))
	require.InDelta(t, 1, *in2.Years[0].ShareFactor, 1e-9)
	require.Nil(t, in2.Years[0].BuybackPrice)
	require.Contains(t, fmt.Sprint(in2.ShareNotes), "无法识别拆股")
}
