package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/alwqx/sec/quality"
	"github.com/stretchr/testify/require"
)

func TestQuality(t *testing.T) {
	srv := usServer(t)
	saved := analyzeQuality
	t.Cleanup(func() { analyzeQuality = saved })
	analyzeQuality = func(_ context.Context, code string, _ quality.USClient) (*quality.Result, error) {
		switch code {
		case "SH600519", "$AAPL":
			return quality.Compute(quality.Input{Code: code, Name: "测试"}), nil
		case "SZ000001":
			return nil, quality.ErrNoData
		case "$TSM":
			return nil, fmt.Errorf("这家公司按国际会计准则（IFRS）申报：%w", quality.ErrUnsupported)
		}
		return nil, errors.New("boom")
	}
	for _, code := range []string{"SH600519", "$aapl"} {
		rr := usRequest(t, srv, "/api/v1/quality?code="+code)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var data quality.Result
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
		require.Equal(t, "测试", data.Name)
		require.NotEmpty(t, data.Disclaimer)
	}
	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/quality?code=HK00700").Code)
	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/quality?code=600519").Code)
	require.Equal(t, http.StatusNotFound, usRequest(t, srv, "/api/v1/quality?code=SZ000001").Code)
	rr := usRequest(t, srv, "/api/v1/quality?code=$TSM")
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code)
	require.Contains(t, rr.Body.String(), "IFRS")
	require.Equal(t, http.StatusBadGateway, usRequest(t, srv, "/api/v1/quality?code=SH600000").Code)
}
