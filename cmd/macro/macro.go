// Package macro 提供按经济体组织的宏观数据查询。
package macro

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/alwqx/sec/utils"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// NewMacroCLI 创建按经济体组织的宏观数据查询命令。
func NewMacroCLI() *cobra.Command {
	root := &cobra.Command{Use: "macro", Short: "查询宏观经济数据"}
	cn := &cobra.Command{Use: "cn", Short: "中国宏观经济数据"}
	for _, indicator := range []string{"cpi", "core-cpi", "ppi"} {
		name := indicator
		command := &cobra.Command{
			Use: name, Short: map[string]string{"cpi": "居民消费价格指数", "core-cpi": "核心居民消费价格指数（不包括食品和能源）", "ppi": "工业生产者出厂价格指数"}[name],
			Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error { return prices(cmd, name) },
		}
		addQueryFlags(command)
		addStandardJSONFlag(command, "按统一宏观序列格式输出JSON，官方相对指数和涨跌幅分开，保留缺口和原结果")
		cn.AddCommand(command)
	}
	cn.AddCommand(newPMICLI())
	cn.AddCommand(newNonManufacturingCLI())
	cn.AddCommand(newIndustrialCLI())
	cn.AddCommand(newVolumeCLI("rail-freight"), newVolumeCLI("power-generation"))
	cn.AddCommand(newElectricityConsumptionCLI())
	cn.AddCommand(newKeqiangCLI())
	cn.AddCommand(newRetailCLI())
	cn.AddCommand(newInvestmentCLI())
	cn.AddCommand(newPropertyCLI())
	cn.AddCommand(newEnterpriseCLI())
	cn.AddCommand(newUnemploymentCLI())
	cn.AddCommand(newFinancingCLI())
	cn.AddCommand(newLoansCLI())
	cn.AddCommand(newMoneySupplyCLI())
	cn.AddCommand(newReverseRepoCLI())
	cn.AddCommand(newCNReverseRepoHistoryCLI())
	cn.AddCommand(newLPRCLI())
	cn.AddCommand(newRRRCLI())
	cn.AddCommand(newTreasuryCLI())
	cn.AddCommand(newGDPCLI())
	cn.AddCommand(newHouseholdCLI())
	cn.AddCommand(newDepositsCLI())
	cn.AddCommand(newCNFiscalCLI())
	cn.AddCommand(newCNTradeCLI())
	cn.AddCommand(newCNServicesCLI())
	cn.AddCommand(newCNMarketCapGDPCLI())
	cn.AddCommand(newOverviewCLI("cn"))
	applyCategoryGroups(cn, "cn")
	root.AddCommand(cn)
	us := &cobra.Command{Use: "us", Short: "美国宏观经济数据"}
	us.AddCommand(newUSCPICLI("cpi"), newUSCPICLI("core-cpi"))
	us.AddCommand(newUSPCECLI("pce"), newUSPCECLI("core-pce"))
	us.AddCommand(newUSPayrollsCLI())
	us.AddCommand(newUSEarningsHoursCLI("earnings"), newUSEarningsHoursCLI("weekly-hours"))
	us.AddCommand(newUSLaborForceCLI("unemployment"), newUSLaborForceCLI("participation"))
	us.AddCommand(newUSClaimsCLI("initial-claims"), newUSClaimsCLI("continued-claims"))
	us.AddCommand(newUSRealPCECLI())
	us.AddCommand(newUSRealIncomeCLI())
	us.AddCommand(newUSProductionCLI("industrial-production"), newUSProductionCLI("capacity-utilization"))
	us.AddCommand(newUSEFFRCLI())
	us.AddCommand(newUSTargetRateCLI())
	us.AddCommand(newUSTreasuryCLI())
	us.AddCommand(newUSMoneyCLI())
	us.AddCommand(newUSGDPCLI())
	us.AddCommand(newUSTradeCLI(), newUSRealTradeCLI())
	us.AddCommand(newUSInvestmentCLI(), newUSEquipmentInvestmentCLI())
	us.AddCommand(newUSHousingCLI(), newUSHousePriceCLI())
	us.AddCommand(newUSCorporateProfitsCLI(), newUSBusinessInventoriesCLI(), newUSNewOrdersCLI())
	us.AddCommand(newUSBankCreditCLI(), newUSLendingStandardsCLI(), newUSDebtServiceCLI())
	us.AddCommand(newUSDebtCLI())
	us.AddCommand(newUSDebtCashCLI())
	us.AddCommand(newUSAuctionsCLI())
	us.AddCommand(newUSFiscalCLI())
	us.AddCommand(newUSMarketCapGDPCLI())
	us.AddCommand(newOverviewCLI("us"))
	applyCategoryGroups(us, "us")
	root.AddCommand(us)
	root.AddCommand(newCompareCLI())
	root.AddCommand(newCrossAssetCLI())
	return root
}

func prices(cmd *cobra.Command, indicator string) error {
	begin, end, err := queryMonths(cmd)
	if err != nil {
		return err
	}
	req := nbs.PriceRequest{Indicator: indicator, Begin: begin, End: end}
	if err := req.Validate(); err != nil {
		return err
	}
	client, err := queryClient(cmd)
	if err != nil {
		return err
	}
	items, err := client.Prices(cmd.Context(), req)
	if err != nil {
		return err
	}
	standard, _ := cmd.Flags().GetBool("standard-json")
	if standard {
		dataset, err := macrodata.CNPrices(items, indicator, begin, end)
		return writeDataset(cmd, dataset, err)
	}
	asJSON, _ := cmd.Flags().GetBool("json")
	if asJSON {
		if items == nil {
			items = []nbs.Observation{}
		}
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		return encoder.Encode(items)
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "所选月份暂无数据")
		return err
	}
	table := tablewriter.NewWriter(cmd.OutOrStdout())
	table.SetHeader([]string{"月份", "指标", "比较口径", "原始指数", "涨跌幅（%）", "说明"})
	table.SetBorder(false)
	for _, item := range items {
		index, change := "—", "—"
		if item.Index != nil {
			index = strconv.FormatFloat(*item.Index, 'f', 1, 64)
		}
		if item.Change != nil {
			change = strconv.FormatFloat(*item.Change, 'f', 1, 64)
		}
		label := map[string]string{"cpi": "CPI", "core-cpi": "核心 CPI", "ppi": "PPI"}[indicator]
		table.Append([]string{item.Period, label, item.Basis, index, change, item.Note})
	}
	table.Render()
	_, err = fmt.Fprintln(cmd.OutOrStdout(), "来源：国家统计局；涨跌幅 = 原始指数 − 100；未季调。空值显示为 —，缺少的月份不补值。")
	return err
}

// addStandardJSONFlag 注册统一导出参数，与原 --json 互斥；--summary 只能与 --standard-json 一起使用。
func addStandardJSONFlag(command *cobra.Command, usage string) {
	command.Flags().Bool("standard-json", false, usage)
	command.Flags().Bool("summary", false, "与 --standard-json 一起使用：附加各序列最新值、前值和近期变化（summary 块）")
	command.MarkFlagsMutuallyExclusive("json", "standard-json")
	command.PreRunE = func(cmd *cobra.Command, args []string) error {
		summary, _ := cmd.Flags().GetBool("summary")
		standard, _ := cmd.Flags().GetBool("standard-json")
		if summary && !standard {
			return fmt.Errorf("--summary 需要与 --standard-json 一起使用")
		}
		if summary {
			return widenSummaryBegin(cmd, time.Now().In(time.FixedZone("CST", 8*60*60)))
		}
		return nil
	}
}

// widenSummaryBegin 在请求摘要且未指定 --begin 时，把日度、周度指标的开始日期放宽到能覆盖近三月／近13周窗口；
// 命令自身默认只取约一个月（日度）或 12 周（周度），不够计算近期变化。用户显式给出 --begin 时不改动。
// CLI、Export（MCP、Desktop）都经过这里，行为一致。
func widenSummaryBegin(cmd *cobra.Command, now time.Time) error {
	flag := cmd.Flags().Lookup("begin")
	if flag == nil || flag.Changed || cmd.Parent() == nil {
		return nil
	}
	end, _ := cmd.Flags().GetString("end")
	begin, ok := summaryBegin(cmd.Parent().Name(), cmd.Name(), end, now)
	if !ok {
		return nil
	}
	return cmd.Flags().Set("begin", begin)
}

// summaryBegin 返回请求摘要且未指定开始日期时应使用的开始日期；ok 为 false 表示保持命令默认窗口。
// end 为空时以 now 为参照；end 格式错误时不放宽，交给命令或服务层报错。
func summaryBegin(region, command, end string, now time.Time) (string, bool) {
	index := slices.IndexFunc(indicators, func(item Indicator) bool { return item.Region == region && item.Command == command })
	if index < 0 || indicators[index].Period != "date" {
		return "", false
	}
	policy, _ := macrodata.CatalogStalenessPolicy(region, command)
	if policy.Frequency != "daily" && policy.Frequency != "weekly" {
		return "", false
	}
	ref := now
	if end != "" {
		t, err := time.Parse("20060102", end)
		if err != nil {
			return "", false
		}
		ref = t
	}
	begin := summaryDateBegin(indicators[index], ref)
	if begin > ref.Format("20060102") {
		return "", false
	}
	return begin, true
}

// summaryDateBegin 是日度、周度指标覆盖近期窗口所需的开始日期：往前 130 天（约三个月加 10 天回溯与发布滞后，
// 或 13 周加滞后），不早于 EarliestBegin，也不超过中债单次 364 天的上限。
func summaryDateBegin(indicator Indicator, ref time.Time) string {
	begin := ref.AddDate(0, 0, -130).Format("20060102")
	if begin < indicator.EarliestBegin {
		begin = indicator.EarliestBegin
	}
	return begin
}

// writeDataset 输出适配结果；适配失败时不写入任何内容。--summary 时附加 summary 块。
func writeDataset(cmd *cobra.Command, dataset *macrodata.Dataset, err error) error {
	if err != nil {
		return err
	}
	if summary, _ := cmd.Flags().GetBool("summary"); summary {
		dataset.WithSummary()
	}
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	return encoder.Encode(dataset)
}

func addQueryFlags(command *cobra.Command) {
	command.Flags().StringP("begin", "b", "", "开始月份 YYYYMM，默认截至月份前 11 个月")
	command.Flags().StringP("end", "e", "", "截至月份 YYYYMM，默认上个月")
	command.Flags().Bool("json", false, "输出含指标数值和来源的 JSON")
	command.Flags().Bool("refresh", false, "重新采集并更新缓存")
	command.Flags().Bool("no-cache", false, "不读写磁盘缓存")
	command.Flags().BoolP("debug", "D", false, "显示调试日志")
}

func queryMonths(cmd *cobra.Command) (string, string, error) {
	begin, _ := cmd.Flags().GetString("begin")
	end, _ := cmd.Flags().GetString("end")
	if end == "" {
		end = time.Now().AddDate(0, 0, -time.Now().Day()).Format("200601")
	}
	if begin == "" {
		date, err := time.Parse("200601", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至月份: %s", end)
		}
		begin = date.AddDate(0, -11, 0).Format("200601")
	}
	return begin, end, nil
}

func queryClient(cmd *cobra.Command) (*nbs.Client, error) {
	noCache, _ := cmd.Flags().GetBool("no-cache")
	cacheDir := ""
	if !noCache {
		var err error
		cacheDir, err = utils.SecDir("cache", "nbs")
		if err != nil {
			return nil, err
		}
	}
	client := nbs.NewClient(cacheDir)
	client.Refresh, _ = cmd.Flags().GetBool("refresh")
	return client, nil
}
