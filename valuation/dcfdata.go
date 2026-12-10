package valuation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/provider/chinabond"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/utils"
)

// DCF 取数函数，测试时替换。
var (
	getAShareCashFlows = fetchAShareCashFlows
	getTreasury10Y     = fetchTreasury10Y
)

// treasuryLookback 是查找最近一个有 10 年期收益率的交易日时往前看的天数，覆盖长假。
const treasuryLookback = 20

// treasuryTimeout 是读取当前 10 年期国债收益率的超时时间，避免上游慢响应拖慢整体估值或耗尽外层超时预算。
var treasuryTimeout = 8 * time.Second

// Treasury10Y 的市场。
const (
	marketCN = "CN"
	marketUS = "US"
)

// fetchAShareCashFlows 读取最近 3 个年报的利润表和现金流量表（东方财富 F10），按年份降序。kind 是报表格式。
func fetchAShareCashFlows(ctx context.Context, exCode string, kind eastmoney.CompanyType) ([]CashFlowYear, error) {
	dates, err := eastmoney.StatementDates(ctx, exCode, kind, true)
	if err != nil {
		return nil, err
	}
	dates = dates[:min(dcfAverageYears, len(dates))]
	if len(dates) == 0 {
		return nil, nil
	}
	income, err := eastmoney.GetStatements(ctx, exCode, kind, eastmoney.StatementIncome, false, dates)
	if err != nil {
		return nil, err
	}
	cash, err := eastmoney.GetStatements(ctx, exCode, kind, eastmoney.StatementCash, false, dates)
	if err != nil {
		return nil, err
	}
	return aShareCashFlows(dates, income, cash), nil
}

// aShareCashFlows 从 F10 报表整理各年科目。折旧摊销 = 固定资产折旧（含油气资产折耗、生产性生物资产折旧）+ 无形资产摊销 + 长期待摊费用摊销，
// 不含使用权资产折旧（租赁付款列在筹资活动，加回会高估现金）；固定资产折旧缺失时整项视为缺失，其余两项缺失按 0。
func aShareCashFlows(dates []string, income, cash map[string]map[string]any) []CashFlowYear {
	sorted := append([]string{}, dates...)
	sort.Sort(sort.Reverse(sort.StringSlice(sorted)))
	years := []CashFlowYear{}
	for _, date := range sorted {
		in, cf := income[date], cash[date]
		if in == nil && cf == nil {
			continue
		}
		year := CashFlowYear{Year: date[:4], NetProfit: eastmoney.RowNumber(in, "PARENT_NETPROFIT")}
		if cf != nil {
			year.OCF = eastmoney.RowNumber(cf, "NETCASH_OPERATE")
			year.Capex = eastmoney.RowNumber(cf, "CONSTRUCT_LONG_ASSET")
			depr := eastmoney.RowNumber(cf, "FA_IR_DEPR")
			if depr == nil {
				depr = eastmoney.RowNumber(cf, "OILGAS_BIOLOGY_DEPR")
			}
			if depr != nil {
				total := *depr
				for _, key := range []string{"IA_AMORTIZE", "LPE_AMORTIZE"} {
					if v := eastmoney.RowNumber(cf, key); v != nil {
						total += *v
					}
				}
				year.DA = &total
			}
		}
		years = append(years, year)
	}
	return years
}

// loadAShareCashFlows 读取 A 股年报现金流，失败时只写入说明，不影响其他估值。
func loadAShareCashFlows(ctx context.Context, exCode string, kind eastmoney.CompanyType) DCFInputs {
	var years []CashFlowYear
	err := utils.Recover(ctx, "valuation.getAShareCashFlows", func() error {
		var err error
		years, err = getAShareCashFlows(ctx, exCode, kind)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "获取年报现金流量表失败", "code", exCode, "error", err)
		return DCFInputs{CashFlowsNote: "年报现金流量表获取失败"}
	}
	if len(years) == 0 {
		return DCFInputs{CashFlowsNote: "没有年报现金流量表"}
	}
	return DCFInputs{CashFlows: years}
}

// loadTreasury 读取 10 年期国债收益率，失败或超时时只写入说明，DCF 回退为固定折现率，不影响其他估值。
func loadTreasury(ctx context.Context, market string, in *DCFInputs) {
	tctx, cancel := context.WithTimeout(ctx, treasuryTimeout)
	defer cancel()
	var yield *TreasuryYield
	err := utils.Recover(tctx, "valuation.getTreasury10Y", func() error {
		var err error
		yield, err = getTreasury10Y(tctx, market, time.Now())
		return err
	})
	if err != nil || yield == nil {
		slog.WarnContext(ctx, "获取 10 年期国债收益率失败", "market", market, "error", err)
		in.TreasuryNote = "10 年期国债收益率获取失败"
		return
	}
	in.Treasury = yield
}

// fetchTreasury10Y 返回 now 之前最近一个交易日的 10 年期国债收益率：A 股用中债国债收益率曲线，美股用美国财政部收益率曲线。
func fetchTreasury10Y(ctx context.Context, market string, now time.Time) (*TreasuryYield, error) {
	switch market {
	case marketCN:
		beijing := now.In(time.FixedZone("CST", 8*3600))
		cacheDir, err := utils.SecDir("cache", "chinabond")
		if err != nil {
			cacheDir = ""
		}
		resp, err := chinabond.NewClient(cacheDir).GetChinaBond(ctx, &chinabond.GetChinaBondReq{
			Start: beijing.AddDate(0, 0, -treasuryLookback).Format(time.DateOnly), End: beijing.Format(time.DateOnly),
		})
		if err != nil {
			return nil, err
		}
		return latestChinaBond10Y(resp.HeList)
	case marketUS:
		cacheDir, err := utils.SecDir("cache", "bond")
		if err != nil {
			cacheDir = ""
		}
		resp, err := bond.QueryBond(ctx, &bond.QueryBondReq{
			Start: now.AddDate(0, 0, -treasuryLookback).Format(utils.LayoutYYMMDD), End: now.Format(utils.LayoutYYMMDD), CacheDir: cacheDir,
		})
		if err != nil {
			return nil, err
		}
		return latestUS10Y(resp.Data)
	}
	return nil, fmt.Errorf("不支持的市场 %s", market)
}

// latestChinaBond10Y 取日期最新、10 年期有数值的一行。
func latestChinaBond10Y(items []*chinabond.ChinaBondItem) (*TreasuryYield, error) {
	var best *TreasuryYield
	for _, item := range items {
		if item == nil {
			continue
		}
		rate, err := strconv.ParseFloat(strings.TrimSpace(item.TenYear), 64)
		if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) {
			continue
		}
		if best == nil || item.Date > best.Date {
			best = &TreasuryYield{Rate: rate, Date: item.Date, Source: "中债国债收益率曲线"}
		}
	}
	if best == nil {
		return nil, errors.New("近期没有中债 10 年期国债收益率")
	}
	return best, nil
}

// latestUS10Y 取日期最新、10 年期有数值的一天。
func latestUS10Y(items []*bond.BondYieldItem) (*TreasuryYield, error) {
	var best *TreasuryYield
	for _, item := range items {
		if item == nil || item.MissingTenors["10y"] || math.IsNaN(item.BC10Year) || math.IsInf(item.BC10Year, 0) {
			continue
		}
		if best == nil || item.Date > best.Date {
			best = &TreasuryYield{Rate: item.BC10Year, Date: item.Date, Source: "美国财政部国债收益率曲线"}
		}
	}
	if best == nil {
		return nil, errors.New("近期没有美国 10 年期国债收益率")
	}
	return best, nil
}
