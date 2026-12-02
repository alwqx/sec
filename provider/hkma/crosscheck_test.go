package hkma

import (
	"context"
	"math"
	"testing"

	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/provider/fred"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

type crossCheck struct {
	matched, onlyHKMA, onlyFRED int
	maxDiff                     float64
	maxDate                     string
}

// compareUSDHKD 按日期比对 HKMA 香港收市中间价与 FRED（美联储 H.10）纽约中午价。
// 两者时点不同，只用于校验数值量级与日期覆盖，不能拼接为同一序列。
func compareUSDHKD(hkma, h10 *forex.Result) crossCheck {
	values := func(result *forex.Result) map[string]float64 {
		out := map[string]float64{}
		for _, item := range result.Observations {
			if item.Pair == "USD/HKD" && item.Value != nil {
				out[item.Date] = *item.Value
			}
		}
		return out
	}
	a, b := values(hkma), values(h10)
	var check crossCheck
	for date, value := range a {
		other, ok := b[date]
		if !ok {
			check.onlyHKMA++
			continue
		}
		check.matched++
		if diff := math.Abs(value - other); diff > check.maxDiff {
			check.maxDiff, check.maxDate = diff, date
		}
	}
	check.onlyFRED = len(b) - check.matched
	return check
}

func TestCrossCheckWithFREDOffline(t *testing.T) {
	defer gock.Off()
	gock.New("https://api.hkma.gov.hk").Get("/").Reply(200).BodyString(string(fixture(t)))
	// 美联储 H.10 官方页面 2024-01 的 USD/HKD 值；元旦无观测。
	gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").Reply(200).BodyString("observation_date,DEXCHUS,DEXHKUS\n2024-01-01,,\n2024-01-02,7.1,7.8150\n2024-01-03,7.1,7.8078\n2024-01-04,7.1,7.8081\n2024-01-05,7.1,7.8092\n2024-01-08,7.1,7.8065\n")
	req := &forex.Request{Pairs: Pairs, Begin: "20240101", End: "20240108"}
	hk, err := NewClient("").ForexHistory(context.Background(), req)
	require.NoError(t, err)
	us, err := fred.NewClient("").ForexHistory(context.Background(), &forex.Request{Pairs: []string{"USD/HKD"}, Begin: req.Begin, End: req.End})
	require.NoError(t, err)
	check := compareUSDHKD(hk, us)
	require.Equal(t, 5, check.matched)
	require.Equal(t, 1, check.onlyHKMA, "HKMA 保留周六 2024-01-06")
	require.Equal(t, 0, check.onlyFRED)
	require.Less(t, check.maxDiff, 0.01)
	require.Equal(t, "2024-01-03", check.maxDate)
}

// 2026-12-01 线上核验（H.10 自 2000 年起）：6394 个共同日期，|差值| 中位数 0.0010、
// 99分位 0.0074、最大 0.0215 港元（2003-11-10），见 docs/forex.md。
func TestCrossCheckWithFREDLive(t *testing.T) {
	t.Skip("仅用于开发调试")
	req := &forex.Request{Pairs: Pairs, Begin: "20000103", End: "20261031"}
	hk, err := NewClient("").ForexHistory(context.Background(), req)
	require.NoError(t, err)
	us, err := fred.NewClient("").ForexHistory(context.Background(), &forex.Request{Pairs: []string{"USD/HKD"}, Begin: req.Begin, End: req.End})
	require.NoError(t, err)
	check := compareUSDHKD(hk, us)
	t.Logf("%+v", check)
	require.Greater(t, check.matched, 6000)
	require.Less(t, check.maxDiff, 0.05)
}
