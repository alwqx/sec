package quality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/provider/csindex"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/stretchr/testify/require"
)

func peerMetricByKey(t *testing.T, p *Peers, key string) PeerMetric {
	t.Helper()
	for _, m := range p.Metrics {
		if m.Key == key {
			return m
		}
	}
	t.Fatalf("未找到同行指标 %s", key)
	return PeerMetric{}
}

func makePeerYear(year string, roe, gm, nm float64, ctp *float64) PeerYear {
	return PeerYear{
		Year:         year,
		End:          year + "-12-31",
		Disclosed:    fmt.Sprintf("%d-04-10", yearNumber(year)+1),
		ROE:          ptr(roe),
		GrossMargin:  ptr(gm),
		NetMargin:    ptr(nm),
		CashToProfit: ctp,
	}
}

func TestComputePeersPercentilesAndMissingData(t *testing.T) {
	// 7 家同行业公司：
	// - 5 家盈利（含本公司 SH600001），1 家亏损（负 ROE、负净利率参与比较，现金含量为 nil），1 家缺当年年报。
	companies := []PeerCompany{
		{Code: "SH600001", Name: "本公司", Self: true, Years: []PeerYear{makePeerYear("2025", 30, 80, 40, ptr(1.2))}},
		{Code: "SH600002", Name: "同行二", Years: []PeerYear{makePeerYear("2025", 20, 60, 25, ptr(1.0))}},
		{Code: "SH600003", Name: "同行三", Years: []PeerYear{makePeerYear("2025", 20, 55, 22, ptr(0.9))}},
		{Code: "SH600004", Name: "同行四", Years: []PeerYear{makePeerYear("2025", 15, 50, 18, ptr(0.8))}},
		{Code: "SH600005", Name: "同行五", Years: []PeerYear{makePeerYear("2025", 10, 45, 12, ptr(1.1))}},
		{Code: "SH600006", Name: "亏损同行", Years: []PeerYear{makePeerYear("2025", -12, 30, -15, nil)}},
		{Code: "SH600007", Name: "缺数同行", Years: []PeerYear{makePeerYear("2024", 18, 48, 16, ptr(1.0))}},
	}
	p := ComputePeers(PeerInput{
		Scheme:       "sw2021",
		SchemeLabel:  "申万2021二级",
		IndustryCode: "340500",
		Industry:     "食品饮料 > 白酒Ⅱ",
		Date:         "2026-06-01",
		Year:         "2025",
		Companies:    companies,
	})
	require.Equal(t, "2025", p.Year)
	require.Equal(t, 7, p.Total)
	require.Equal(t, 6, p.Available)
	require.Equal(t, 1, p.MissingData)

	// 明细按 ROE 降序排列，缺数据的排在最后且保留原因说明。
	require.Equal(t, "SH600001", p.Items[0].Code)
	require.Equal(t, "SH600007", p.Items[6].Code)
	require.Contains(t, p.Items[6].Note, "缺少 2025 财年年报数据")

	// ROE 有效样本 6 家：[-12, 10, 15, 20, 20, 30]，中位数 (15+20)/2 = 17.5，本公司 30 排第 1，中位秩 (5 + 0.5)/6 = 91.67%。
	roe := peerMetricByKey(t, p, "roe")
	require.False(t, roe.Short)
	require.Equal(t, 6, roe.Samples)
	require.Equal(t, 1, roe.Excluded)
	require.InDelta(t, 17.5, *roe.Median, 1e-9)
	require.Equal(t, 1, *roe.Rank)
	require.InDelta(t, 5.5/6*100, *roe.Percentile, 1e-9)

	// 现金含量排除亏损同行和缺数同行，有效样本 5 家：[0.8, 0.9, 1.0, 1.1, 1.2]，中位数 1.0，本公司 1.2 排第 1，中位秩 (4 + 0.5)/5 = 90%。
	ctp := peerMetricByKey(t, p, "cash_to_profit")
	require.False(t, ctp.Short)
	require.Equal(t, 5, ctp.Samples)
	require.Equal(t, 2, ctp.Excluded)
	require.InDelta(t, 1.0, *ctp.Median, 1e-9)
	require.Equal(t, 1, *ctp.Rank)
	require.InDelta(t, 90.0, *ctp.Percentile, 1e-9)

	// 并列排名检验：同行二改为 30，本公司与同行三均为 20（并列第 2、3），从高到低排名为 2，中位秩为 (3 + 2/2)/6 = 66.67%。
	companies[0].Years[0].ROE = ptr(20)
	companies[1].Years[0].ROE = ptr(30)
	tied := ComputePeers(PeerInput{Scheme: "sw2021", SchemeLabel: "申万2021二级", IndustryCode: "340500", Industry: "食品饮料 > 白酒Ⅱ", Date: "2026-06-01", Year: "2025", Companies: companies})
	tiedROE := peerMetricByKey(t, tied, "roe")
	require.Equal(t, 2, *tiedROE.Rank)
	require.InDelta(t, 4.0/6*100, *tiedROE.Percentile, 1e-9)
}

func TestComputePeersShortSamplesAndSelfMissingMetric(t *testing.T) {
	// 只有 4 家有效样本（少于 5 家）：所有指标均标为 Short，中位数、排名、分位均为 nil，不用 0 代替。
	short := ComputePeers(PeerInput{
		Scheme:       "sw2021",
		SchemeLabel:  "申万2021二级",
		IndustryCode: "480200",
		Industry:     "银行 > 股份制银行Ⅱ",
		Date:         "2026-06-01",
		Companies: []PeerCompany{
			{Code: "SH600001", Name: "甲", Self: true, Years: []PeerYear{makePeerYear("2025", 14, 40, 30, ptr(1.1))}},
			{Code: "SH600002", Name: "乙", Years: []PeerYear{makePeerYear("2025", 12, 38, 28, ptr(1.0))}},
			{Code: "SH600003", Name: "丙", Years: []PeerYear{makePeerYear("2025", 11, 35, 25, ptr(0.9))}},
			{Code: "SH600004", Name: "丁", Years: []PeerYear{makePeerYear("2025", 10, 32, 22, ptr(0.8))}},
		},
	})
	for _, m := range short.Metrics {
		require.True(t, m.Short, m.Key)
		require.Nil(t, m.Median, m.Key)
		require.Nil(t, m.Rank, m.Key)
		require.Nil(t, m.Percentile, m.Key)
		require.Contains(t, m.Note, "样本不足", m.Key)
	}

	// 本公司当年亏损导致现金含量为 nil，但其余 5 家盈利同行样本充足：仍给出行业中位数，本公司分位和排名为 nil 并说明原因。
	selfLoss := ComputePeers(PeerInput{
		Scheme:       "sw2021",
		SchemeLabel:  "申万2021二级",
		IndustryCode: "340500",
		Industry:     "食品饮料 > 白酒Ⅱ",
		Date:         "2026-06-01",
		Companies: []PeerCompany{
			{Code: "SZ000799", Name: "亏损公司", Self: true, Years: []PeerYear{makePeerYear("2025", -1.0, 65, -3.0, nil)}},
			{Code: "SH600001", Name: "同行1", Years: []PeerYear{makePeerYear("2025", 30, 90, 50, ptr(1.3))}},
			{Code: "SH600002", Name: "同行2", Years: []PeerYear{makePeerYear("2025", 25, 80, 40, ptr(1.2))}},
			{Code: "SH600003", Name: "同行3", Years: []PeerYear{makePeerYear("2025", 20, 75, 35, ptr(1.0))}},
			{Code: "SH600004", Name: "同行4", Years: []PeerYear{makePeerYear("2025", 18, 70, 30, ptr(0.9))}},
			{Code: "SH600005", Name: "同行5", Years: []PeerYear{makePeerYear("2025", 15, 68, 25, ptr(0.8))}},
		},
	})
	ctp := peerMetricByKey(t, selfLoss, "cash_to_profit")
	require.False(t, ctp.Short)
	require.Equal(t, 5, ctp.Samples)
	require.InDelta(t, 1.0, *ctp.Median, 1e-9)
	require.Nil(t, ctp.Value)
	require.Nil(t, ctp.Rank)
	require.Nil(t, ctp.Percentile)
	require.Contains(t, ctp.Note, "净利润不为正")

	// 金融行业：毛利率与现金含量全部不适用（0 家有效样本），说明“金融行业不计”。
	banks := make([]PeerCompany, 6)
	for i := range banks {
		banks[i] = PeerCompany{
			Code:      fmt.Sprintf("SH60000%d", i),
			Name:      fmt.Sprintf("银行%d", i),
			Self:      i == 0,
			Financial: true,
			Years:     []PeerYear{{Year: "2025", End: "2025-12-31", Financial: true, ROE: ptr(10 + float64(i)), NetMargin: ptr(35 + float64(i))}},
		}
	}
	finPeers := ComputePeers(PeerInput{Scheme: "sw2021", SchemeLabel: "申万2021二级", IndustryCode: "480200", Industry: "银行 > 股份制银行Ⅱ", Date: "2026-06-01", Companies: banks})
	gm := peerMetricByKey(t, finPeers, "gross_margin")
	require.True(t, gm.Short)
	require.Equal(t, 0, gm.Samples)
	require.Contains(t, gm.Note, "金融行业不计毛利率")
	require.False(t, peerMetricByKey(t, finPeers, "roe").Short)
}

func TestChoosePeerYearFallsBackDuringDisclosureSeason(t *testing.T) {
	// 2026-03-20 查询：本公司和另一家已抢先披露 2025 年报（共 2 家），其余 5 家在 2026-04-20 才披露 2025 年报，但 7 家都有 2024 年报。
	companies := make([]PeerCompany, 7)
	for i := range companies {
		disclosed2025 := "2026-04-20"
		if i < 2 {
			disclosed2025 = "2026-03-15"
		}
		companies[i] = PeerCompany{
			Code: fmt.Sprintf("SH60000%d", i+1),
			Name: fmt.Sprintf("公司%d", i+1),
			Self: i == 0,
			Years: []PeerYear{
				{Year: "2025", End: "2025-12-31", Disclosed: disclosed2025, ROE: ptr(20 + float64(i)), GrossMargin: ptr(50), NetMargin: ptr(20), CashToProfit: ptr(1.0)},
				{Year: "2024", End: "2024-12-31", Disclosed: "2025-04-10", ROE: ptr(15 + float64(i)), GrossMargin: ptr(48), NetMargin: ptr(18), CashToProfit: ptr(0.95)},
			},
		}
	}
	p := ComputePeers(PeerInput{
		Scheme:       "sw2021",
		SchemeLabel:  "申万2021二级",
		IndustryCode: "340500",
		Industry:     "食品饮料 > 白酒Ⅱ",
		Date:         "2026-03-20",
		Companies:    companies,
	})
	require.Equal(t, "2024", p.Year, "2025 年报仅 2/7 家披露，应自动回退至 2024 年报")
	require.Equal(t, 7, p.Available)
	require.Contains(t, p.Notes[0], "改用披露更完整的 2024 财年年报比较")
}

// 验证行业调整后的按日期归属、退市排除规则、本地磁盘缓存以及并发限制。
func TestLoadCNPeersIndustryAdjustmentCacheAndConcurrency(t *testing.T) {
	classifyDir := t.TempDir()
	cacheDir := t.TempDir()

	savedStore := newClassifyStore
	savedMain := getMainFinance
	savedCache := qualityCacheDir
	savedToday := peerToday
	savedNow := now
	t.Cleanup(func() {
		newClassifyStore = savedStore
		getMainFinance = savedMain
		qualityCacheDir = savedCache
		peerToday = savedToday
		now = savedNow
	})

	fixedNow := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	now = func() time.Time { return fixedNow }
	peerToday = func() string { return "2026-12-10" }
	qualityCacheDir = func() (string, error) { return cacheDir, nil }

	// 构造两套申万二级行业：
	// - 270100 半导体（下设 270101 数字芯片设计）：成员 600101..600105，另含 600199（在市列表中已退市）
	// - 710100 计算机设备（下设 710101 其他计算机设备）：成员 600201..600205
	// 目标股票 600001 在 [2021-07-30, 2023-06-01) 属于 270101（半导体），2023-06-01 起调整到 710101（计算机设备）。
	parseDay := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		require.NoError(t, err)
		return d
	}
	industries := []swsresearch.Industry{
		{Code: "270000", L1: "电子"},
		{Code: "270100", L1: "电子", L2: "半导体"},
		{Code: "270101", L1: "电子", L2: "半导体", L3: "数字芯片设计"},
		{Code: "710000", L1: "计算机"},
		{Code: "710100", L1: "计算机", L2: "计算机设备"},
		{Code: "710101", L1: "计算机", L2: "计算机设备", L3: "其他计算机设备"},
	}
	assignments := []swsresearch.Assignment{
		{Stock: "600001", Code: "270101", Start: parseDay("2021-07-30"), Updated: parseDay("2026-12-01")},
		{Stock: "600001", Code: "710101", Start: parseDay("2023-06-01"), Updated: parseDay("2026-12-01")},
		{Stock: "600199", Code: "270101", Start: parseDay("2021-07-30"), Updated: parseDay("2026-12-01")},
	}
	csiRows := []csindex.Classification{
		{SecurityCode: "600001", SecurityName: "转型公司", Cics1stCode: "45", Cics1stName: "信息技术", Csrc1stCode: "C", Csrc1stName: "制造业"},
	}
	for i := 1; i <= 5; i++ {
		semi := fmt.Sprintf("60010%d", i)
		comp := fmt.Sprintf("60020%d", i)
		assignments = append(assignments,
			swsresearch.Assignment{Stock: semi, Code: "270101", Start: parseDay("2021-07-30"), Updated: parseDay("2026-12-01")},
			swsresearch.Assignment{Stock: comp, Code: "710101", Start: parseDay("2021-07-30"), Updated: parseDay("2026-12-01")},
		)
		csiRows = append(csiRows,
			csindex.Classification{SecurityCode: semi, SecurityName: "芯片" + fmt.Sprint(i), Cics1stCode: "45", Cics1stName: "信息技术", Csrc1stCode: "C", Csrc1stName: "制造业"},
			csindex.Classification{SecurityCode: comp, SecurityName: "设备" + fmt.Sprint(i), Cics1stCode: "45", Cics1stName: "信息技术", Csrc1stCode: "C", Csrc1stName: "制造业"},
		)
	}
	// 注意 600199 不在 csiRows 里，模拟已退市股票。

	newClassifyStore = func(refresh bool) (*classify.Store, error) {
		return &classify.Store{
			Dir:     classifyDir,
			Refresh: refresh,
			Now:     func() time.Time { return fixedNow },
			FetchSW: func(context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
				return industries, assignments, nil
			},
			FetchCSI: func(context.Context) ([]csindex.Classification, error) {
				return csiRows, nil
			},
		}, nil
	}

	var (
		calls      atomic.Int32
		inFlight   atomic.Int32
		maxRunning atomic.Int32
	)
	getMainFinance = func(_ context.Context, exCode string, _ int) ([]*eastmoney.MainFinance, error) {
		calls.Add(1)
		cur := inFlight.Add(1)
		for {
			prev := maxRunning.Load()
			if cur <= prev || maxRunning.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		inFlight.Add(-1)

		// 半导体同行（60010x）ROE 在 10%–14%（低于本公司的 18%），计算机设备同行（60020x）ROE 在 25%–29%（高于本公司的 18%）。
		base := 25.0
		if exCode >= "SH600100" && exCode < "SH600200" {
			base = 10.0
		}
		idx := float64(exCode[len(exCode)-1] - '0')
		rows := []*eastmoney.MainFinance{}
		for _, yr := range []int{2025, 2024, 2023, 2022} {
			roe := base + idx - 1
			gm, nm, ctp := 45.0, 15.0, 1.05
			oi := 1e9
			rows = append(rows, &eastmoney.MainFinance{
				ExCode:        exCode,
				Name:          "同行" + exCode,
				OrgType:       "通用",
				ReportDate:    fmt.Sprintf("%d-12-31", yr),
				NoticeDate:    fmt.Sprintf("%d-04-10", yr+1),
				ROE:           &roe,
				GrossMargin:   &gm,
				NetMarginRate: &nm,
				CashToProfit:  &ctp,
				OperateIncome: &oi,
				TotalRevenue:  &oi,
			})
		}
		return rows, nil
	}

	targetResult := func() *Result {
		return Compute(Input{
			Code: "SH600001", Name: "转型公司", Market: "cn", Currency: "CNY",
			Years: []Year{
				general(2022, 18, 10, 3, 100),
				general(2023, 18, 10, 3, 100),
				general(2024, 18, 10, 3, 100),
				general(2025, 18, 10, 3, 100),
			},
		})
	}

	// 1) 行业调整前（2023-05-01）：归属 270100 半导体，当时最新已披露年报是 2022 年（无前视偏差），历史日期不排除 600199（共 7 家），本公司 ROE 18% 排第 1。
	before := targetResult()
	LoadPeers(context.Background(), before, PeerOptions{Date: "2023-05-01"})
	require.NotNil(t, before.Peers)
	require.Equal(t, "270100", before.Peers.IndustryCode)
	require.Equal(t, "电子 > 半导体", before.Peers.Industry)
	require.Equal(t, "2023-05-01", before.Peers.Date)
	require.Equal(t, "2022", before.Peers.Year)
	require.Equal(t, 7, before.Peers.Total, "历史日期保留当时全部申万成分股")
	require.Equal(t, 1, *peerMetricByKey(t, before.Peers, "roe").Rank)
	require.LessOrEqual(t, maxRunning.Load(), int32(cnPeerConcurrency), "并发请求数受信号量限制")

	// 2) 行业调整后查询今天（2026-12-10）：归属 710100 计算机设备，比较 2025 年报，本公司 ROE 18% 在 6 家中排第 6（最低）。
	calls.Store(0)
	after := targetResult()
	LoadPeers(context.Background(), after, PeerOptions{Date: "2026-12-10"})
	require.NotNil(t, after.Peers)
	require.Equal(t, "710100", after.Peers.IndustryCode)
	require.Equal(t, "计算机 > 计算机设备", after.Peers.Industry)
	require.Equal(t, "2025", after.Peers.Year)
	require.Equal(t, 6, after.Peers.Total)
	require.Equal(t, 6, *peerMetricByKey(t, after.Peers, "roe").Rank)
	firstRunCalls := calls.Load()
	require.Equal(t, int32(5), firstRunCalls)

	// 3) 再次查询同一行业：全部命中 ~/.sec/cache/quality/cn 磁盘缓存，0 次上游请求，分位结果完全一致（可复现）。
	calls.Store(0)
	cachedRun := targetResult()
	LoadPeers(context.Background(), cachedRun, PeerOptions{Date: "2026-12-10"})
	require.Equal(t, int32(0), calls.Load(), "有效期内直接复用本地缓存")
	require.Equal(t, after.Peers, cachedRun.Peers)

	// 4) 查询今天时的半导体行业股票（SH600101）：600199 不在中证当前列表里，被自动排除并在 Notes 说明。
	semiToday := Compute(Input{
		Code: "SH600101", Name: "芯片1", Market: "cn", Currency: "CNY",
		Years: []Year{general(2025, 10, 10, 3, 100)},
	})
	LoadPeers(context.Background(), semiToday, PeerOptions{Date: "2026-12-10"})
	require.NotNil(t, semiToday.Peers)
	require.Equal(t, 5, semiToday.Peers.Total, "600001 已调出且 600199 已退市排除，剩余 600101..600105 共 5 家")
	require.Contains(t, semiToday.Peers.Notes[0], "排除 1 只已不在市的股票")
}

func TestLoadUSPeersGICSDeduplicationAndForeignExclusion(t *testing.T) {
	classifyDir := t.TempDir()
	cacheDir := t.TempDir()
	edgarDir := t.TempDir()

	savedStore := newClassifyStore
	savedCache := qualityCacheDir
	savedCompanies := loadUSCompanies
	savedProfile := loadUSProfile
	savedToday := peerToday
	savedNow := now
	t.Cleanup(func() {
		newClassifyStore = savedStore
		qualityCacheDir = savedCache
		loadUSCompanies = savedCompanies
		loadUSProfile = savedProfile
		peerToday = savedToday
		now = savedNow
	})

	fixedNow := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	now = func() time.Time { return fixedNow }
	peerToday = func() string { return "2026-12-10" }
	qualityCacheDir = func() (string, error) { return cacheDir, nil }

	// 写入本地 company_tickers.json，避免 Client.Lookup 联网；包含同一 CIK (102) 的 GOOGL 与 GOOG，以及外国公司 ASML (107) 和非同板块的 KO (201)。
	tickersJSON := `{
		"0":{"cik_str":101,"ticker":"AAPL","title":"Apple Inc."},
		"1":{"cik_str":102,"ticker":"GOOGL","title":"Alphabet Inc."},
		"2":{"cik_str":102,"ticker":"GOOG","title":"Alphabet Inc."},
		"3":{"cik_str":103,"ticker":"MSFT","title":"Microsoft Corp"},
		"4":{"cik_str":104,"ticker":"NVDA","title":"NVIDIA Corp"},
		"5":{"cik_str":105,"ticker":"AVGO","title":"Broadcom Inc."},
		"6":{"cik_str":106,"ticker":"CSCO","title":"Cisco Systems"},
		"7":{"cik_str":107,"ticker":"ASML","title":"ASML Holding NV"},
		"8":{"cik_str":201,"ticker":"KO","title":"Coca-Cola Co"},
		"9":{"cik_str":301,"ticker":"SPAC","title":"Blank Check Corp"}
	}`
	require.NoError(t, os.WriteFile(filepath.Join(edgarDir, "company_tickers.json"), []byte(tickersJSON), 0600))
	edgarClient := &edgar.Client{Email: "test@example.org", CacheDir: edgarDir}

	newClassifyStore = func(refresh bool) (*classify.Store, error) {
		return &classify.Store{Dir: classifyDir, Refresh: refresh, Now: func() time.Time { return fixedNow }}, nil
	}
	loadUSCompanies = func(ctx context.Context, c *edgar.Client) ([]edgar.Company, error) {
		return c.Companies(ctx)
	}
	profiles := map[int]*edgar.Profile{
		101: {CIK: 101, Name: "Apple Inc.", SIC: "3571", Industry: "Electronic Computers"},
		102: {CIK: 102, Name: "Alphabet Inc.", SIC: "7370", Industry: "Services-Computer Programming"},
		103: {CIK: 103, Name: "Microsoft Corp", SIC: "7372", Industry: "Services-Prepackaged Software"},
		104: {CIK: 104, Name: "NVIDIA Corp", SIC: "3674", Industry: "Semiconductors"},
		105: {CIK: 105, Name: "Broadcom Inc.", SIC: "3674", Industry: "Semiconductors"},
		106: {CIK: 106, Name: "Cisco Systems", SIC: "3576", Industry: "Computer Communications"},
		107: {CIK: 107, Name: "ASML Holding NV", SIC: "3559", Industry: "Special Industry Machinery"},
		201: {CIK: 201, Name: "Coca-Cola Co", SIC: "2086", Industry: "Bottled & Canned Soft Drinks"},
		301: {CIK: 301, Name: "Blank Check Corp", SIC: "6770", Industry: "Blank Checks"},
	}
	loadUSProfile = func(_ context.Context, _ *edgar.Client, cik int) (*edgar.Profile, error) {
		p, ok := profiles[cik]
		if !ok {
			return nil, errors.New("unknown cik")
		}
		return p, nil
	}

	buildUSFacts := func(cik int, name, form, taxonomy, unit string, profit, equity, rev, cost, ocf float64) *edgar.Facts {
		raw := map[string]any{
			"cik":        cik,
			"entityName": name,
			"facts": map[string]any{
				taxonomy: map[string]any{
					"Revenues": map[string]any{"units": map[string]any{unit: []map[string]any{
						{"start": "2025-01-01", "end": "2025-12-31", "val": rev, "fp": "FY", "form": form, "filed": "2026-02-15", "accn": "000-26-1"},
					}}},
					"CostOfRevenue": map[string]any{"units": map[string]any{unit: []map[string]any{
						{"start": "2025-01-01", "end": "2025-12-31", "val": cost, "fp": "FY", "form": form, "filed": "2026-02-15", "accn": "000-26-1"},
					}}},
					"NetIncomeLoss": map[string]any{"units": map[string]any{unit: []map[string]any{
						{"start": "2025-01-01", "end": "2025-12-31", "val": profit, "fp": "FY", "form": form, "filed": "2026-02-15", "accn": "000-26-1"},
					}}},
					"Assets": map[string]any{"units": map[string]any{unit: []map[string]any{
						{"end": "2025-12-31", "val": equity * 2, "fp": "FY", "form": form, "filed": "2026-02-15", "accn": "000-26-1"},
					}}},
					"StockholdersEquity": map[string]any{"units": map[string]any{unit: []map[string]any{
						{"end": "2025-12-31", "val": equity, "fp": "FY", "form": form, "filed": "2026-02-15", "accn": "000-26-1"},
					}}},
					"NetCashProvidedByUsedInOperatingActivities": map[string]any{"units": map[string]any{unit: []map[string]any{
						{"start": "2025-01-01", "end": "2025-12-31", "val": ocf, "fp": "FY", "form": form, "filed": "2026-02-15", "accn": "000-26-1"},
					}}},
				},
			},
		}
		body, err := json.Marshal(raw)
		require.NoError(t, err)
		facts, err := edgar.ParseFacts(cik, body)
		require.NoError(t, err)
		return facts
	}

	loadFacts := func(_ context.Context, cik int) (*edgar.Facts, error) {
		switch cik {
		case 101:
			return buildUSFacts(101, "Apple Inc.", "10-K", "us-gaap", "USD", 100, 200, 400, 200, 110), nil
		case 102:
			return buildUSFacts(102, "Alphabet Inc.", "10-K", "us-gaap", "USD", 80, 250, 350, 150, 95), nil
		case 103:
			return buildUSFacts(103, "Microsoft Corp", "10-K", "us-gaap", "USD", 90, 260, 280, 90, 115), nil
		case 104:
			return buildUSFacts(104, "NVIDIA Corp", "10-K", "us-gaap", "USD", 70, 100, 130, 30, 75), nil
		case 105:
			return buildUSFacts(105, "Broadcom Inc.", "10-K", "us-gaap", "USD", 30, 150, 100, 35, 36), nil
		case 106:
			return buildUSFacts(106, "Cisco Systems", "10-K", "us-gaap", "USD", 20, 120, 90, 32, 24), nil
		case 107:
			// 20-F 外国私人发行人：应被自动排除。
			return buildUSFacts(107, "ASML Holding NV", "20-F", "us-gaap", "USD", 50, 100, 200, 90, 55), nil
		}
		return nil, errors.New("unexpected cik")
	}
	usProvider := func(context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
		return edgarClient, loadFacts, nil
	}

	r := Compute(Input{
		Code: "$AAPL", Name: "Apple Inc.", Market: "us", Currency: "USD",
		Years: []Year{
			{Year: "2025", End: "2025-09-27", ROE: ptr(50), GrossMargin: ptr(50), NetMargin: ptr(25), OperatingCash: ptr(110), NetProfit: ptr(100)},
		},
	})
	LoadPeers(context.Background(), r, PeerOptions{Date: "2026-12-10", US: usProvider})
	require.NotNil(t, r.Peers)
	require.Equal(t, "gics", r.Peers.Scheme)
	require.Equal(t, "GICS一级", r.Peers.SchemeLabel)
	require.Equal(t, "45", r.Peers.IndustryCode)
	require.Contains(t, r.Peers.Industry, "信息技术")
	require.Equal(t, "2025", r.Peers.Year)
	// AAPL + GOOGL（GOOG 按 CIK 102 去重）+ MSFT + NVDA + AVGO + CSCO = 6 家本土信息技术美股；ASML（20-F）与 KO（主要消费）排除。
	require.Equal(t, 6, r.Peers.Total)
	require.Equal(t, 6, r.Peers.Available)
	roe := peerMetricByKey(t, r.Peers, "roe")
	require.False(t, roe.Short)
	require.Equal(t, 6, roe.Samples)
	require.Equal(t, 2, *roe.Rank, "NVDA ROE 70% 第一，AAPL ROE 50% 第二")
	require.Contains(t, r.Peers.Notes[0], "已排除 1 家在美上市的外国公司")

	// 无法映射到 GICS 的空白支票公司（SIC 6770）：不报错，写入 PeersNote。
	spac := Compute(Input{
		Code: "$SPAC", Name: "Blank Check Corp", Market: "us", Currency: "USD",
		Years: []Year{{Year: "2025", End: "2025-12-31", ROE: ptr(1)}},
	})
	LoadPeers(context.Background(), spac, PeerOptions{Date: "2026-12-10", US: usProvider})
	require.Nil(t, spac.Peers)
	require.Contains(t, spac.PeersNote, "6770")
}

func TestPeerCachePathsRejectUnsafeKeys(t *testing.T) {
	saved := qualityCacheDir
	t.Cleanup(func() { qualityCacheDir = saved })
	root := t.TempDir()
	qualityCacheDir = func() (string, error) { return root, nil }

	dir, path, ok := peerCachePaths("cn", "SH600519")
	require.True(t, ok)
	require.Equal(t, filepath.Join(root, "cn"), dir)
	require.Equal(t, filepath.Join(root, "cn", "SH600519.json"), path)
	_, _, ok = peerCachePaths("us", "320193")
	require.True(t, ok)

	for _, tc := range []struct{ market, key string }{
		{"cn", ""}, {"cn", "../evil"}, {"cn", "..\\evil"}, {"cn", "SH600519/../../x"}, {"cn", "sh600519"},
		{"cn", ".."}, {"cn", "A.B"}, {"hk", "SH600519"}, {"../cn", "SH600519"}, {"cn", "ABCDEFGHIJKLMNOPQ"},
	} {
		_, _, ok := peerCachePaths(tc.market, tc.key)
		require.False(t, ok, "%s/%s", tc.market, tc.key)
	}

	// 不合法的键既不写也不读，缓存目录外不出现文件。
	writePeerCache("cn", "../escape", cachedPeerData{FetchedAt: time.Now().Format(time.RFC3339)})
	_, err := os.Stat(filepath.Join(root, "escape.json"))
	require.True(t, os.IsNotExist(err))
	_, ok = readPeerCache("cn", "../escape", time.Now)
	require.False(t, ok)

	writePeerCache("cn", "SH600519", cachedPeerData{FetchedAt: time.Now().Format(time.RFC3339), Name: "贵州茅台"})
	cached, ok := readPeerCache("cn", "SH600519", time.Now)
	require.True(t, ok)
	require.Equal(t, "贵州茅台", cached.Name)
}

func TestPeerYearsFromMainFinanceDropsCashRatioForLosses(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	rows := []*eastmoney.MainFinance{
		// 亏损年份：上游即使给出 NCO_NETPROFIT（负现金流 ÷ 负利润为正），也不采信。
		{ExCode: "SZ000799", OrgType: "通用", ReportDate: "2025-12-31", ROE: f(-0.8), GrossMargin: f(68.7), NetMarginRate: f(-3), CashToProfit: f(2.5), OperateIncome: f(1e9), TotalRevenue: f(1e9)},
		// 净利率缺失、归母净利润为负时同样不采信。
		{ExCode: "SZ000799", OrgType: "通用", ReportDate: "2024-12-31", CashToProfit: f(1.8), ParentProfit: f(-1e8), OperateIncome: f(1e9)},
		// 盈利年份照常使用上游比值。
		{ExCode: "SZ000799", OrgType: "通用", ReportDate: "2023-12-31", NetMarginRate: f(10), CashToProfit: f(1.2), OperateIncome: f(1e9), TotalRevenue: f(1e9)},
	}
	out := peerYearsFromMainFinance(rows)
	require.Len(t, out.Years, 3)
	byYear := map[string]PeerYear{}
	for _, y := range out.Years {
		byYear[y.Year] = y
	}
	require.Nil(t, byYear["2025"].CashToProfit)
	require.Nil(t, byYear["2024"].CashToProfit)
	require.NotNil(t, byYear["2023"].CashToProfit)
	require.InDelta(t, 1.2, *byYear["2023"].CashToProfit, 1e-9)
}

func TestSelectUSPeerWindowReproducibleAcrossCache(t *testing.T) {
	byCIK := map[int]usPeerCandidate{}
	for i, ticker := range []string{"A", "B", "F1", "C", "D", "E"} {
		byCIK[i+1] = usPeerCandidate{Ticker: "$" + ticker, CIK: i + 1, Rank: i}
	}
	byCIK[99] = usPeerCandidate{Ticker: "$SELF", CIK: 99, Rank: 50, Self: true}
	tickers := func(list []usPeerCandidate) []string {
		out := []string{}
		for _, c := range list {
			out = append(out, c.Ticker)
		}
		return out
	}

	// 冷缓存：外国公司 F1（CIK 3）还没有缓存，在窗口内，下载后才排除。
	cold, total, foreign := selectUSPeerWindow(byCIK, 4, func(int) bool { return false })
	require.Equal(t, 7, total)
	require.Equal(t, 0, foreign)
	require.Equal(t, []string{"$A", "$B", "$F1", "$SELF"}, tickers(cold))

	// 热缓存：F1 已缓存为外国公司，排除后不会把窗口外的 C 补进来，比较的仍是 A、B 和本公司。
	hot, total, foreign := selectUSPeerWindow(byCIK, 4, func(cik int) bool { return cik == 3 })
	require.Equal(t, 7, total)
	require.Equal(t, 1, foreign)
	require.Equal(t, []string{"$A", "$B", "$SELF"}, tickers(hot))

	// 窗口外已缓存的外国公司不计入排除数。
	_, _, foreign = selectUSPeerWindow(byCIK, 4, func(cik int) bool { return cik == 6 })
	require.Equal(t, 0, foreign)
}

func TestPeersInterruptedDropsPartialResults(t *testing.T) {
	r := &Result{Peers: &Peers{}}
	require.False(t, peersInterrupted(context.Background(), r))
	require.NotNil(t, r.Peers)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.True(t, peersInterrupted(ctx, r))
	require.Nil(t, r.Peers)
	require.Contains(t, r.PeersNote, "超时或被取消")
}
