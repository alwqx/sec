package kline

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

// 复权方式写错时在联网查询之前报错，不再悄悄当成不复权。
func TestKLineRejectsUnknownFQ(t *testing.T) {
	cmd := NewKLineCLI()
	cmd.SetArgs([]string{"600036", "-f", "xyz"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	require.ErrorContains(t, cmd.Execute(), "不支持的复权方式 xyz")
}

func TestDrawChartValidatesWidthAndRendersTitle(t *testing.T) {
	quotes := []*eastmoney.Quote{
		{Date: time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC), Open: 100, Close: 105, High: 108, Low: 99, Volume: 120000},
		{Date: time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC), Open: 105, Close: 102, High: 107, Low: 101, Volume: 90000},
	}
	sec := &sina.BasicSecurity{Code: "688047", ExCode: "SH688047", Name: "龙芯中科"}
	req := &eastmoney.GetQuoteHistoryReq{Code: "688047", Freq: eastmoney.FreqDay, FQT: eastmoney.QuoteFQTRatio}

	cmd := NewKLineCLI()
	require.NoError(t, cmd.Flags().Set("width", "-10"))
	cmd.SetOut(io.Discard)
	require.ErrorContains(t, drawChart(cmd, sec, req, quotes), "invalid width")

	cmd2 := NewKLineCLI()
	require.NoError(t, cmd2.Flags().Set("width", "100"))
	var out bytes.Buffer
	cmd2.SetOut(&out)
	require.NoError(t, drawChart(cmd2, sec, req, quotes))
	require.Contains(t, out.String(), "日K · 等比前复权")
}
