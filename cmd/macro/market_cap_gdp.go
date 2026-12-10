package macro

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/alwqx/sec/marketcapgdp"
	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/utils"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// marketCapGDPNow 便于测试固定日期。
var marketCapGDPNow = time.Now

// newCNMarketCapGDPClients 按 --no-cache、--refresh 创建交易所与国家统计局客户端。
func newCNMarketCapGDPClients(cmd *cobra.Command) (*cnexchange.Client, *nbs.Client, error) {
	noCache, _ := cmd.Flags().GetBool("no-cache")
	refresh, _ := cmd.Flags().GetBool("refresh")
	exchangeDir := ""
	if !noCache {
		var err error
		if exchangeDir, err = utils.SecDir("cache", "cnexchange"); err != nil {
			return nil, nil, err
		}
	}
	exchange := cnexchange.NewClient(exchangeDir)
	exchange.Refresh = refresh
	stats, err := queryClient(cmd)
	if err != nil {
		return nil, nil, err
	}
	return exchange, stats, nil
}

// newUSMarketCapGDPClient 按 --no-cache、--refresh 创建 FRED 客户端。
func newUSMarketCapGDPClient(cmd *cobra.Command) (*fred.Client, error) {
	noCache, _ := cmd.Flags().GetBool("no-cache")
	cacheDir := ""
	if !noCache {
		var err error
		if cacheDir, err = utils.SecDir("cache", "fred"); err != nil {
			return nil, err
		}
	}
	client := fred.NewClient(cacheDir)
	client.Refresh, _ = cmd.Flags().GetBool("refresh")
	return client, nil
}

const marketCapGDPLong = `股票总市值 / 名义 GDP（常称“巴菲特指标”，出自 2001 年《财富》杂志文章）。只输出确定性计算的事实和口径，不给估值结论或买卖建议。`

func newCNMarketCapGDPCLI() *cobra.Command {
	command := &cobra.Command{Use: "market-cap-gdp", Short: "沪深股票总市值 / 名义GDP（月度）", Long: marketCapGDPLong + `

中国按月计算：分子是上交所、深交所月末股票市价总值之和（北交所暂不计入）；分母是截至该月末已公布的
最近四个季度现价 GDP 之和，季度 GDP 视为在季后第一个月 25 日公布，之前的月份仍用上一个窗口，避免前视偏差。
首次查询需逐月请求交易所官网，已结束月份长期缓存。`, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		begin, end, err := marketCapGDPMonths(cmd, marketCapGDPNow())
		if err != nil {
			return err
		}
		exchange, stats, err := newCNMarketCapGDPClients(cmd)
		if err != nil {
			return err
		}
		caps, err := exchange.MarketCap(cmd.Context(), &cnexchange.MarketCapRequest{Begin: begin, End: end})
		if err != nil {
			return err
		}
		gdpBegin, gdpEnd, err := marketcapgdp.CNGDPQuarterRange(begin, end)
		if err != nil {
			return err
		}
		gdp, err := stats.NominalGDP(cmd.Context(), &nbs.GDPRequest{Begin: gdpBegin, End: gdpEnd})
		if err != nil {
			return err
		}
		result, err := marketcapgdp.CN(caps, gdp)
		if err != nil {
			return err
		}
		return writeMarketCapGDP(cmd, result)
	}}
	addQueryFlags(command)
	addStandardJSONFlag(command, "按统一宏观序列格式输出JSON：总市值、四季GDP分母和比值三条序列，分母季度保留在inputs")
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前 11 个月；最早 " + cnexchange.EarliestMonth
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认北京时间上一个已结束的月份"
	return command
}

func newUSMarketCapGDPCLI() *cobra.Command {
	command := &cobra.Command{Use: "market-cap-gdp", Short: "美国非金融企业股票市值 / 名义GDP（季度）", Long: marketCapGDPLong + `

美国按季度计算：分子是美联储 Z.1 金融账户的非金融企业公司股票市值（NCBEILQ027S，季末），分母是同一季度及之前
三个季度名义 GDP 季调折年率的均值（BEA，经 FRED）。分子不含金融企业，含非上市股权，不等于交易所上市公司总市值。
两者在 FRED 中都没有逐期公布日期，公布日标记为未知。`, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		begin, end, err := marketCapGDPQuarters(cmd, marketCapGDPNow())
		if err != nil {
			return err
		}
		client, err := newUSMarketCapGDPClient(cmd)
		if err != nil {
			return err
		}
		data, err := client.EquityGDP(cmd.Context())
		if err != nil {
			return err
		}
		result, err := marketcapgdp.US(data, begin, end)
		if err != nil {
			return err
		}
		return writeMarketCapGDP(cmd, result)
	}}
	addQueryFlags(command)
	addStandardJSONFlag(command, "按统一宏观序列格式输出JSON：股票市值、四季GDP均值和比值三条序列，分母季度保留在inputs")
	command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7个季度；最早 " + fred.EquityGDPEarliest
	command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认UTC上一个已结束季度"
	return command
}

func marketCapGDPMonths(cmd *cobra.Command, now time.Time) (string, string, error) {
	begin, _ := cmd.Flags().GetString("begin")
	end, _ := cmd.Flags().GetString("end")
	if end == "" {
		end = cnexchange.LastCompletedMonth(now)
	}
	if begin == "" {
		date, err := time.Parse("200601", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至月份: %s", end)
		}
		begin = date.AddDate(0, -11, 0).Format("200601")
		if begin < cnexchange.EarliestMonth {
			begin = cnexchange.EarliestMonth
		}
	}
	if err := (&cnexchange.MarketCapRequest{Begin: begin, End: end}).Validate(now); err != nil {
		return "", "", err
	}
	return begin, end, nil
}

func marketCapGDPQuarters(cmd *cobra.Command, now time.Time) (string, string, error) {
	begin, _ := cmd.Flags().GetString("begin")
	end, _ := cmd.Flags().GetString("end")
	now = now.UTC()
	last := now.Year()*4 + (int(now.Month())-1)/3 - 1
	lastPeriod := fmt.Sprintf("%04dQ%d", last/4, last%4+1)
	if end == "" {
		end = lastPeriod
	}
	if !quarterPattern.MatchString(end) {
		return "", "", fmt.Errorf("无效季度 %q，请使用YYYYQ1至YYYYQ4", end)
	}
	if begin == "" {
		year, _ := strconv.Atoi(end[:4])
		q := year*4 + int(end[5]-'1') - 7
		begin = fmt.Sprintf("%04dQ%d", q/4, q%4+1)
		if begin < fred.EquityGDPEarliest {
			begin = fred.EquityGDPEarliest
		}
	}
	switch {
	case !quarterPattern.MatchString(begin):
		return "", "", fmt.Errorf("无效季度 %q，请使用YYYYQ1至YYYYQ4", begin)
	case begin > end:
		return "", "", fmt.Errorf("开始季度不能晚于截至季度")
	case begin < fred.EquityGDPEarliest:
		return "", "", fmt.Errorf("最早可查询 %s（名义GDP自1947Q1起，需满四个季度）", fred.EquityGDPEarliest)
	case end > lastPeriod:
		return "", "", fmt.Errorf("截至季度 %s 尚未结束，最晚可查询 %s", end, lastPeriod)
	}
	return begin, end, nil
}

func writeMarketCapGDP(cmd *cobra.Command, result *marketcapgdp.Result) error {
	if standard, _ := cmd.Flags().GetBool("standard-json"); standard {
		dataset, err := macrodata.MarketCapGDP(result)
		return writeDataset(cmd, dataset, err)
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	return printMarketCapGDP(cmd.OutOrStdout(), result)
}

func printMarketCapGDP(out io.Writer, result *marketcapgdp.Result) error {
	format := func(v *float64, digits int) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatFloat(*v, 'f', digits, 64)
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetAutoWrapText(false)
	capHeader, gdpHeader, period := "总市值（亿元）", "近四季GDP合计（亿元）", "月份"
	if result.Region == "US" {
		capHeader, gdpHeader, period = "非金融企业股票市值（十亿美元）", "近四季GDP均值（十亿美元，折年）", "季度"
	}
	table.SetHeader([]string{period, "市值日期", capHeader, "GDP窗口", gdpHeader, "总市值/GDP（%）", "说明"})
	for _, item := range result.Observations {
		table.Append([]string{item.Period, item.MarketCap.Date, format(item.MarketCap.Value, 2), item.GDP.Begin + "—" + item.GDP.End, format(item.GDP.Value, 1), format(item.Ratio, 2), item.Note})
	}
	table.Render()
	_, err := fmt.Fprintf(out, "分子：%s。\n分母：%s。\n对齐：%s。\n%s空值为 —。\n", result.Numerator, result.Denominator, result.Alignment, result.Note)
	return err
}
