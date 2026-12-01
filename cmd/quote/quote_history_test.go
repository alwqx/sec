package quote

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/stretchr/testify/require"
)

func TestPrintQuoteHistory(t *testing.T) {
	now := time.Now()
	// 2025-06-03 真实数据
	quote1 := &eastmoney.Quote{
		Date:       now.Add(-24 * time.Hour),
		Code:       "600036",
		Name:       "招商银行",
		Market:     1,
		Open:       30.19,
		Close:      30.32,
		High:       30.46,
		Low:        30.12,
		Volume:     1789000000,
		TurnOver:   590000,
		Amplitude:  1.12,
		ChangeRate: -0.26,
		Change:     -0.08,
		Velocity:   0.82,
	}

	// 2025-06-04 真实数据
	quote2 := &eastmoney.Quote{
		Date:       now.Add(-48 * time.Hour),
		Code:       "600036",
		Name:       "招商银行",
		Market:     1,
		Open:       30.38,
		Close:      30.8,
		High:       30.98,
		Low:        30.3,
		Volume:     2579000000,
		TurnOver:   839200,
		Amplitude:  2.24,
		ChangeRate: 1.58,
		Change:     0.48,
		Velocity:   1.16,
	}

	printQuoteHistory(os.Stdout, []*eastmoney.Quote{quote1, quote2})
}

func TestFallbackQuoteHidesMissingTurnover(t *testing.T) {
	quote := &eastmoney.Quote{NoTurnover: true}
	require.Equal(t, "-", turnoverText(quote))
	require.Equal(t, "-", velocityText(quote))
	quote = &eastmoney.Quote{TurnOver: 100000000, Velocity: 1.5}
	require.NotEqual(t, "-", turnoverText(quote))
	require.Equal(t, "1.5", velocityText(quote))

	quote = &eastmoney.Quote{Close: 11, NoChange: true}
	require.Equal(t, "11", closeText(quote))
	require.Equal(t, "-", amplitudeText(quote))
	quote = &eastmoney.Quote{Close: 11, Change: 1, ChangeRate: 10, Amplitude: 2}
	require.Equal(t, "11 1 10%", closeText(quote))
	require.Equal(t, "2", amplitudeText(quote))
}

// 复权方式写错时在联网查询之前报错，不再悄悄当成不复权。
func TestQuoteHistoryRejectsUnknownFQ(t *testing.T) {
	cmd := NewQuoteHistoryCLI()
	cmd.SetArgs([]string{"600036", "-f", "xyz"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	require.ErrorContains(t, cmd.Execute(), "不支持的复权方式 xyz")
}

func TestHistoryPriceText(t *testing.T) {
	require.Equal(t, "30.19", historyPriceText(30.19), "东方财富原始价格不变")
	require.Equal(t, "33.598", historyPriceText(33.598304), "等比复权价 1 以上最多 3 位小数")
	require.Equal(t, "0.1025", historyPriceText(0.102512), "低于 1 时保留 4 位有效数字")
}
