package keqiang

import (
	"testing"
	"time"

	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/stretchr/testify/require"
)

func f(v float64) *float64 { return &v }

func loan(period string, households, enterprises *float64) pbc.LoanObservation {
	return pbc.LoanObservation{Region: "CN", Period: period, BalanceSource: "https://www.pbc.gov.cn/loans-" + period[:4] + ".htm", Components: []pbc.LoanComponent{
		{Key: "total", Balance: f(1)}, {Key: "households-long", Balance: households}, {Key: "enterprises-long", Balance: enterprises},
	}}
}

func TestComputeWeightsAndAlignment(t *testing.T) {
	rail := []Point{{Period: "202601", Note: "1 月未单独发布，并入 2 月累计"}, {Period: "202602", YoY: f(2)}, {Period: "202603", YoY: f(4.5)}}
	power := []Point{{Period: "202602", YoY: f(3)}, {Period: "202603", YoY: f(1.6)}}
	loans := []pbc.LoanObservation{
		loan("202501", f(400), f(600)), loan("202502", f(400), f(600)), loan("202503", f(400), f(600)),
		loan("202601", f(420), f(630)), loan("202602", f(410), f(640)), loan("202603", f(450.5), f(650.25)),
	}
	result, err := Compute("202601", "202603", PowerConsumption, rail, power, loans)
	require.NoError(t, err)
	require.Equal(t, Weights{Loans: 0.40, Power: 0.25, Rail: 0.35}, result.Weights)
	require.Equal(t, "market_convention", result.WeightsBasis)
	require.Contains(t, result.Note, "不是官方定义")
	require.Equal(t, "全社会用电量", result.PowerTitle)
	require.Len(t, result.Observations, 3)

	jan := result.Observations[0]
	require.Equal(t, 5.0, *jan.Loans.YoY)
	require.Nil(t, jan.Rail.YoY)
	require.Equal(t, "1 月未单独发布，并入 2 月累计", jan.Rail.Note)
	require.Equal(t, "来源未返回该月", jan.Power.Note)
	require.Nil(t, jan.Index)
	require.Equal(t, "全社会用电量、铁路货运量同比缺失，合成值为空", jan.Note)

	feb := result.Observations[1]
	require.Equal(t, 5.0, *feb.Loans.YoY)
	require.Equal(t, 1000.0, *feb.Loans.PreviousBalance)
	require.Equal(t, 1050.0, *feb.Loans.Balance)
	require.Equal(t, "202502", feb.Loans.PreviousPeriod)
	// 0.40*5 + 0.25*3 + 0.35*2 = 3.45
	require.Equal(t, 3.45, *feb.Index)
	require.Empty(t, feb.Note)

	mar := result.Observations[2]
	// (1100.75/1000 - 1) * 100 = 10.075 -> 10.08；0.40*10.08 + 0.25*1.6 + 0.35*4.5 = 6.007 -> 6.01
	require.Equal(t, 10.08, *mar.Loans.YoY)
	require.Equal(t, 6.01, *mar.Index)
}

func TestComputeLoanEdgeCases(t *testing.T) {
	rail := []Point{{Period: "202101", YoY: f(1)}, {Period: "202102", YoY: f(1)}, {Period: "202103", YoY: f(1)}}
	power := []Point{{Period: "202101", YoY: f(1)}, {Period: "202102", YoY: f(1)}, {Period: "202103", YoY: f(1)}}
	loans := []pbc.LoanObservation{
		loan("202001", f(10), f(10)), loan("202002", f(10), nil),
		loan("202101", f(11), f(11)), loan("202102", f(11), f(11)),
	}
	result, err := Compute("202101", "202103", PowerGeneration, rail, power, loans)
	require.NoError(t, err)
	require.Equal(t, "发电量", result.PowerTitle)
	require.Equal(t, 10.0, *result.Observations[0].Loans.YoY)
	require.Equal(t, 4.6, *result.Observations[0].Index)
	require.Nil(t, result.Observations[1].Loans.YoY)
	require.Equal(t, "缺少上年同月中长期贷款余额", result.Observations[1].Loans.Note)
	require.Equal(t, "中长期贷款同比缺失，合成值为空", result.Observations[1].Note)
	require.Equal(t, "人民银行未返回该月贷款余额", result.Observations[2].Loans.Note)
	require.Nil(t, result.Observations[2].Index)
}

func TestComputeRejectsBadInput(t *testing.T) {
	_, err := Compute("202012", "202101", PowerConsumption, nil, nil, nil)
	require.ErrorContains(t, err, "最早可查询 202101")
	_, err = Compute("202102", "202101", PowerConsumption, nil, nil, nil)
	require.ErrorContains(t, err, "开始月份不能晚于截至月份")
	_, err = Compute("202101", "202101", "industrial", nil, nil, nil)
	require.ErrorContains(t, err, "无效的用电量口径")
	_, err = Compute("202101", "202101", PowerConsumption, []Point{{Period: "202101"}, {Period: "202101"}}, nil, nil)
	require.ErrorContains(t, err, "铁路货运量所属期重复")
	_, err = Compute("202101", "202101", PowerConsumption, nil, nil, []pbc.LoanObservation{loan("202101", f(1), f(1)), loan("202101", f(1), f(1))})
	require.ErrorContains(t, err, "人民币贷款所属期重复")
	_, err = Compute("202101", "202101", PowerConsumption, nil, nil, []pbc.LoanObservation{loan("202101", f(-1), f(1))})
	require.ErrorContains(t, err, "余额为负")
}

func TestLoansBegin(t *testing.T) {
	require.Equal(t, "202001", LoansBegin("202101"))
	require.Equal(t, "202001", LoansBegin("202012"))
	require.Equal(t, "202503", LoansBegin("202603"))
}

func TestAdapters(t *testing.T) {
	fetched := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	points := FromVolume([]nbs.VolumeObservation{{Period: "202610", YoY: f(2.1), Source: "nbs", FetchedAt: fetched}, {Period: "202601", Note: "合并"}})
	require.Equal(t, 2.1, *points[0].YoY)
	require.Equal(t, fetched, *points[0].FetchedAt)
	require.Nil(t, points[1].FetchedAt)
	require.Equal(t, "合并", points[1].Note)

	published := time.Date(2026, 11, 23, 8, 55, 30, 0, time.UTC)
	points = FromElectricity(&nea.ElectricityResult{Observations: []nea.ElectricityObservation{{Period: "202610", YoY: f(1.6), Source: "nea", PublishedAt: &published}}})
	require.Equal(t, 1.6, *points[0].YoY)
	require.Equal(t, published, *points[0].PublishedAt)
	require.Nil(t, FromElectricity(nil))
}
