package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/cmd/industry"
	"github.com/alwqx/sec/fund"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestPrintFundInfo(t *testing.T) {
	nav, change, week := 1.4164, 1.11, 3.9
	var out bytes.Buffer
	printFundInfo(&out, &fund.Info{ExCode: "OF005827", Name: "易方达蓝筹精选混合", NAV: &nav, DayChange: &change, NAVDate: "2026-11-05",
		NetAssetsNote: "189.33亿元（截止至：2026年09月30日）", Returns: &eastmoney.FundReturns{Week: &week}})
	text := out.String()
	require.Contains(t, text, "单位净值\t1.4164")
	require.Contains(t, text, "日涨幅\t+1.11%")
	require.Contains(t, text, "累计净值\t-", "没有的值显示 -")
	require.Contains(t, text, "阶段收益\t近1周 +3.90%")
	require.Contains(t, text, "净资产\t189.33亿元")
	require.NotContains(t, text, "ETF类型")

	yield10k, yield7d := 0.2211, 0.798
	out.Reset()
	printFundInfo(&out, &fund.Info{ExCode: "OF000198", MoneyMarket: true, Yield10K: &yield10k, Yield7D: &yield7d})
	text = out.String()
	require.Contains(t, text, "万份收益\t0.2211 元")
	require.Contains(t, text, "七日年化\t0.798%")
	require.NotContains(t, text, "单位净值")
	require.NotContains(t, text, "阶段收益", "没有收益率时不显示")
}

func TestPrintFundInfoETF(t *testing.T) {
	var out bytes.Buffer
	printFundInfo(&out, &fund.Info{
		ExCode: "OF512480", Name: "半导体ETF国联安", Type: "指数型-股票", Tracking: "中证全指半导体产品与设备指数",
		ETF: &classify.ETFClassification{
			Category:       classify.ETFCategoryIndustry,
			CategoryLabel:  "行业",
			CategorySource: "rule",
			Exposure: &classify.ETFIndustryExposure{
				Scheme:        classify.SW2021,
				Source:        classify.ETFExposureHoldings,
				ReportDate:    "2026-06-30",
				ReportScope:   classify.ETFReportScopeFull,
				TotalWeight:   99.30,
				CoveredWeight: 99.30,
				PrimaryL1:     "电子",
				PrimaryL2:     "半导体",
				Level1: []classify.IndustryExposure{
					{Code: "270000", Name: "电子", Weight: 98.3, RawWeight: 97.61},
					{Code: "650000", Name: "国防军工", Weight: 1.2, RawWeight: 1.19},
					{Code: "710000", Name: "计算机", Weight: 0.5, RawWeight: 0.50},
				},
				Level2: []classify.IndustryExposure{
					{Code: "270100", Name: "半导体", Weight: 97.6, RawWeight: 96.92},
					{Code: "650400", Name: "军工电子Ⅱ", Weight: 1.2, RawWeight: 1.19},
				},
			},
		},
	})
	text := out.String()
	require.Contains(t, text, "ETF类型\t行业")
	require.Contains(t, text, "主行业\t电子 / 半导体（持仓加权，2026-06-30 全部持仓，覆盖权重 99.30%）")
	require.Contains(t, text, "申万一级暴露\t电子 98.3%  国防军工 1.2%  计算机 0.5%")
	require.Contains(t, text, "申万二级暴露\t半导体 97.6%  军工电子Ⅱ 1.2%")

	// 兜底：指数推断
	out.Reset()
	printFundInfo(&out, &fund.Info{
		ExCode: "OF512480", Name: "半导体ETF国联安",
		ETF: &classify.ETFClassification{
			Category:      classify.ETFCategoryIndustry,
			CategoryLabel: "行业",
			Exposure: &classify.ETFIndustryExposure{
				Source:        classify.ETFExposureIndexInferred,
				InferredIndex: "中证全指半导体产品与设备指数",
				PrimaryL1:     "电子",
				PrimaryL2:     "半导体",
			},
		},
	})
	require.Contains(t, out.String(), "主行业\t电子 / 半导体（指数推断：中证全指半导体产品与设备指数）")
	require.NotContains(t, out.String(), "申万一级暴露")

	// 跨境 ETF 只打标签并说明不计算 A 股行业暴露
	out.Reset()
	printFundInfo(&out, &fund.Info{
		ExCode: "OF513100", Name: "纳指ETF国泰",
		ETF: &classify.ETFClassification{
			Category:      classify.ETFCategoryCrossBorder,
			CategoryLabel: "跨境",
			ExposureNote:  "跨境 ETF 暂不计算 A 股行业暴露",
		},
	})
	require.Contains(t, out.String(), "ETF类型\t跨境")
	require.Contains(t, out.String(), "行业暴露\t跨境 ETF 暂不计算 A 股行业暴露")

	// 跨境 ETF 的 GICS 一级暴露
	out.Reset()
	printFundInfo(&out, &fund.Info{
		ExCode: "OF513100", Name: "纳指ETF国泰",
		ETF: &classify.ETFClassification{
			Category:      classify.ETFCategoryCrossBorder,
			CategoryLabel: "跨境",
			Exposure: &classify.ETFIndustryExposure{
				Scheme: classify.GICS, Source: classify.ETFExposureHoldings, ReportDate: "2026-06-30", ReportScope: classify.ETFReportScopeFull,
				TotalWeight: 99.5, CoveredWeight: 97.2, UnmatchedCount: 2, PrimaryL1: "信息技术",
				Level1: []classify.IndustryExposure{{Code: "45", Name: "信息技术", Weight: 62.1}, {Code: "25", Name: "可选消费", Weight: 15.3}},
				Note:   "2 只持仓股票未查到行业（占净值 2.30%）",
			},
		},
	})
	require.Contains(t, out.String(), "主行业\t信息技术（持仓加权，2026-06-30 全部持仓，覆盖权重 97.20%/披露 99.50%，2 只未匹配）")
	require.Contains(t, out.String(), "GICS一级暴露\t信息技术 62.1%  可选消费 15.3%")
	require.Contains(t, out.String(), "暴露说明\t2 只持仓股票未查到行业")
	require.NotContains(t, out.String(), "申万一级暴露")
}

func TestFundInfoHandlerETFJSON(t *testing.T) {
	defer gock.Off()

	origStore := industry.NewStore
	origHoldings := industry.FetchFundHoldings
	defer func() {
		industry.NewStore = origStore
		industry.FetchFundHoldings = origHoldings
	}()

	tmpDir := t.TempDir()
	industry.NewStore = func(refresh bool) (*classify.Store, error) {
		return &classify.Store{
			Dir: tmpDir,
			Now: func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) },
			FetchSW: func(context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
				return []swsresearch.Industry{
						{Code: "270000", L1: "电子"},
						{Code: "270100", L1: "电子", L2: "半导体"},
						{Code: "270101", L1: "电子", L2: "半导体", L3: "数字芯片设计"},
					}, []swsresearch.Assignment{
						{
							Code:    "270101",
							Stock:   "688256",
							Start:   time.Date(2021, 7, 30, 0, 0, 0, 0, time.UTC),
							Updated: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC),
						},
					}, nil
			},
		}, nil
	}
	industry.FetchFundHoldings = func(_ context.Context, code string) (*eastmoney.FundHoldingsReport, error) {
		if code == "512480" {
			return &eastmoney.FundHoldingsReport{
				Code:       "512480",
				ReportDate: "2026-06-30",
				Full:       true,
				Holdings:   []eastmoney.FundHolding{{Code: "688256", Name: "寒武纪", Weight: 80.0}},
			}, nil
		}
		return nil, errors.New("upstream error")
	}

	gock.New("https://fundmobapi.eastmoney.com").
		Get("/FundMNewApi/FundMNBasicInformation").
		MatchParam("FCODE", "512480").
		Reply(200).BodyString(`{"Datas":{"SHORTNAME":"半导体ETF国联安","FTYPE":"指数型-股票","DWJZ":"1.2345","LJJZ":"1.2345","RZDF":"1.20","FSRQ":"2026-12-08","ISEXCHG":"1"},"Success":true}`)
	gock.New("https://fundf10.eastmoney.com").
		Get("/jbgk_512480.html").
		Reply(200).BodyString(`<html><body><table class="info"><tr><th>基金全称</th><td>国联安中证全指半导体产品与设备交易型开放式指数证券投资基金</td><th>基金管理人</th><td>国联安基金</td><th>跟踪标的</th><td>中证全指半导体产品与设备指数</td></tr></table></body></html>`)

	var out, errBuf bytes.Buffer
	c := &cobra.Command{}
	c.SetOut(&out)
	c.SetErr(&errBuf)
	c.SetContext(context.Background())

	require.NoError(t, fundInfoHandler(c, "OF512480", true, false))

	var got fund.Info
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.NotNil(t, got.ETF)
	require.Equal(t, classify.ETFCategoryIndustry, got.ETF.Category)
	require.Equal(t, "行业", got.ETF.CategoryLabel)
	require.NotNil(t, got.ETF.Exposure)
	require.Equal(t, classify.ETFExposureHoldings, got.ETF.Exposure.Source)
	require.Equal(t, "2026-06-30", got.ETF.Exposure.ReportDate)
	require.Equal(t, 80.0, got.ETF.Exposure.CoveredWeight)
	require.Equal(t, "电子", got.ETF.Exposure.PrimaryL1)
	require.Equal(t, "半导体", got.ETF.Exposure.PrimaryL2)
	require.True(t, gock.IsDone())

	// 持仓获取失败时退回跟踪指数推断，JSON 中仍输出 etf.exposure 且 source 为 index_inferred。
	gock.New("https://fundmobapi.eastmoney.com").
		Get("/FundMNewApi/FundMNBasicInformation").
		MatchParam("FCODE", "159995").
		Reply(200).BodyString(`{"Datas":{"SHORTNAME":"芯片ETF华夏","FTYPE":"指数型-股票","DWJZ":"1.0000","LJJZ":"1.0000","RZDF":"0.10","FSRQ":"2026-12-08","ISEXCHG":"1"},"Success":true}`)
	gock.New("https://fundf10.eastmoney.com").
		Get("/jbgk_159995.html").
		Reply(200).BodyString(`<html><body><table class="info"><tr><th>基金全称</th><td>华夏国证半导体芯片交易型开放式指数证券投资基金</td><th>基金管理人</th><td>华夏基金</td><th>跟踪标的</th><td>国证半导体芯片指数</td></tr></table></body></html>`)

	out.Reset()
	require.NoError(t, fundInfoHandler(c, "OF159995", true, false))
	var inferred fund.Info
	require.NoError(t, json.Unmarshal(out.Bytes(), &inferred))
	require.NotNil(t, inferred.ETF)
	require.Equal(t, classify.ETFCategoryIndustry, inferred.ETF.Category)
	require.NotNil(t, inferred.ETF.Exposure)
	require.Equal(t, classify.ETFExposureIndexInferred, inferred.ETF.Exposure.Source)
	require.Equal(t, "电子", inferred.ETF.Exposure.PrimaryL1)
	require.Equal(t, "270000", inferred.ETF.Exposure.PrimaryL1Code)
	require.Equal(t, "半导体", inferred.ETF.Exposure.PrimaryL2)
	require.True(t, gock.IsDone())
}
