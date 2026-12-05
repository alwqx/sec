package aitool

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/alwqx/sec/crossasset"
	"github.com/stretchr/testify/require"
)

type fakeAligner struct {
	fakeMacro
	queries []CrossAssetQuery
	err     error
}

func (f *fakeAligner) AlignCrossAsset(_ context.Context, q CrossAssetQuery) (*crossasset.Result, error) {
	f.queries = append(f.queries, q)
	if f.err != nil {
		return nil, f.err
	}
	r := &crossasset.Result{Begin: "2026-01-01", End: "2026-03-12", Anchor: "stock:SH600519", Notes: []string{crossasset.RevisionNote}}
	for i := 0; i < 30; i++ {
		r.Rows = append(r.Rows, crossasset.Row{Date: fmt.Sprintf("row-%02d", i)})
	}
	releases := []crossasset.Release{}
	for i := 0; i < 10; i++ {
		releases = append(releases, crossasset.Release{Period: fmt.Sprintf("p%02d", i), Aligned: true})
	}
	r.Macros = []crossasset.MacroInfo{{ID: "us/effr", SeriesID: "us.effr.rate", RevisionNote: crossasset.RevisionNote, Releases: releases, AlignedCount: 10}}
	return r, nil
}

func TestDefaultRegistersCrossAssetOnlyWithAligner(t *testing.T) {
	_, ok := Default(&fakeMacro{}).Lookup("align_cross_asset")
	require.False(t, ok)
	_, ok = Default(&fakeAligner{}).Lookup("align_cross_asset")
	require.True(t, ok)
}

func TestCrossAssetTool(t *testing.T) {
	source := &fakeAligner{}
	tool := CrossAssetTool(source)
	_, err := tool.Call(context.Background(), json.RawMessage(`{}`))
	require.True(t, IsInputError(err))
	_, err = tool.Call(context.Background(), json.RawMessage(`{"assets":["bond:10y"],"begin":"20260101"}`))
	require.True(t, IsInputError(err))
	require.Empty(t, source.queries)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"assets":["stock:600519","fx:USD/CNY"],"macros":["us/effr"],"begin":"2026-01-01","end":"2026-03-12"}`))
	require.NoError(t, err)
	require.Equal(t, CrossAssetQuery{Assets: []string{"stock:600519", "fx:USD/CNY"}, Macros: []string{"us/effr"}, Begin: "20260101", End: "20260312"}, source.queries[0])
	data := result.Data.(crossAssetData)
	require.Equal(t, 30, data.TotalRows)
	require.Len(t, data.Rows, crossAssetRows)
	require.Equal(t, "row-29", data.Rows[len(data.Rows)-1].Date)
	require.Len(t, data.Macros[0].RecentReleases, crossAssetReleases)
	require.Equal(t, "p09", data.Macros[0].RecentReleases[crossAssetReleases-1].Period)
	require.False(t, data.Macros[0].PointInTime)
	require.Contains(t, result.Notes, crossasset.RevisionNote)
	require.Equal(t, "2026-03-12", result.AsOf)

	source.err = Inputf("资产写法无效")
	_, err = tool.Call(context.Background(), json.RawMessage(`{"assets":["x"]}`))
	require.True(t, IsInputError(err))
}
