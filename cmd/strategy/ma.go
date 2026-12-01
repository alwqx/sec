package strategy

import (
	"fmt"
	"math"

	"github.com/alwqx/sec/indicator"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/spf13/cobra"
)

// ComputeMA calculates fast and slow moving averages from closing prices.
// A buy signal is generated when fast MA crosses above slow MA (golden cross).
// A sell signal is generated when fast MA crosses below slow MA (dead cross).
func ComputeMA(quotes []*eastmoney.Quote, fastPeriod, slowPeriod int) (headers []string, data [][]string, signals []Signal) {
	if len(quotes) < max(fastPeriod, slowPeriod) {
		return nil, nil, nil
	}

	prices, dates := strategyPrices(quotes)
	fastMA := indicator.SMA(prices, fastPeriod)
	slowMA := indicator.SMA(prices, slowPeriod)
	signals, labels := toSignals(quotes, prices, indicator.MASignals(fastMA, slowMA, max(fastPeriod, slowPeriod)-1), "☍ 金叉买入", "☍ 死叉卖出")

	headers = []string{"日期", "收盘", fmt.Sprintf("MA%d", fastPeriod), fmt.Sprintf("MA%d", slowPeriod), "信号"}
	data = make([][]string, len(prices))
	for i := range prices {
		data[i] = []string{dates[i], priceText(prices[i]), fv(fastMA[i]), fv(slowMA[i]), labels[i]}
	}
	return headers, data, signals
}

func fv(v float64) string {
	if v == 0 {
		return "-"
	}
	return priceText(v)
}

// priceText 显示价格：一般保留 2 位小数；低于 1 时保留 4 位，等比复权后老股票早期的价格可能只有几毛钱。
func priceText(v float64) string {
	if math.Abs(v) < 1 {
		return fmt.Sprintf("%.4f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func NewMACLI() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "ma",
		Short:         "Dual Moving Average crossover strategy",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ExactArgs(1),
		RunE:          runMA,
	}
	cmd.Flags().IntP("fast", "f", 5, "Fast MA period")
	cmd.Flags().IntP("slow", "s", 20, "Slow MA period")
	return cmd
}

func runMA(cmd *cobra.Command, args []string) error {
	fast, _ := cmd.Flags().GetInt("fast")
	slow, _ := cmd.Flags().GetInt("slow")
	if err := checkPeriods(map[string]int{"fast": fast, "slow": slow}); err != nil {
		return err
	}

	a, err := fetchOHLCV(cmd, args[0], max(fast, slow))
	if err != nil {
		return err
	}
	quotes := a.quotes

	headers, data, signals := ComputeMA(quotes, fast, slow)
	if headers == nil {
		if wantJSON(cmd) {
			return fmt.Errorf("数据不足（需要至少 %d 根 K 线）", max(fast, slow))
		}
		fmt.Fprintf(cmd.OutOrStdout(), "数据不足（需要至少 %d 根 K 线）\n", max(fast, slow))
		return nil
	}

	prices, _ := strategyPrices(quotes)
	return a.finish(cmd, "ma", map[string]any{"fast": fast, "slow": slow}, fmt.Sprintf("双均线(%d,%d)", fast, slow), headers, data, signals, []jsonSeries{
		{"ma_fast", indicator.SMA(prices, fast), fast - 1},
		{"ma_slow", indicator.SMA(prices, slow), slow - 1},
	})
}
