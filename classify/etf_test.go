package classify

import (
	"errors"
	"testing"

	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/stretchr/testify/require"
)

func sampleSWDatasetForETF() *Dataset {
	d := &Dataset{
		Scheme:  SW2021,
		Version: "2021",
		Since:   SW2021Since,
		Industries: []Industry{
			{Code: "270000", Name: "电子", Level: 1},
			{Code: "270100", Name: "半导体", Level: 2, ParentCode: "270000"},
			{Code: "270101", Name: "数字芯片设计", Level: 3, ParentCode: "270100"},
			{Code: "270500", Name: "消费电子", Level: 2, ParentCode: "270000"},
			{Code: "270501", Name: "消费电子零部件", Level: 3, ParentCode: "270500"},
			{Code: "480000", Name: "银行", Level: 1},
			{Code: "480300", Name: "股份制银行Ⅱ", Level: 2, ParentCode: "480000"},
			{Code: "480301", Name: "股份制银行Ⅲ", Level: 3, ParentCode: "480300"},
			{Code: "490000", Name: "非银金融", Level: 1},
			{Code: "490100", Name: "证券Ⅱ", Level: 2, ParentCode: "490000"},
			{Code: "490101", Name: "证券Ⅲ", Level: 3, ParentCode: "490100"},
			{Code: "340000", Name: "食品饮料", Level: 1},
			{Code: "340500", Name: "白酒Ⅱ", Level: 2, ParentCode: "340000"},
			{Code: "340501", Name: "白酒Ⅲ", Level: 3, ParentCode: "340500"},
			{Code: "630000", Name: "电力设备", Level: 1},
			{Code: "630500", Name: "光伏设备", Level: 2, ParentCode: "630000"},
			{Code: "630501", Name: "光伏电池组件", Level: 3, ParentCode: "630500"},
			{Code: "730000", Name: "通信", Level: 1},
			{Code: "730200", Name: "通信设备", Level: 2, ParentCode: "730000"},
			{Code: "730201", Name: "通信网络设备", Level: 3, ParentCode: "730200"},
		},
		Memberships: []Membership{
			{Security: "688256", Code: "270101", StartDate: "2021-07-30"},
			{Security: "002371", Code: "270101", StartDate: "2021-07-30"},
			{Security: "002475", Code: "270501", StartDate: "2021-07-30"},
			{Security: "600036", Code: "480301", StartDate: "2021-07-30"},
			{Security: "600030", Code: "490101", StartDate: "2021-07-30"},
			{Security: "600519", Code: "340501", StartDate: "2021-07-30"},
			{Security: "300274", Code: "630501", StartDate: "2021-07-30"},
			// 历史调行业：300308 在 2025-01-01 前属于电子，之后改为通信。
			{Security: "300308", Code: "270101", StartDate: "2021-07-30", EndDate: "2025-01-01"},
			{Security: "300308", Code: "730201", StartDate: "2025-01-01"},
		},
	}
	d.reindex()
	return d
}

func TestIsETF(t *testing.T) {
	cases := []struct {
		name string
		in   ETFInput
		want bool
	}{
		{"宽基ETF", ETFInput{Code: "510300", Name: "沪深300ETF华泰柏瑞", FullName: "华泰柏瑞沪深300交易型开放式指数证券投资基金", Listed: true}, true},
		{"货币ETF即使ISEXCHG为false", ETFInput{Code: "511990", Name: "华宝添益ETF", FullName: "华宝现金添益交易型货币市场基金", Listed: false, MoneyMarket: true}, true},
		{"商品ETF", ETFInput{Code: "518880", Name: "黄金ETF华安", FullName: "华安易富黄金交易型开放式证券投资基金", Listed: true}, true},
		{"ETF联接基金不是ETF", ETFInput{Code: "012348", Name: "天弘恒生科技ETF联接A", FullName: "天弘恒生科技交易型开放式指数证券投资基金联接基金(QDII)", Listed: false}, false},
		{"LOF不是ETF", ETFInput{Code: "161725", Name: "招商中证白酒指数(LOF)A", FullName: "招商中证白酒指数证券投资基金(LOF)", Listed: false}, false},
		{"主动混合基金不是ETF", ETFInput{Code: "005827", Name: "易方达蓝筹精选混合A", FullName: "易方达蓝筹精选混合型证券投资基金", Listed: false}, false},
		{"普通货币基金不是ETF", ETFInput{Code: "000198", Name: "天弘余额宝货币", FullName: "天弘余额宝货币市场基金", Listed: false, MoneyMarket: true}, false},
		{"上证基金通519开放式基金不误判为ETF", ETFInput{Code: "519001", Name: "银华价值优选混合", FullName: "银华价值优选混合型证券投资基金", Listed: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, IsETF(tc.in))
		})
	}
}

func TestClassifyETFCategory(t *testing.T) {
	cases := []struct {
		name       string
		in         ETFInput
		wantCat    ETFCategory
		wantSource string
	}{
		// 规则判断：七大类别
		{"宽基-沪深300", ETFInput{Code: "510300", Type: "指数型-股票", Tracking: "沪深300指数", Name: "沪深300ETF华泰柏瑞"}, ETFCategoryBroad, "rule"},
		{"宽基-创业板", ETFInput{Code: "159915", Type: "指数型-股票", Tracking: "创业板指数(价格)", Name: "创业板ETF易方达"}, ETFCategoryBroad, "rule"},
		{"宽基-科创50", ETFInput{Code: "588000", Type: "指数型-股票", Tracking: "上证科创板50成份指数", Name: "科创50ETF华夏"}, ETFCategoryBroad, "rule"},
		{"宽基-中证A500", ETFInput{Code: "159338", Type: "指数型-股票", Tracking: "中证A500指数", Name: "中证A500ETF国泰"}, ETFCategoryBroad, "rule"},
		{"行业-半导体", ETFInput{Code: "512480", Type: "指数型-股票", Tracking: "中证全指半导体产品与设备指数", Name: "半导体ETF国联安"}, ETFCategoryIndustry, "rule"},
		{"行业-银行", ETFInput{Code: "512800", Type: "指数型-股票", Tracking: "中证银行指数", Name: "银行ETF华宝"}, ETFCategoryIndustry, "rule"},
		{"行业-券商", ETFInput{Code: "512000", Type: "指数型-股票", Tracking: "中证全指证券公司指数", Name: "券商ETF华宝"}, ETFCategoryIndustry, "rule"},
		{"行业-沪深300医药不误判宽基", ETFInput{Code: "512010", Type: "指数型-股票", Tracking: "沪深300医药卫生指数", Name: "医药ETF易方达"}, ETFCategoryIndustry, "rule"},
		{"行业-酒", ETFInput{Code: "512690", Type: "指数型-股票", Tracking: "中证酒指数", Name: "酒ETF鹏华"}, ETFCategoryIndustry, "rule"},
		{"行业-军工", ETFInput{Code: "512660", Type: "指数型-股票", Tracking: "中证军工指数", Name: "军工ETF国泰"}, ETFCategoryIndustry, "rule"},
		{"主题-人工智能", ETFInput{Code: "159819", Type: "指数型-股票", Tracking: "中证人工智能主题指数", Name: "人工智能ETF易方达"}, ETFCategoryTheme, "rule"},
		{"主题-5G通信主题", ETFInput{Code: "515050", Type: "指数型-股票", Tracking: "中证5G通信主题指数", Name: "通信ETF华夏"}, ETFCategoryTheme, "rule"},
		{"主题-新能源车非覆盖代码", ETFInput{Code: "515700", Type: "指数型-股票", Tracking: "中证新能源汽车产业指数", Name: "新能车ETF平安"}, ETFCategoryTheme, "rule"},
		{"主题-沪深300红利低波不误判宽基", ETFInput{Code: "515300", Type: "指数型-股票", Tracking: "沪深300红利低波动指数", Name: "红利低波300ETF"}, ETFCategoryTheme, "rule"},
		{"跨境-纳斯达克100", ETFInput{Code: "513100", Type: "指数型-海外股票", Tracking: "纳斯达克100指数", Name: "纳指ETF国泰"}, ETFCategoryCrossBorder, "rule"},
		{"跨境-中概互联", ETFInput{Code: "513050", Type: "指数型-海外股票", Tracking: "中证海外中国互联网50人民币指数", Name: "中概互联网ETF易方达"}, ETFCategoryCrossBorder, "rule"},
		{"跨境-港股通非海外类型", ETFInput{Code: "513999", Type: "指数型-股票", Tracking: "中证港股通科技指数", Name: "港股通科技ETF"}, ETFCategoryCrossBorder, "rule"},
		{"债券-国债", ETFInput{Code: "511010", Type: "指数型-固收", Tracking: "上证5年期国债指数", Name: "国债ETF国泰"}, ETFCategoryBond, "rule"},
		{"债券-可转债", ETFInput{Code: "511380", Type: "指数型-固收", Tracking: "中证可转债及可交换债券指数", Name: "可转债ETF博时"}, ETFCategoryBond, "rule"},
		{"商品-非覆盖黄金ETF", ETFInput{Code: "518850", Type: "指数型-其他", Tracking: "黄金9999", Name: "黄金ETF华夏"}, ETFCategoryCommodity, "rule"},
		{"商品-上海金ETF", ETFInput{Code: "518600", Type: "指数型-其他", Tracking: "上海金", Name: "金ETF广发", FullName: "广发上海金交易型开放式证券投资基金"}, ETFCategoryCommodity, "rule"},
		{"主题-标普中国A股红利低波不误判跨境", ETFInput{Code: "515450", Type: "指数型-股票", Tracking: "标普中国A股大盘红利低波50指数", Name: "红利低波50ETF南方"}, ETFCategoryTheme, "rule"},
		{"主题-标普A股红利不误判跨境", ETFInput{Code: "562060", Type: "指数型-股票", Tracking: "标普中国A股红利机会指数", Name: "标普A股红利ETF华宝"}, ETFCategoryTheme, "rule"},
		{"宽基-Tracking为空退回Benchmark含银行活期存款不误判银行", ETFInput{Code: "510300", Type: "指数型-股票", Tracking: "", Benchmark: "沪深300指数收益率×95%+银行活期存款利率(税后)×5%", Name: "沪深300ETF"}, ETFCategoryBroad, "rule"},
		{"宽基-Tracking与Name为空退回FullName含证券投资基金不误判证券", ETFInput{Code: "510300", Type: "指数型-股票", Tracking: "", Benchmark: "", Name: "", FullName: "华泰柏瑞沪深300交易型开放式指数证券投资基金"}, ETFCategoryBroad, "rule"},
		{"英文词含AI子串不误判AI主题", ETFInput{Code: "519100", Type: "指数型-股票", Tracking: "SHANGHAI 银行指数", Name: "测试银行ETF"}, ETFCategoryIndustry, "rule"},
		{"股票型黄金产业不误判商品", ETFInput{Code: "159562", Type: "指数型-股票", Tracking: "中证沪深港黄金产业股票指数", Name: "黄金股ETF"}, ETFCategoryCrossBorder, "rule"},
		{"A股黄金产业不误判商品", ETFInput{Code: "519888", Type: "指数型-股票", Tracking: "中证黄金产业股票指数", Name: "黄金股ETF测试"}, ETFCategoryIndustry, "rule"},
		{"货币-非覆盖货币ETF", ETFInput{Code: "511660", Type: "货币型-普通货币", MoneyMarket: true, Tracking: "该基金无跟踪标的", Name: "建信添益ETF"}, ETFCategoryMoney, "rule"},

		// 人工维护覆盖表优先
		{"覆盖表-华宝添益", ETFInput{Code: "OF511990", Type: "货币型-普通货币", Name: "华宝添益ETF"}, ETFCategoryMoney, "override"},
		{"覆盖表-有色期货ETF", ETFInput{Code: "159980", Type: "指数型-其他", Name: "有色ETF大成"}, ETFCategoryCommodity, "override"},
		{"覆盖表-香港证券ETF", ETFInput{Code: "513090", Type: "指数型-股票", Tracking: "中证香港证券投资主题港元指数"}, ETFCategoryCrossBorder, "override"},
		{"覆盖表-新能源车ETF", ETFInput{Code: "515030", Type: "指数型-股票", Tracking: "中证新能源汽车指数"}, ETFCategoryTheme, "override"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, src := ClassifyETFCategory(tc.in)
			require.Equal(t, tc.wantCat, got)
			require.Equal(t, tc.wantSource, src)
		})
	}
}

func TestCalcETFExposureCompleteAndPartial(t *testing.T) {
	sw := sampleSWDatasetForETF()

	// 1. 行业 ETF：单一行业占比 > 50%，即使仅披露前十大持仓（覆盖 45% 净值）也能正确归到主行业。
	exp := sw.CalcETFExposure([]ETFHolding{
		{Code: "688256", Name: "寒武纪", Weight: 25.0},
		{Code: "002371", Name: "北方华创", Weight: 15.0},
		{Code: "002475", Name: "立讯精密", Weight: 5.0},
		{Code: "688999", Name: "新股零权重", Weight: 0.0},
	}, "2026-09-30", ETFReportScopeTop10)
	require.NotNil(t, exp)
	require.Equal(t, ETFExposureHoldings, exp.Source)
	require.Equal(t, "2026-09-30", exp.ReportDate)
	require.Equal(t, ETFReportScopeTop10, exp.ReportScope)
	require.Equal(t, 45.0, exp.TotalWeight)
	require.Equal(t, 45.0, exp.CoveredWeight)
	require.Equal(t, 3, exp.HoldingCount)
	require.Equal(t, 3, exp.MatchedCount)
	require.Equal(t, 0, exp.UnmatchedCount)
	require.Equal(t, "电子", exp.PrimaryL1)
	require.Equal(t, "270000", exp.PrimaryL1Code)
	require.Equal(t, "半导体", exp.PrimaryL2)
	require.Equal(t, "270100", exp.PrimaryL2Code)
	require.Len(t, exp.Level1, 1)
	require.Equal(t, 100.0, exp.Level1[0].Weight)
	require.Equal(t, 45.0, exp.Level1[0].RawWeight)
	require.Len(t, exp.Level2, 2)
	require.Equal(t, "半导体", exp.Level2[0].Name)
	require.Equal(t, 88.89, exp.Level2[0].Weight)
	require.Equal(t, "消费电子", exp.Level2[1].Name)
	require.Equal(t, 11.11, exp.Level2[1].Weight)

	// 2. 边界值：最大权重恰好等于 50% 时标为“多行业”（要求严格 > 50%），并测试缺失行业股票的统计。
	expBoundary := sw.CalcETFExposure([]ETFHolding{
		{Code: "688256", Name: "寒武纪", Weight: 20.0},  // 电子
		{Code: "600036", Name: "招商银行", Weight: 20.0}, // 银行
		{Code: "999999", Name: "未知股票", Weight: 10.0}, // 查不到行业
	}, "2026-06-30", ETFReportScopeFull)
	require.NotNil(t, expBoundary)
	require.Equal(t, 50.0, expBoundary.TotalWeight)
	require.Equal(t, 40.0, expBoundary.CoveredWeight)
	require.Equal(t, 3, expBoundary.HoldingCount)
	require.Equal(t, 2, expBoundary.MatchedCount)
	require.Equal(t, 1, expBoundary.UnmatchedCount)
	require.Equal(t, 10.0, expBoundary.UnmatchedWeight)
	require.Equal(t, ETFMultiIndustry, expBoundary.PrimaryL1)
	require.Empty(t, expBoundary.PrimaryL1Code)
	require.Equal(t, ETFMultiIndustry, expBoundary.PrimaryL2)
	require.Contains(t, expBoundary.Note, "1 只持仓股票未查到行业")

	// 3. 按报告期日期查询行业归属，避免前视偏差：300308 在 2024-12-31 为电子，2026-06-30 为通信。
	exp2024 := sw.CalcETFExposure([]ETFHolding{{Code: "300308", Weight: 60.0}}, "2024-12-31", ETFReportScopeFull)
	require.NotNil(t, exp2024)
	require.Equal(t, "电子", exp2024.PrimaryL1)

	exp2026 := sw.CalcETFExposure([]ETFHolding{{Code: "300308", Weight: 60.0}}, "2026-06-30", ETFReportScopeFull)
	require.NotNil(t, exp2026)
	require.Equal(t, "通信", exp2026.PrimaryL1)

	// 4. 全部持仓都查不到行业时返回 nil。
	expNone := sw.CalcETFExposure([]ETFHolding{{Code: "999999", Weight: 50.0}}, "2026-06-30", ETFReportScopeFull)
	require.Nil(t, expNone)
}

func TestClassifyETFFallbackAndCrossBorder(t *testing.T) {
	sw := sampleSWDatasetForETF()

	// 1. 拿不到持仓（接口报错）→ 行业 ETF 退回指数推断，标明来源是指数推断。
	res := ClassifyETF(
		ETFInput{Code: "512480", Name: "半导体ETF国联安", Type: "指数型-股票", Tracking: "中证全指半导体产品与设备指数"},
		nil, sw, errors.New("timeout"), nil,
	)
	require.Equal(t, ETFCategoryIndustry, res.Category)
	require.NotNil(t, res.Exposure)
	require.Equal(t, ETFExposureIndexInferred, res.Exposure.Source)
	require.Equal(t, "中证全指半导体产品与设备指数", res.Exposure.InferredIndex)
	require.Equal(t, "电子", res.Exposure.PrimaryL1)
	require.Equal(t, "270000", res.Exposure.PrimaryL1Code)
	require.Equal(t, "半导体", res.Exposure.PrimaryL2)
	require.Equal(t, "270100", res.Exposure.PrimaryL2Code)
	require.Contains(t, res.Exposure.Note, "按跟踪指数推断")

	// 2. 新基金无持仓 → 宽基 ETF 退回指数推断为“多行业”。
	broadRes := ClassifyETF(
		ETFInput{Code: "510300", Name: "沪深300ETF", Type: "指数型-股票", Tracking: "沪深300指数"},
		nil, sw, nil, nil,
	)
	require.Equal(t, ETFCategoryBroad, broadRes.Category)
	require.NotNil(t, broadRes.Exposure)
	require.Equal(t, ETFExposureIndexInferred, broadRes.Exposure.Source)
	require.Equal(t, ETFMultiIndustry, broadRes.Exposure.PrimaryL1)

	// 3. 持仓全部查不到行业 → 退回指数推断（主题 ETF 推断为“多行业”，不误判为单一汽车行业）。
	themeRes := ClassifyETF(
		ETFInput{Code: "515030", Name: "新能源车ETF", Type: "指数型-股票", Tracking: "中证新能源汽车指数"},
		&eastmoney.FundHoldingsReport{
			Code:       "515030",
			ReportDate: "2026-06-30",
			Full:       true,
			Holdings:   []eastmoney.FundHolding{{Code: "999999", Name: "未知", Weight: 80.0}},
		},
		sw, nil, nil,
	)
	require.Equal(t, ETFCategoryTheme, themeRes.Category)
	require.NotNil(t, themeRes.Exposure)
	require.Equal(t, ETFExposureIndexInferred, themeRes.Exposure.Source)
	require.Equal(t, ETFMultiIndustry, themeRes.Exposure.PrimaryL1)
	require.Contains(t, themeRes.Exposure.Note, "持仓股票均未匹配到申万行业")

	// 4. 申万数据不可用（sw == nil）仍可按跟踪指数推断出行业名称。
	noSWRes := ClassifyETF(
		ETFInput{Code: "512000", Name: "券商ETF", Type: "指数型-股票", Tracking: "中证全指证券公司指数"},
		&eastmoney.FundHoldingsReport{
			Code:       "512000",
			ReportDate: "2026-06-30",
			Full:       true,
			Holdings:   []eastmoney.FundHolding{{Code: "600030", Name: "中信证券", Weight: 15.0}},
		},
		nil, nil, errors.New("network error"),
	)
	require.NotNil(t, noSWRes.Exposure)
	require.Equal(t, ETFExposureIndexInferred, noSWRes.Exposure.Source)
	require.Equal(t, "非银金融", noSWRes.Exposure.PrimaryL1)
	require.Equal(t, "证券Ⅱ", noSWRes.Exposure.PrimaryL2)
	require.Empty(t, noSWRes.Exposure.PrimaryL1Code)

	// 5. 跨境 ETF 只打标签，不计算 A 股行业暴露。
	cbRes := ClassifyETF(
		ETFInput{Code: "513100", Name: "纳指ETF国泰", Type: "指数型-海外股票", Tracking: "纳斯达克100指数"},
		nil, sw, nil, nil,
	)
	require.Equal(t, ETFCategoryCrossBorder, cbRes.Category)
	require.Nil(t, cbRes.Exposure)
	require.NotEmpty(t, cbRes.ExposureNote)

	// 6. 债券/商品/货币 ETF 只打标签，无行业暴露。
	bondRes := ClassifyETF(
		ETFInput{Code: "511010", Name: "国债ETF国泰", Type: "指数型-固收", Tracking: "上证5年期国债指数"},
		nil, sw, nil, nil,
	)
	require.Equal(t, ETFCategoryBond, bondRes.Category)
	require.Nil(t, bondRes.Exposure)
	require.Empty(t, bondRes.ExposureNote)
}

func TestInferETFExposureKeywordPrecedenceAndFallbacks(t *testing.T) {
	sw := sampleSWDatasetForETF()

	// 1. 消费电子不被跨行业主题词遮蔽，正确映射到 电子 / 消费电子。
	ce := InferETFExposure(ETFInput{Tracking: "中证消费电子主题指数"}, sw, "未获取到持仓明细")
	require.NotNil(t, ce)
	require.Equal(t, "电子", ce.PrimaryL1)
	require.Equal(t, "270000", ce.PrimaryL1Code)
	require.Equal(t, "消费电子", ce.PrimaryL2)
	require.Equal(t, "270500", ce.PrimaryL2Code)

	// 2. 电力设备不被“电力（公用事业）”遮蔽，正确映射到 电力设备。
	pe := InferETFExposure(ETFInput{Tracking: "中证全指电力设备指数"}, sw, "未获取到持仓明细")
	require.NotNil(t, pe)
	require.Equal(t, "电力设备", pe.PrimaryL1)
	require.Equal(t, "630000", pe.PrimaryL1Code)

	// 3. 电力（非电力设备）仍映射到 公用事业。
	util := InferETFExposure(ETFInput{Tracking: "中证全指电力公用事业指数"}, sw, "未获取到持仓明细")
	require.NotNil(t, util)
	require.Equal(t, "公用事业", util.PrimaryL1)

	// 4. 旅游酒店不被“酒（食品饮料）”遮蔽，正确映射到 社会服务。
	hotel := InferETFExposure(ETFInput{Tracking: "中证旅游酒店指数"}, sw, "未获取到持仓明细")
	require.NotNil(t, hotel)
	require.Equal(t, "社会服务", hotel.PrimaryL1)

	// 5. Tracking 为空退回 Benchmark（含 +银行活期存款利率）和 FullName（含 证券投资基金）时，宽基仍推断为 多行业。
	benchBroad := InferETFExposure(ETFInput{
		Benchmark: "沪深300指数收益率×95%+银行活期存款利率(税后)×5%",
	}, sw, "未获取到持仓明细")
	require.NotNil(t, benchBroad)
	require.Equal(t, ETFMultiIndustry, benchBroad.PrimaryL1)

	fullNameBroad := InferETFExposure(ETFInput{
		FullName: "华泰柏瑞沪深300交易型开放式指数证券投资基金",
	}, sw, "未获取到持仓明细")
	require.NotNil(t, fullNameBroad)
	require.Equal(t, ETFMultiIndustry, fullNameBroad.PrimaryL1)

	// 6. 含 AI 子串的英文词（如 SHANGHAI、RETAIL）不误触发 AI 跨行业主题。
	shBank := InferETFExposure(ETFInput{Tracking: "SHANGHAI 银行指数"}, sw, "未获取到持仓明细")
	require.NotNil(t, shBank)
	require.Equal(t, "银行", shBank.PrimaryL1)

	aiTheme := InferETFExposure(ETFInput{Tracking: "中证AI算力指数"}, sw, "未获取到持仓明细")
	require.NotNil(t, aiTheme)
	require.Equal(t, ETFMultiIndustry, aiTheme.PrimaryL1)
}
