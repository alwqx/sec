package macro

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/marketcapgdp"
	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/fred"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// marketCapGDPNow 便于测试固定日期。
var marketCapGDPNow = time.Now

const marketCapGDPLong = `股票总市值 / 名义 GDP（常称“巴菲特指标”，出自 2001 年《财富》杂志文章）。只输出确定性计算的事实和口径，不给估值结论或买卖建议。`

func newCNMarketCapGDPCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*marketcapgdp.Result]{
		use: "market-cap-gdp", short: "沪深股票总市值 / 名义GDP（月度）", long: marketCapGDPLong + `

中国按月计算：分子是上交所、深交所月末股票市价总值之和（北交所暂不计入）；分母是截至该月末已公布的
最近四个季度现价 GDP 之和，季度 GDP 视为在季后第一个月 25 日公布，之前的月份仍用上一个窗口，避免前视偏差。
首次查询需逐月请求交易所官网，已结束月份长期缓存。`,
		standardUsage: "按统一宏观序列格式输出JSON：总市值、四季GDP分母和比值三条序列，分母季度保留在inputs",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*marketcapgdp.Result], error) {
			common.Now = marketCapGDPNow()
			return macroservice.CNMarketCapGDP(cmd.Context(), common)
		},
		print: printTo(printMarketCapGDP),
	})
	command.Flags().Lookup("begin").Usage = "开始月份 YYYYMM，默认截至月份前 11 个月；最早 " + cnexchange.EarliestMonth
	command.Flags().Lookup("end").Usage = "截至月份 YYYYMM，默认北京时间上一个已结束的月份"
	return command
}

func newUSMarketCapGDPCLI() *cobra.Command {
	command := newIndicatorCLI(indicatorCommand[*marketcapgdp.Result]{
		use: "market-cap-gdp", short: "美国非金融企业股票市值 / 名义GDP（季度）", long: marketCapGDPLong + `

美国按季度计算：分子是美联储 Z.1 金融账户的非金融企业公司股票市值（NCBEILQ027S，季末），分母是同一季度及之前
三个季度名义 GDP 季调折年率的均值（BEA，经 FRED）。分子不含金融企业，含非上市股权，不等于交易所上市公司总市值。
两者在 FRED 中都没有逐期公布日期，公布日标记为未知。`,
		standardUsage: "按统一宏观序列格式输出JSON：股票市值、四季GDP均值和比值三条序列，分母季度保留在inputs",
		fetch: func(cmd *cobra.Command, common macroservice.Common) (*macroservice.Result[*marketcapgdp.Result], error) {
			common.Now = marketCapGDPNow()
			return macroservice.USMarketCapGDP(cmd.Context(), common)
		},
		print: printTo(printMarketCapGDP),
	})
	command.Flags().Lookup("begin").Usage = "开始季度 YYYYQ1至YYYYQ4，默认截至季度前7个季度；最早 " + fred.EquityGDPEarliest
	command.Flags().Lookup("end").Usage = "截至季度 YYYYQ1至YYYYQ4，默认UTC上一个已结束季度"
	return command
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
