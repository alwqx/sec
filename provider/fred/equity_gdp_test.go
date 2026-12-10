package fred

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEquityGDP(t *testing.T) {
	equity, err := os.ReadFile("testdata/ncbeilq027s.csv")
	require.NoError(t, err)
	gdp, err := os.ReadFile("testdata/nominal-gdp.csv")
	require.NoError(t, err)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Query().Get("id") {
		case EquitySeriesID:
			w.Write(equity)
		case NominalGDPSeriesID:
			w.Write(gdp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewClient(t.TempDir())
	client.equityEndpoint = server.URL + "?id=" + EquitySeriesID
	client.nominalGDPEndpoint = server.URL + "?id=" + NominalGDPSeriesID
	result, err := client.EquityGDP(context.Background())
	require.NoError(t, err)
	require.Equal(t, "1945Q4", result.EquityRows[0].Period)
	require.Equal(t, 103694.0, *result.EquityRows[0].Value)
	require.Nil(t, result.EquityRows[1].Value, "早期非年末季度为空")
	last := result.EquityRows[len(result.EquityRows)-1]
	require.Equal(t, "2026Q2", last.Period)
	require.Equal(t, "83050847", last.RawValue)
	require.Equal(t, "2026Q3", result.GDPRows[len(result.GDPRows)-1].Period)
	require.False(t, result.Equity.FetchedAt.IsZero())
	require.EqualValues(t, 2, calls.Load())
	_, err = client.EquityGDP(context.Background())
	require.NoError(t, err)
	require.EqualValues(t, 2, calls.Load(), "命中缓存")

	client.Refresh = true
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", http.StatusServiceUnavailable) })
	_, err = client.EquityGDP(context.Background())
	require.ErrorContains(t, err, "503", "数据源缺失时整次失败，不返回部分结果")
}

func TestParseQuarterCSVRejectsBadInput(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown column": "observation_date,GDPC1\n2026-01-01,1\n",
		"bad date":       "observation_date,GDP\n2026-02-01,1\n",
		"duplicate":      "observation_date,GDP\n2026-01-01,1\n2026-01-01,2\n",
		"negative":       "observation_date,GDP\n2026-01-01,-1\n",
		"empty":          "observation_date,GDP\n2026-01-01,.\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseQuarterCSV(raw, "GDP")
			require.Error(t, err)
		})
	}
	rows, err := parseQuarterCSV("\xef\xbb\xbfDATE,GDP\n2026-01-01,.\n2026-04-01,2\n", "GDP")
	require.NoError(t, err)
	require.Nil(t, rows[0].Value)
	require.Equal(t, "2026Q2", rows[1].Period)
	require.Equal(t, 2.0, *rows[1].Value)
}
