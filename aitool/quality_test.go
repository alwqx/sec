package aitool

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/alwqx/sec/quality"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func stubQuality(t *testing.T, f func(context.Context, string) (*quality.Result, error)) {
	t.Helper()
	saved := analyzeQuality
	t.Cleanup(func() { analyzeQuality = saved })
	analyzeQuality = f
}

func TestQualityTool(t *testing.T) {
	defer gock.Off()
	suggestKey("600036").Reply(200).BodyString(cmbSuggest)
	stubQuality(t, func(_ context.Context, exCode string) (*quality.Result, error) {
		require.Equal(t, "SH600036", exCode)
		return quality.Compute(quality.Input{Code: exCode, Currency: "CNY", Source: "东方财富", Financial: true,
			Years: []quality.Year{{Year: "2025", End: "2025-12-31"}}, Notes: []string{"口径"}}), nil
	})
	result, err := QualityTool().Call(context.Background(), json.RawMessage(`{"code":"600036"}`))
	require.NoError(t, err)
	require.Equal(t, "get_quality", result.Tool)
	require.Equal(t, "2025", result.AsOf)
	require.Equal(t, quality.Disclaimer, result.Disclaimer)
	require.Contains(t, result.Notes[0], "金额单位是元")
	require.Contains(t, result.Notes, "口径")
	data := result.Data.(*quality.Result)
	require.Equal(t, "招商银行", data.Name, "没有名称时用新浪的名称")
}

func TestQualityToolErrors(t *testing.T) {
	_, err := QualityTool().Call(context.Background(), json.RawMessage(`{"code":" "}`))
	require.True(t, IsInputError(err))
	_, err = QualityTool().Call(context.Background(), json.RawMessage(`{"code":"x","foo":1}`))
	require.True(t, IsInputError(err))

	defer gock.Off()
	suggestKey("600036").Reply(200).BodyString(cmbSuggest)
	stubQuality(t, func(context.Context, string) (*quality.Result, error) {
		return nil, fmt.Errorf("外国公司：%w", quality.ErrUnsupported)
	})
	_, err = QualityTool().Call(context.Background(), json.RawMessage(`{"code":"600036"}`))
	require.True(t, IsInputError(err))
	require.Contains(t, err.Error(), "外国公司")
}
