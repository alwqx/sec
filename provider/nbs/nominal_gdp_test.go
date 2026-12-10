package nbs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func nominalGDPServer(t *testing.T, values []byte) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/new/queryIndexTreeAsync":
			name := map[string]string{"": "root", "a94b8b7365a94874968cabbe392cf679": "groups", "1b1ce0cfd03646dc9e15103ea4c570f6": "catalogs"}[r.URL.Query().Get("pid")]
			if name == "" {
				http.Error(w, "bad directory", 400)
				return
			}
			w.Write(fixture(t, "gdp-"+name))
		case "/new/queryIndicatorsByCid":
			require.Equal(t, "28d936104e304aa191e338eb82b6dc09", r.URL.Query().Get("cid"))
			w.Write(fixture(t, "gdp-nominal-series"))
		case "/stream/esData":
			var body struct {
				Catalog string   `json:"cid"`
				IDs     []string `json:"indicatorIds"`
				Dates   []string `json:"dts"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "28d936104e304aa191e338eb82b6dc09", body.Catalog)
			require.Equal(t, []string{"d22612f09aeb4241bc557ef0ac61b3ba", "8c5fab362d124fa7b91af833b3bd7397"}, body.IDs)
			require.Equal(t, []string{"202401SS-202604SS"}, body.Dates)
			w.Write(values)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestNominalGDP(t *testing.T) {
	server := nominalGDPServer(t, fixture(t, "gdp-nominal-values"))
	defer server.Close()
	client := NewClient("")
	client.baseURL = server.URL
	result, err := client.NominalGDP(context.Background(), &GDPRequest{Begin: "2024Q1", End: "2026Q4"})
	require.NoError(t, err)
	require.Equal(t, "nominal", result.PriceBasis)
	require.Len(t, result.Series, 2)
	require.Len(t, result.Observations, 12)
	byPeriod := map[string]NominalGDPObservation{}
	for _, item := range result.Observations {
		byPeriod[item.Period] = item
	}
	// 国家统计局 2025 年现价当季值，四季相加等于累计值。
	require.Equal(t, 318466.4, *byPeriod["2025Q1"].Value)
	require.Equal(t, 387911.3, *byPeriod["2025Q4"].Value)
	require.Equal(t, 1401879.2, *byPeriod["2025Q4"].YTDValue)
	require.Equal(t, "complete", byPeriod["2026Q3"].Status)
	require.Nil(t, byPeriod["2026Q4"].Value)
	require.Equal(t, "missing-values", byPeriod["2026Q4"].Status)
}

func TestNominalGDPRejectsBadValues(t *testing.T) {
	var response struct {
		Data []valueRow `json:"data"`
	}
	require.NoError(t, json.Unmarshal(fixture(t, "gdp-nominal-values"), &response))
	selected := []GDPSeries{{Key: "nominal-value", SeriesID: "d22612f09aeb4241bc557ef0ac61b3ba"}}
	for name, mutate := range map[string]func([]valueRow) []valueRow{
		"negative":  func(rows []valueRow) []valueRow { rows[1].Values[0].Value = json.RawMessage(`"-1"`); return rows[1:2] },
		"duplicate": func(rows []valueRow) []valueRow { return append(rows[1:2], rows[1]) },
		"bad-code":  func(rows []valueRow) []valueRow { rows[1].Code = "202605SS"; return rows[1:2] },
	} {
		t.Run(name, func(t *testing.T) {
			var rows []valueRow
			raw, _ := json.Marshal(response.Data)
			require.NoError(t, json.Unmarshal(raw, &rows))
			items := map[string]*NominalGDPObservation{"2026Q3": {Period: "2026Q3"}}
			require.Error(t, mergeNominalGDP(mutate(rows), selected, items))
		})
	}
}
