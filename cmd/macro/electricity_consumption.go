package macro

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/utils"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newElectricityConsumptionCLI() *cobra.Command {
	command := &cobra.Command{
		Use:   "electricity-consumption",
		Short: "全社会用电量：当月、同比、累计、累计同比及可选分产业与城乡居民拆分（国家能源局，克强指数分项）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			begin, end, err := electricityMonths(cmd, time.Now())
			if err != nil {
				return err
			}
			sectors, _ := cmd.Flags().GetBool("sectors")
			req := &nea.ElectricityRequest{Begin: begin, End: end, Sectors: sectors}
			if err := req.Validate(); err != nil {
				return err
			}
			cache := ""
			noCache, _ := cmd.Flags().GetBool("no-cache")
			if !noCache {
				cache, err = utils.SecDir("cache", "nea")
				if err != nil {
					return err
				}
			}
			client := nea.NewClient(cache)
			client.Refresh, _ = cmd.Flags().GetBool("refresh")
			result, err := client.ElectricityConsumption(cmd.Context(), req)
			if err != nil {
				return err
			}
			if standard, _ := cmd.Flags().GetBool("standard-json"); standard {
				dataset, err := macrodata.ElectricityConsumption(result)
				return writeDataset(cmd, dataset, err)
			}
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				encoder := json.NewEncoder(cmd.OutOrStdout())
				encoder.SetIndent("", "  ")
				return encoder.Encode(result)
			}
			return printElectricityConsumption(cmd.OutOrStdout(), result)
		},
	}
	addQueryFlags(command)
	addStandardJSONFlag(command, "按统一宏观序列格式输出JSON，区分单月与累计所属期，1—2月合并期与全年累计不拆分")
	command.Flags().Bool("sectors", false, "同时输出第一、第二、第三产业及城乡居民生活分项用电量与同比")
	command.Flags().Lookup("begin").Usage = fmt.Sprintf("开始月份 YYYYMM，最早%s；默认截至月份前11个月", nea.EarliestMonth)
	return command
}

func electricityMonths(cmd *cobra.Command, now time.Time) (string, string, error) {
	begin, _ := cmd.Flags().GetString("begin")
	end, _ := cmd.Flags().GetString("end")
	if end == "" {
		now = now.In(time.FixedZone("CST", 8*3600))
		end = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0).Format("200601")
	}
	if begin == "" {
		date, err := time.Parse("200601", end)
		if err != nil {
			return "", "", fmt.Errorf("无效截至月份: %s", end)
		}
		begin = date.AddDate(0, -11, 0).Format("200601")
		if begin < nea.EarliestMonth {
			begin = nea.EarliestMonth
		}
	}
	return begin, end, nil
}

func printElectricityConsumption(out io.Writer, result *nea.ElectricityResult) error {
	if result == nil || len(result.Observations) == 0 {
		_, err := fmt.Fprintln(out, "所选月份暂无全社会用电量数据")
		return err
	}
	format := func(n *float64) string {
		if n == nil {
			return "—"
		}
		return strconv.FormatFloat(*n, 'f', -1, 64)
	}
	table := tablewriter.NewWriter(out)
	table.SetBorder(false)
	table.SetHeader([]string{"月份", "当月（亿千瓦时）", "同比（%）", "累计（亿千瓦时）", "累计同比（%）", "累计所属期", "说明"})
	for _, item := range result.Observations {
		table.Append([]string{item.Period, format(item.Value), format(item.YoY), format(item.YTDValue), format(item.YTDGrowth), item.YTDPeriod, item.Note})
	}
	table.Render()

	if result.Sectors {
		hasSectors := false
		for _, item := range result.Observations {
			if len(item.MonthlySectors) > 0 || len(item.YTDSectors) > 0 {
				hasSectors = true
				break
			}
		}
		if !hasSectors {
			if _, err := fmt.Fprintln(out, "\n所选月份暂无分产业与城乡居民生活用电量数据。"); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintln(out, "\n分产业与城乡居民生活用电量（亿千瓦时 / 同比 %）："); err != nil {
				return err
			}
			secTable := tablewriter.NewWriter(out)
			secTable.SetBorder(false)
			secTable.SetHeader([]string{"月份", "分项", "当月", "当月同比（%）", "累计", "累计同比（%）"})
			order := []struct{ key, name string }{
				{"primary", "第一产业"},
				{"secondary", "第二产业"},
				{"tertiary", "第三产业"},
				{"residential", "城乡居民生活"},
			}
			for _, item := range result.Observations {
				if len(item.MonthlySectors) == 0 && len(item.YTDSectors) == 0 {
					continue
				}
				mMap := map[string]nea.SectorMetric{}
				for _, m := range item.MonthlySectors {
					mMap[m.Key] = m
				}
				yMap := map[string]nea.SectorMetric{}
				for _, y := range item.YTDSectors {
					yMap[y.Key] = y
				}
				for _, spec := range order {
					m, y := mMap[spec.key], yMap[spec.key]
					secTable.Append([]string{item.Period, spec.name, format(m.Value), format(m.YoY), format(y.Value), format(y.YoY)})
				}
			}
			secTable.Render()
		}
	}

	_, err := fmt.Fprintln(out, "来源：国家能源局；全社会用电量（全口径），未季调，区别于规模以上工业发电量。1月不单独发布，2月部分年份仅发布1—2月累计，12月仅公布全年累计，均不拆分、不插值。空值为 —。")
	return err
}
