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
	savedPeers := loadQualityPeers
	t.Cleanup(func() {
		analyzeQuality = saved
		loadQualityPeers = savedPeers
	})
	analyzeQuality = func(_ context.Context, code string, _ quality.USClient) (*quality.Result, error) {
		switch code {
		case "SH600519", "$AAPL":
			v := 30.0
			return quality.Compute(quality.Input{
				Code:  code,
				Name:  "测试",
				Years: []quality.Year{{Year: "2025", End: "2025-12-31", ROE: &v}},
			}), nil
		case "SZ000001":
			return nil, quality.ErrNoData
		case "$TSM":
			return nil, fmt.Errorf("这家公司按国际会计准则（IFRS）申报：%w", quality.ErrUnsupported)
		}
		return nil, errors.New("boom")
	}
	loadQualityPeers = func(_ context.Context, r *quality.Result, opts quality.PeerOptions) {
		r.Peers = &quality.Peers{
			Scheme:       "sw2021",
			SchemeLabel:  "申万2021二级",
			IndustryCode: "340500",
			Industry:     "食品饮料 > 白酒Ⅱ",
			Date:         opts.Date,
			Year:         "2025",
			Total:        1,
			Available:    1,
			Metrics:      []quality.PeerMetric{},
			Items:        []quality.PeerItem{},
			Notes:        []string{},
		}
	}
	for _, code := range []string{"SH600519", "$aapl"} {
		rr := usRequest(t, srv, "/api/v1/quality?code="+code+"&date=20261210")
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var data quality.Result
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &data))
		require.Equal(t, "测试", data.Name)
		require.NotEmpty(t, data.Disclaimer)
		require.NotNil(t, data.Peers)
		require.Equal(t, "2026-12-10", data.Peers.Date)
	}
	rrNoPeers := usRequest(t, srv, "/api/v1/quality?code=SH600519&peers=false")
	require.Equal(t, http.StatusOK, rrNoPeers.Code)
	var noPeersData quality.Result
	require.NoError(t, json.Unmarshal(rrNoPeers.Body.Bytes(), &noPeersData))
	require.Nil(t, noPeersData.Peers)

	rrBadDate := usRequest(t, srv, "/api/v1/quality?code=SH600519&date=bad")
	require.Equal(t, http.StatusBadRequest, rrBadDate.Code)
	require.Contains(t, rrBadDate.Body.String(), `--date \"bad\" 格式不对，应为 YYYYMMDD 或 YYYY-MM-DD`)
	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/quality?code=HK00700").Code)
	require.Equal(t, http.StatusBadRequest, usRequest(t, srv, "/api/v1/quality?code=600519").Code)
	require.Equal(t, http.StatusNotFound, usRequest(t, srv, "/api/v1/quality?code=SZ000001").Code)
	rr := usRequest(t, srv, "/api/v1/quality?code=$TSM")
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code)
	require.Contains(t, rr.Body.String(), "IFRS")
	require.Equal(t, http.StatusBadGateway, usRequest(t, srv, "/api/v1/quality?code=SH600000").Code)
}
