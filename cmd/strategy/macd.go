package strategy

import (
	"fmt"
	"math"

	"github.com/alwqx/sec/indicator"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/spf13/cobra"
)

// ComputeMACD calculates the MACD indicator:
//
//	MACD = EMA(fast) - EMA(slow)
//	Signal = EMA(MACD, signalPeriod)
//	Histogram = MACD - Signal
//
// A buy signal fires when MACD crosses above Signal; sell when below.
func ComputeMACD(quotes []*eastmoney.Quote, fast, slow, signal int) (headers []string, data [][]string, signals []Signal) {
	if len(quotes) < max(fast, slow)+signal {
		return nil, nil, nil
	}

	prices, dates := strategyPrices(quotes)
	macdLine, signalLine, histogram := indicator.MACD(prices, fast, slow, signal)
	signals, labels := toSignals(quotes, prices, indicator.MACDSignals(macdLine, signalLine, indicator.MACDStart(fast, slow, signal)), "☍ 金叉买入", "☍ 死叉卖出")

	headers = []string{"日期", "收盘", "MACD", "信号线", "柱", "信号"}
	data = make([][]string, len(prices))
	for i := range prices {
		data[i] = []string{dates[i], priceText(prices[i]), fv2(macdLine[i], prices[i]), fv2(signalLine[i], prices[i]), fv2(histogram[i], prices[i]), labels[i]}
	}
	return headers, data, signals
}

// fv2 显示 MACD、信号线和柱，小数位跟着当天价格：价格低于 1 时保留 4 位（等比复权后老股票早期的价格），否则 2 位。
func fv2(v, price float64) string {
	if v == 0 {
		return "-"
	}
	if math.Abs(price) < 1 {
		return fmt.Sprintf("%.4f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func NewMACDCLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "macd",
		Short:         "MACD indicator strategy",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ExactArgs(1),
		RunE:          runMACD,
	}
	cmd.Flags().IntP("fast", "f", 12, "Fast EMA period")
	cmd.Flags().IntP("slow", "s", 26, "Slow EMA period")
	cmd.Flags().IntP("signal", "g", 9, "Signal line period")
	return cmd
}

func runMACD(cmd *cobra.Command, args []string) error {
	fast, _ := cmd.Flags().GetInt("fast")
	slow, _ := cmd.Flags().GetInt("slow")
	signal, _ := cmd.Flags().GetInt("signal")
	if err := checkPeriods(map[string]int{"fast": fast, "slow": slow, "signal": signal}); err != nil {
		return err
	}

	a, err := fetchOHLCV(cmd, args[0], max(fast, slow)+signal)
	if err != nil {
		return err
	}
	quotes := a.quotes

	headers, data, signals := ComputeMACD(quotes, fast, slow, signal)
	if headers == nil {
		if wantJSON(cmd) {
			return fmt.Errorf("数据不足（需要至少 %d 根 K 线）", max(fast, slow)+signal)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "数据不足（需要至少 %d 根 K 线）\n", max(fast, slow)+signal)
		return nil
	}

	prices, _ := strategyPrices(quotes)
	line, signalLine, histogram := indicator.MACD(prices, fast, slow, signal)
	start := indicator.MACDStart(fast, slow, signal)
	return a.finish(cmd, "macd", map[string]any{"fast": fast, "slow": slow, "signal": signal}, fmt.Sprintf("MACD(%d,%d,%d)", fast, slow, signal), headers, data, signals, []jsonSeries{
		{"macd", line, max(fast, slow) - 1},
		{"signal", signalLine, start},
		{"histogram", histogram, start},
	})
}
