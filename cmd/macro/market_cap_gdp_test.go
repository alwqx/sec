package macro

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/alwqx/sec/marketcapgdp"
	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func marketCapCommand(t *testing.T, region string, args ...string) *cobra.Command {
	t.Helper()
	command := newCNMarketCapGDPCLI()
	if region == "us" {
		command = newUSMarketCapGDPCLI()
	}
	require.NoError(t, command.ParseFlags(args))
	return command
}

func TestMarketCapGDPRanges(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	begin, end, err := marketCapGDPMonths(marketCapCommand(t, "cn"), now)
	require.NoError(t, err)
	require.Equal(t, []string{"202512", "202611"}, []string{begin, end})
	begin, _, err = marketCapGDPMonths(marketCapCommand(t, "cn", "--end", "200805"), now)
	require.NoError(t, err)
	require.Equal(t, cnexchange.EarliestMonth, begin, "默认开始月份不早于最早可得月份")
	for _, args := range [][]string{{"--end", "202612"}, {"--begin", "200712"}, {"--begin", "202611", "--end", "202610"}} {
		_, _, err := marketCapGDPMonths(marketCapCommand(t, "cn", args...), now)
		require.Error(t, err, "%v", args)
	}

	begin, end, err = marketCapGDPQuarters(marketCapCommand(t, "us"), now)
	require.NoError(t, err)
	require.Equal(t, []string{"2024Q4", "2026Q3"}, []string{begin, end})
	begin, _, err = marketCapGDPQuarters(marketCapCommand(t, "us", "--end", "1948Q1"), now)
	require.NoError(t, err)
	require.Equal(t, "1947Q4", begin)
	for _, args := range [][]string{{"--end", "2026Q4"}, {"--begin", "1947Q3", "--end", "1948Q1"}, {"--begin", "2026Q2", "--end", "2026Q1"}, {"--end", "2026-3"}} {
		_, _, err := marketCapGDPQuarters(marketCapCommand(t, "us", args...), now)
		require.Error(t, err, "%v", args)
	}
}

func marketCapResult(t *testing.T) *marketcapgdp.Result {
	t.Helper()
	gdp := &nbs.NominalGDPResult{}
	for period, v := range map[string]float64{"2025Q4": 387911.3, "2026Q1": 334192.9, "2026Q2": 361511.1, "2026Q3": 375367.2} {
		v := v
		gdp.Observations = append(gdp.Observations, nbs.NominalGDPObservation{Period: period, Value: &v})
	}
	total := 1016126.23
	caps := &cnexchange.MarketCapResult{Begin: "202611", End: "202611", Observations: []cnexchange.MarketCapObservation{{Period: "202611", TradeDate: "2026-11-30", Total: &total}}}
	result, err := marketcapgdp.CN(caps, gdp)
	require.NoError(t, err)
	return result
}

func TestWriteMarketCapGDP(t *testing.T) {
	for _, mode := range []string{"table", "json", "standard-json"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{}
			if mode != "table" {
				args = append(args, "--"+mode)
			}
			command := marketCapCommand(t, "cn", args...)
			var out bytes.Buffer
			command.SetOut(&out)
			require.NoError(t, writeMarketCapGDP(command, marketCapResult(t)))
			switch mode {
			case "table":
				require.Contains(t, out.String(), "69.65")
				require.Contains(t, out.String(), "2025Q4—2026Q3")
				require.Contains(t, out.String(), "不构成估值结论或投资建议")
			case "json":
				var got marketcapgdp.Result
				require.NoError(t, json.Unmarshal(out.Bytes(), &got))
				require.Equal(t, 69.65, *got.Observations[0].Ratio)
				require.Equal(t, "2026-11-30", got.Observations[0].MarketCap.Date)
			case "standard-json":
				var got macrodata.Dataset
				require.NoError(t, json.Unmarshal(out.Bytes(), &got))
				require.Equal(t, "1", got.SchemaVersion)
				require.Len(t, got.Series, 3)
			}
		})
	}
}
