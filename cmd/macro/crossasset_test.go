package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alwqx/sec/crossasset"
	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/stretchr/testify/require"
)

func fakeCrossAsset(t *testing.T, export func(context.Context, macroservice.ExportQuery) ([]byte, error)) {
	t.Helper()
	t.Cleanup(macroservice.StubCrossAsset(
		func(_ context.Context, kind, _ string, _, _ time.Time, _ bool) (crossasset.Asset, error) {
			switch kind {
			case "stock":
				return crossasset.Asset{ID: "stock:SH600519", Label: "贵州茅台 SH600519", Market: crossasset.MarketCN, Points: []crossasset.Point{
					{Date: "2026-03-10", Value: 1500}, {Date: "2026-03-11", Value: 1510}, {Date: "2026-03-12", Value: 1520}}}, nil
			case "fx":
				return crossasset.Asset{ID: "fx:USD/CNY", Label: "USD/CNY 纽约 12:00", Market: crossasset.MarketUSFXNoon, Points: []crossasset.Point{
					{Date: "2026-03-10", Value: 7.11}, {Date: "2026-03-11", Value: 7.12}}}, nil
			}
			return crossasset.Asset{}, errors.New("unexpected")
		},
		export,
		func() time.Time { return time.Date(2026, 3, 20, 4, 0, 0, 0, time.UTC) },
	))
}

func effrDataset(t *testing.T) []byte {
	t.Helper()
	ny, _ := time.LoadLocation("America/New_York")
	v := 3.63
	at := time.Date(2026, 3, 11, 9, 0, 0, 0, ny).UTC()
	published := "2026-03-11"
	d := macrodata.Dataset{Region: "US", Series: []macrodata.Series{
		{ID: "us.effr.rate", Unit: "percent", Frequency: "daily", PublicationBasis: "次一营业日美东 9:00"},
		{ID: "us.effr.p99", Unit: "percent", Frequency: "daily"},
	}, Observations: []macrodata.Observation{
		{SeriesID: "us.effr.rate", Period: "20260310", Value: &v, PublishedDate: &published, PublishedDateStatus: macrodata.PublishedConvention, AvailableAt: &at, AvailableAtBasis: macrodata.AvailableReleaseTime},
		{SeriesID: "us.effr.p99", Period: "20260310", Value: &v, PublishedDateStatus: macrodata.PublishedUnknown},
	}}
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	return raw
}

func TestCrossAssetCLITable(t *testing.T) {
	fakeCrossAsset(t, func(context.Context, macroservice.ExportQuery) ([]byte, error) { return effrDataset(t), nil })
	root := NewMacroCLI()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"cross-asset", "--asset", "stock:600519", "--asset", "fx:usd/cny", "--macro", "us/effr", "--macro", "us/effr:us.effr.p99", "--begin", "20260310", "--end", "20260312"})
	require.NoError(t, root.Execute())
	text := out.String()
	require.Contains(t, text, "贵州茅台 SH600519")
	require.Contains(t, text, "7.11（2026-03-10）")
	require.Contains(t, text, "3.63（2026-03-10）")
	require.Contains(t, text, "公布日未知")
	require.Contains(t, text, "point-in-time")
}

func TestCrossAssetCLIJSON(t *testing.T) {
	fakeCrossAsset(t, func(context.Context, macroservice.ExportQuery) ([]byte, error) { return effrDataset(t), nil })
	root := NewMacroCLI()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"cross-asset", "--asset", "stock:600519", "--macro", "us/effr", "--begin", "20260310", "--end", "20260312", "--json"})
	require.NoError(t, root.Execute())
	var got crossasset.Result
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Equal(t, "stock:SH600519", got.Anchor)
	require.False(t, got.Macros[0].PointInTime)
	require.NotEmpty(t, got.Macros[0].RevisionNote)
}
