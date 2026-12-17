package macroservice

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func mockFRED(t *testing.T, name string) {
	t.Helper()
	raw, err := os.ReadFile("../provider/fred/testdata/" + name)
	require.NoError(t, err)
	gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").Reply(200).BodyString(string(raw))
}

func TestUSGDPQuarterDefaults(t *testing.T) {
	// 北京已进入四月，UTC仍是三月，默认只能截至上一年Q4。
	begin, end, err := usGDPQuarters("", "", time.Date(2025, 4, 1, 0, 30, 0, 0, time.FixedZone("CST", 8*3600)))
	require.NoError(t, err)
	require.Equal(t, "2023Q1", begin)
	require.Equal(t, "2024Q4", end)
	begin, end, err = usGDPQuarters("", "", time.Date(2025, 4, 1, 0, 30, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, "2023Q2", begin)
	require.Equal(t, "2025Q1", end)
	begin, end, err = usGDPQuarters("", "1947Q1", time.Now())
	require.NoError(t, err)
	require.Equal(t, "1947Q1", begin)
	require.Equal(t, begin, end)
}

func TestMonthDefaults(t *testing.T) {
	// 美国指标按UTC取上个月，并按系列起点截断。
	begin, end, err := usMonths("", "", time.Date(2025, 4, 1, 0, 30, 0, 0, time.FixedZone("CST", 8*3600)), "197201")
	require.NoError(t, err)
	require.Equal(t, "202403", begin)
	require.Equal(t, "202502", end)
	begin, end, err = usMonths("", "197205", time.Now(), "197201")
	require.NoError(t, err)
	require.Equal(t, "197201", begin)
	require.Equal(t, "197205", end)
	// 中国指标按本地时间取上个月。
	begin, end, err = cnMonths("", "", time.Date(2025, 4, 1, 0, 30, 0, 0, time.FixedZone("CST", 8*3600)))
	require.NoError(t, err)
	require.Equal(t, "202404", begin)
	require.Equal(t, "202503", end)
	_, _, err = cnMonths("", "2025-03", time.Now())
	require.EqualError(t, err, "无效截至月份: 2025-03")
}

func TestInvalidQueryErrorsAreTyped(t *testing.T) {
	ctx := context.Background()
	common := func(begin, end string) Common { return Common{Begin: begin, End: end, NoCache: true} }
	for name, run := range map[string]func() error{
		"gdp before 1947": func() error { _, err := USGDP(ctx, USGDPQuery{Common: common("1946Q4", "1947Q1")}); return err },
		"gdp bad quarter": func() error { _, err := USGDP(ctx, USGDPQuery{Common: common("2025Q5", "2025Q5")}); return err },
		"bad sector": func() error {
			_, err := USProduction(ctx, USProductionQuery{Common: common("202401", "202401"), Indicator: "industrial-production", Sector: "bad"})
			return err
		},
		"bad indicator": func() error {
			_, err := USProduction(ctx, USProductionQuery{Common: common("202401", "202401"), Indicator: "bad", Sector: "total"})
			return err
		},
		"production before start": func() error {
			_, err := USProduction(ctx, USProductionQuery{Common: common("196612", "196701"), Indicator: "capacity-utilization", Sector: "total"})
			return err
		},
		"production reversed": func() error {
			_, err := USProduction(ctx, USProductionQuery{Common: common("202502", "202501"), Indicator: "industrial-production", Sector: "total"})
			return err
		},
		"lpr before 201908": func() error { _, err := CNLPR(ctx, CNLPRQuery{Common: common("201907", "201908")}); return err },
		"lpr bad month":     func() error { _, err := CNLPR(ctx, CNLPRQuery{Common: common("202513", "202513")}); return err },
		"unknown indicator": func() error { _, err := Dataset(ctx, Query{Region: "us", Command: "nope"}); return err },
		"unsupported option": func() error {
			_, err := Dataset(ctx, Query{Region: "us", Command: "gdp", Common: common("2025Q1", "2025Q1"), Options: map[string]string{"vintages": "true"}})
			return err
		},
		"cn treasury one year": func() error { _, err := CNTreasury(ctx, common("20240101", "20250101")); return err },
		"cn fiscal before start": func() error {
			_, err := CNFiscal(ctx, FiscalQuery{Common: common("201412", "201501"), Budget: "all"})
			return err
		},
		"bad switch sectors": func() error {
			_, err := Dataset(ctx, Query{Region: "cn", Command: "electricity-consumption", Common: common("202401", "202401"), Options: map[string]string{"sectors": "yes"}})
			return err
		},
		"bad switch age groups": func() error {
			_, err := Dataset(ctx, Query{Region: "cn", Command: "unemployment", Common: common("202401", "202401"), Options: map[string]string{"age-groups": "false"}})
			return err
		},
		"misspelled option": func() error {
			_, err := Dataset(ctx, Query{Region: "us", Command: "industrial-production", Common: common("202401", "202401"), Options: map[string]string{"sectors": "manufacturing"}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := run()
			require.ErrorIs(t, err, ErrInvalidQuery)
			var typed *InvalidQueryError
			require.True(t, errors.As(err, &typed))
			// 文案保持 provider 原文，不加前缀。
			require.NotContains(t, err.Error(), ErrInvalidQuery.Error())
		})
	}
	_, err := USGDP(ctx, USGDPQuery{Common: common("1946Q4", "1947Q1")})
	require.EqualError(t, err, "美国实际GDP季度查询支持自1947Q1起")
}

func TestUpstreamErrorsAreNotInvalidQuery(t *testing.T) {
	defer gock.Off()
	gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").Times(2).Reply(503)
	_, err := Dataset(context.Background(), Query{Region: "us", Command: "industrial-production", Common: Common{Begin: "202401", End: "202401", NoCache: true}})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrInvalidQuery)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = USProduction(ctx, USProductionQuery{Common: Common{Begin: "202401", End: "202401", NoCache: true}, Indicator: "industrial-production", Sector: "total"})
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, ErrInvalidQuery)
}

func TestDatasetDispatchesWithOptions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	defer gock.Off()
	for _, test := range []struct {
		command, sector, series string
	}{
		{"industrial-production", "", "INDPRO"},
		{"industrial-production", "manufacturing", "IPMAN"},
		{"capacity-utilization", "manufacturing", "MCUMFN"},
	} {
		mockFRED(t, "production.csv")
		options := map[string]string{}
		if test.sector != "" {
			options["sector"] = test.sector
		}
		dataset, err := Dataset(context.Background(), Query{Region: "us", Command: test.command, Options: options, Common: Common{Begin: "202402", End: "202402", Refresh: true}})
		require.NoError(t, err)
		require.NotEmpty(t, dataset.Observations)
		require.Contains(t, string(dataset.Original), `"series_id":"`+test.series+`"`)
	}
	mockFRED(t, "us-gdp.csv")
	dataset, err := Dataset(context.Background(), Query{Region: "us", Command: "gdp", Common: Common{Begin: "2026Q1", End: "2026Q2", NoCache: true}})
	require.NoError(t, err)
	require.Equal(t, "US", dataset.Region)
	require.True(t, gock.IsDone())
}

func TestSupports(t *testing.T) {
	require.True(t, Supports("us", "gdp"))
	require.True(t, Supports("cn", "lpr"))
	require.True(t, Supports("us", "treasury"))
	require.False(t, Supports("us", "nope"))
	commands := Commands()
	require.Len(t, commands, len(registry))
	require.Equal(t, [2]string{"cn", "core-cpi"}, commands[0])
}
