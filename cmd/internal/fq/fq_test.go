package fq

import (
	"fmt"
	"testing"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/stretchr/testify/require"
)

func TestExplain(t *testing.T) {
	require.NoError(t, Explain(nil, eastmoney.QuoteFQTRatio, "HK02800", "盈富基金"))
	other := fmt.Errorf("x: %w", sina.ErrNoAdjustFactors)
	require.Same(t, other, Explain(other, eastmoney.QuoteFQTFront, "HK02800", "盈富基金"), "只处理等比复权")
	for _, tc := range []struct {
		err  error
		want string
	}{
		{sina.ErrNoAdjustFactors, "新浪没有 HK02800（盈富基金）的复权因子"},
		{history.ErrRangeNotCovered, "近 4 年内"},
		{history.ErrAdjustMismatch, "对不上"},
		{history.ErrRatioUnavailable, "等比复权暂时不可用"},
		{history.ErrAdjustedUnavailable, "无法核对 HK02800（盈富基金）的新浪复权因子"},
	} {
		require.ErrorContains(t, Explain(fmt.Errorf("w: %w", tc.err), eastmoney.QuoteFQTRatio, "HK02800", "盈富基金"), tc.want)
	}
}
