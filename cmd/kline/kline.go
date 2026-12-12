package kline

import (
	"fmt"
	"log/slog"
	"sync"

	"strconv"
	"strings"

	"github.com/alwqx/sec/cmd/internal/fq"
	"github.com/alwqx/sec/hkstock"
	"github.com/alwqx/sec/indicator"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/render"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/spf13/cobra"
)

func NewKLineCLI() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "kline",
		Aliases:       []string{"kl"},
		Short:         "Print candlestick chart of specific security",
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		Args: cobra.ExactArgs(1),
		RunE: KLineHandler,
	}
	rootCmd.Flags().StringP("begin", "b", "", "Begin date 20260101")
	rootCmd.Flags().StringP("end", "e", "", "End date 20260131")
	rootCmd.Flags().String("freq", "day", "K-line frequency: day, week, month")
	rootCmd.Flags().Bool("json", false, "Output K-line data as JSON instead of a chart")
	rootCmd.Flags().StringP("fq", "f", "", history.FQUsage)
	rootCmd.Flags().IntP("height", "H", 20, "Chart height in rows")
	rootCmd.Flags().IntP("width", "W", 0, "Chart width in columns (0 = auto-detect terminal width)")
	rootCmd.Flags().Bool("half-block", false, "Use thicker half-block candle bodies (█/▀/▄)")
	rootCmd.Flags().Bool("paging", false, "Fixed candle spacing showing the latest candles that fit")
	rootCmd.Flags().Bool("no-volume", false, "Hide volume subgraph")
	// Indicator overlays
	rootCmd.Flags().String("ma", "", "MA periods, comma-separated (e.g. 5,20,60)")
	rootCmd.Flags().String("boll", "", "Bollinger Bands: period,k (e.g. 20,2.0)")
	rootCmd.MarkFlagsMutuallyExclusive("json", "ma")
	rootCmd.MarkFlagsMutuallyExclusive("json", "boll")

	return rootCmd
}

// KLineHandler is the handler for sec kline command.
func KLineHandler(cmd *cobra.Command, args []string) error {
	key := args[0]
	// 复权方式写错时先报错，不用等联网查询。
	fqText, _ := cmd.Flags().GetString("fq")
	fqt, err := history.ParseFQ(fqText)
	if err != nil {
		return err
	}
	secs, err := sina.Resolve(cmd.Context(), key)
	if err != nil {
		return fmt.Errorf("搜索证券失败: %w", err)
	}
	if len(secs) == 0 {
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return fmt.Errorf("未找到证券: %s", key)
		}
		slog.Info("search no sec", "code", key)
		return nil
	}

	sec := secs[0]
	slog.Debug("KLineHandler", "excode", sec.ExCode, "code", sec.Code, "exchange", sec.ExChange)
	market, err := history.Market(sec)
	if err != nil {
		return err
	}
	req := &eastmoney.GetQuoteHistoryReq{Code: sec.Code, MarketCode: market, FQT: fqt}

	beginStr, _ := cmd.Flags().GetString("begin")
	endStr, _ := cmd.Flags().GetString("end")
	freqText, _ := cmd.Flags().GetString("freq")
	req.Freq, err = eastmoney.ParseFreq(freqText)
	if err != nil {
		return err
	}
	// 默认区间按周期放大，根数大致相同。
	req.Begin, req.End, err = utils.ParseBeginEnd(beginStr, endStr, 90*req.Freq.BarDays(), eastmoney.TimeYYMMDD, eastmoney.TimeYYMMDD)
	if err != nil {
		return err
	}

	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		result, err := history.Get(cmd.Context(), req)
		if err != nil {
			return fq.Explain(err, req.FQT, sec.ExCode, sec.Name)
		}
		if result.Note != "" {
			fmt.Fprintln(cmd.ErrOrStderr(), result.Note)
		}
		return utils.PrintJSON(cmd.OutOrStdout(), history.NewOutput(sec.ExCode, sec.Name, req, result, result.Quotes))
	}

	if strings.HasPrefix(sec.ExCode, "$") {
		return usKline(cmd, sec, req)
	}

	var (
		result     *history.Result
		profile    *sina.CorpProfile
		err1, err2 error
		wg         sync.WaitGroup
	)
	wg.Add(2)

	opts := new(types.InfoOptions)
	opts.Code = sec.Code
	opts.ExCode = sec.ExCode
	go func() {
		defer wg.Done()
		if types.IsHCode(sec.ExCode) {
			profile, err1 = hkstock.Profile(cmd.Context(), sec.ExCode)
		} else {
			profile, err1 = sina.Profile(cmd.Context(), opts)
		}
	}()
	go func() {
		defer wg.Done()
		result, err2 = history.Get(cmd.Context(), req)
	}()
	wg.Wait()

	// 先报行情错误：等比复权做不了时的提示比公司资料的错误更有用。
	if err2 != nil {
		slog.Error("failed GetQuoteHistory", "code", req.Code, "error", err2)
		return fq.Explain(err2, req.FQT, sec.ExCode, sec.Name)
	}

	if err1 != nil {
		slog.Error("failed sina.Profile", "code", sec.Code, "error", err1)
		return err1
	}
	quotes := result.Quotes
	if result.Note != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), result.Note)
	}
	if len(quotes) == 0 {
		slog.Info("no quote data", "code", req.Code)
		return nil
	}

	// 打印基本信息
	fmt.Fprintf(cmd.OutOrStdout(), "证券代码\t%s\n公司名称\t%s\n主营业务\t%s\n发行价格\t%s\n当前价格\t%s\n市净率PB\t%s\n市盈率TTM\t%s\n总市值  \t%s\n流通市值\t%s\n",
		sec.ExCode, profile.Name, profile.MainBusiness,
		utils.HumanRatio(profile.ListingPrice), profile.PriceText(), utils.HumanRatio(profile.PB), utils.HumanRatio(profile.PeTTM),
		utils.HumanNum(profile.MarketCap), utils.HumanNum(profile.TradedMarketCap))

	return drawChart(cmd, sec, req, quotes)
}

// drawChart 画蜡烛图，A 股、港股和美股共用。
func drawChart(cmd *cobra.Command, sec *sina.BasicSecurity, req *eastmoney.GetQuoteHistoryReq, quotes []*eastmoney.Quote) error {
	// 渲染蜡烛图
	noVolume, _ := cmd.Flags().GetBool("no-volume")
	paging, _ := cmd.Flags().GetBool("paging")
	halfBlock, _ := cmd.Flags().GetBool("half-block")
	height, _ := cmd.Flags().GetInt("height")
	if height <= 0 {
		return fmt.Errorf("invalid height %d: must be > 0", height)
	}
	width, _ := cmd.Flags().GetInt("width")
	if width < 0 {
		return fmt.Errorf("invalid width %d: must be >= 0", width)
	}

	cfg := render.CandlestickConfig{
		Title:     fmt.Sprintf("%sK · %s", req.Freq.Label(), fqLabel(req.FQT)),
		Width:     width,
		Height:    height,
		Volume:    !noVolume,
		Paging:    paging,
		HalfBlock: halfBlock,
	}

	// Compute indicator overlays
	if maStr, _ := cmd.Flags().GetString("ma"); maStr != "" {
		for _, s := range strings.Split(maStr, ",") {
			token := strings.TrimSpace(s)
			period, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil || period <= 0 {
				return fmt.Errorf("invalid --ma value %q: expected positive integer", token)
			}
			ma := computeMAOverlay(quotes, period)
			cfg.Overlays = append(cfg.Overlays, render.OverlayLine{
				Values: ma,
				Start:  period - 1,
				Color:  maColor(period),
				Label:  fmt.Sprintf("MA%d", period),
			})
		}
	}

	if bollStr, _ := cmd.Flags().GetString("boll"); bollStr != "" {
		parts := strings.Split(bollStr, ",")
		if len(parts) < 2 {
			return fmt.Errorf("invalid --boll value %q: expected period,k", bollStr)
		}

		periodStr := strings.TrimSpace(parts[0])
		kStr := strings.TrimSpace(parts[1])
		period, err := strconv.Atoi(strings.TrimSpace(periodStr))
		if err != nil {
			return err
		}
		if period <= 0 {
			return fmt.Errorf("invalid --boll period %q: expected positive integer", periodStr)
		}

		k, err := strconv.ParseFloat(strings.TrimSpace(kStr), 64)
		if err != nil {
			return err
		}
		if k <= 0 {
			return fmt.Errorf("invalid --boll k %q: expected positive number", kStr)
		}

		mid, upper, lower := computeBollOverlay(quotes, period, k)
		start := period - 1
		cfg.Overlays = append(cfg.Overlays,
			render.OverlayLine{Values: mid, Start: start, Color: render.AnsiYellow, Label: fmt.Sprintf("MID%d", period), Style: '─'},
			render.OverlayLine{Values: upper, Start: start, Color: render.AnsiCyan, Label: fmt.Sprintf("UP%.1f", k), Style: '·'},
			render.OverlayLine{Values: lower, Start: start, Color: render.AnsiCyan, Label: fmt.Sprintf("LO%.1f", k), Style: '·'},
		)
	}

	fmt.Fprintln(cmd.OutOrStdout())
	candles := toCandles(quotes)
	return render.Render(cmd.OutOrStdout(), candles, cfg)
}

func fqLabel(fqt eastmoney.FuQuanType) string {
	switch fqt {
	case eastmoney.QuoteFQTFront:
		return "前复权"
	case eastmoney.QuoteFQTPost:
		return "后复权"
	case eastmoney.QuoteFQTRatio:
		return "等比前复权"
	default:
		return "不复权"
	}
}

// usKline 画美股 K 线。新浪没有美股的公司资料页，标题用新浪美股行情；行情失败时只提示，不影响画图。
func usKline(cmd *cobra.Command, sec *sina.BasicSecurity, req *eastmoney.GetQuoteHistoryReq) error {
	var (
		result   *history.Result
		quote    *sina.USQuote
		err      error
		quoteErr error
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		quote, quoteErr = sina.QueryUSQuote(cmd.Context(), sec.ExCode)
	}()
	go func() {
		defer wg.Done()
		result, err = history.Get(cmd.Context(), req)
	}()
	wg.Wait()
	if err != nil {
		return fq.Explain(err, req.FQT, sec.ExCode, sec.Name)
	}
	if result.Note != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), result.Note)
	}
	if len(result.Quotes) == 0 {
		slog.Info("no quote data", "code", req.Code)
		return nil
	}
	out := cmd.OutOrStdout()
	if quoteErr != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "行情获取失败：%v\n", quoteErr)
		fmt.Fprintf(out, "证券代码\t%s\n公司名称\t%s\n", sec.ExCode, sec.Name)
	} else {
		pe := "-"
		if quote.PE != nil {
			pe = fmt.Sprintf("%.2f", *quote.PE)
		}
		capText := "-"
		if quote.MarketCap != nil {
			capText = utils.HumanNum(*quote.MarketCap) + "美元"
		}
		fmt.Fprintf(out, "证券代码\t%s\n公司名称\t%s\n当前价格\t%.2f 美元（%+.2f%%）\n市盈率TTM\t%s\n总市值  \t%s\n", sec.ExCode, quote.Name, quote.Price, quote.ChangeRate, pe, capText)
	}
	return drawChart(cmd, sec, req, result.Quotes)

}

// toCandles converts eastmoney Quote slice to render Candle slice.
func toCandles(quotes []*eastmoney.Quote) []render.Candle {
	candles := make([]render.Candle, 0, len(quotes))
	for _, q := range quotes {
		candles = append(candles, render.Candle{
			Date:   q.Date,
			Open:   q.Open,
			Close:  q.Close,
			High:   q.High,
			Low:    q.Low,
			Volume: q.Volume,
		})
	}
	return candles
}

// closes extracts closing prices from quotes.
func closes(quotes []*eastmoney.Quote) []float64 {
	values := make([]float64, len(quotes))
	for i, quote := range quotes {
		values[i] = quote.Close
	}
	return values
}

// computeMAOverlay returns the SMA values for the given period, aligned with quotes.
// Values before the period is complete are set to 0 (not drawn).
func computeMAOverlay(quotes []*eastmoney.Quote, period int) []float64 {
	return indicator.SMA(closes(quotes), period)
}

// computeBollOverlay returns mid, upper, lower Bollinger Band values.
func computeBollOverlay(quotes []*eastmoney.Quote, period int, k float64) (mid, upper, lower []float64) {
	return indicator.Bollinger(closes(quotes), period, k)
}

// maColor returns a color for the MA line based on period.
func maColor(period int) string {
	switch {
	case period <= 5:
		return render.AnsiWhite
	case period <= 10:
		return render.AnsiYellow
	case period <= 30:
		return render.AnsiCyan
	default:
		return render.AnsiBlue
	}
}
