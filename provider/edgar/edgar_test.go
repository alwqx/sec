package edgar

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const tickersBody = `{"0":{"cik_str":320193,"ticker":"AAPL","title":"Apple Inc."},"1":{"cik_str":1067983,"ticker":"BRK-B","title":"BERKSHIRE HATHAWAY INC"}}`

const submissionsBody = `{"cik":"320193","name":"Apple Inc.","tickers":["AAPL"],"exchanges":["Nasdaq"],"sicDescription":"Electronic Computers","fiscalYearEnd":"0926",
"sic":"3571","category":"Large accelerated filer","stateOfIncorporationDescription":"CA","phone":"(408) 996-1010",
"addresses":{"business":{"street1":"ONE APPLE PARK WAY","street2":null,"city":"CUPERTINO","stateOrCountry":"CA","zipCode":"95014"}},
"formerNames":[{"name":"APPLE INC","from":"2007-01-10T05:00:00.000Z","to":"2019-08-05T04:00:00.000Z"}],
"filings":{"recent":{"accessionNumber":["0000320193-26-000026","0000320193-26-000024","0001140361-26-041201","0000320193-25-000079"],
"filingDate":["2026-11-03","2026-11-02","2026-10-29","2025-10-31"],"reportDate":["2026-09-26","2026-11-02","2026-10-27","2025-09-27"],
"acceptanceDateTime":["2026-11-03T22:01:15.000Z","2026-11-02T21:30:00.000Z","2026-10-29T20:15:00.000Z","2025-10-31T21:05:10.000Z"],
"form":["10-K","8-K","4","10-K/A"],"size":[100,20,5,90],"primaryDocument":["aapl-20260926.htm","aapl-20261102.htm","xslF345X06/form4.xml",""],
"primaryDocDescription":["10-K","8-K","FORM 4","10-K/A"],"items":["","2.02,9.01","",""]},
"files":[{"name":"CIK0000320193-submissions-001.json","filingFrom":"1994-01-26","filingTo":"2025-10-30"}]}}`

const olderBody = `{"accessionNumber":["0001104659-05-058421"],"filingDate":["2005-12-01"],"reportDate":["2005-09-24"],"acceptanceDateTime":["2005-12-01T16:45:02.000Z"],"form":["10-K"],"size":[1],"primaryDocument":["a05-20674_110k.htm"],"primaryDocDescription":["10-K"]}`

func client(t *testing.T) *Client { return &Client{Email: "me@example.org", CacheDir: t.TempDir()} }

func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func resetTickerCache(t *testing.T) {
	t.Helper()
	clear := func() {
		tickerCache.Lock()
		tickerCache.memory = tickerCacheEntry{}
		tickerCache.diskDir = ""
		tickerCache.disk = tickerCacheEntry{}
		tickerCache.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

func requireEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "目录 %s 不应写入任何文件", dir)
}

func TestLookup(t *testing.T) {
	defer gock.Off()
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").MatchHeader("User-Agent", `^alwqx-sec/.* me@example\.org$`).Reply(200).BodyString(tickersBody)
	c := client(t)
	company, err := c.Lookup(context.Background(), "$aapl")
	require.NoError(t, err)
	require.Equal(t, Company{CIK: 320193, Ticker: "AAPL", Name: "Apple Inc."}, company)
	company, err = c.Lookup(context.Background(), "brk.b")
	require.NoError(t, err, "第二次查询用缓存，不再请求")
	require.Equal(t, 1067983, company.CIK)
	_, err = c.Lookup(context.Background(), "ZZZZ")
	require.ErrorIs(t, err, ErrNotFound)
	require.True(t, gock.IsDone())
}

func TestCompaniesDeduplicatesByCIK(t *testing.T) {
	defer gock.Off()
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(
		`{"0":{"cik_str":320193,"ticker":"AAPL","title":"Apple Inc."},"1":{"cik_str":1652044,"ticker":"GOOGL","title":"Alphabet Inc."},"2":{"cik_str":1652044,"ticker":"GOOG","title":"Alphabet Inc."},"3":{"cik_str":789019,"ticker":"MSFT","title":"Microsoft Corp"}}`)
	c := client(t)
	list, err := c.Companies(context.Background())
	require.NoError(t, err)
	require.Equal(t, []Company{
		{CIK: 320193, Ticker: "AAPL", Name: "Apple Inc."},
		{CIK: 1652044, Ticker: "GOOGL", Name: "Alphabet Inc."},
		{CIK: 789019, Ticker: "MSFT", Name: "Microsoft Corp"},
	}, list)
	// Lookup 仍能查到同一 CIK 的第二类股票代码 GOOG。
	goog, err := c.Lookup(context.Background(), "GOOG")
	require.NoError(t, err)
	require.Equal(t, 1652044, goog.CIK)
	require.True(t, gock.IsDone())
}

func TestFilings(t *testing.T) {
	defer gock.Off()
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193.json").Reply(200).BodyString(submissionsBody)
	c := client(t)
	result, err := c.Filings(context.Background(), 320193, FilingQuery{Forms: []string{"10-k"}})
	require.NoError(t, err)
	filings := result.Filings
	require.Equal(t, "Apple Inc.", result.Profile.Name)
	require.Equal(t, "0926", result.Profile.FiscalYearEnd)
	require.Len(t, filings, 2, "10-K 也包含修订版 10-K/A")
	require.Equal(t, "https://www.sec.gov/Archives/edgar/data/320193/000032019326000026/aapl-20260926.htm", filings[0].URL)
	require.Equal(t, "2026-09-26", filings[0].ReportDate)
	require.Equal(t, "2026-11-03T22:01:15.000Z", filings[0].AcceptanceDateTime)
	require.Equal(t, "2025-10-31T21:05:10.000Z", filings[1].AcceptanceDateTime)
	require.Equal(t, "https://www.sec.gov/Archives/edgar/data/320193/000032019325000079/0000320193-25-000079-index.htm", filings[1].URL, "没有主文件时用申报目录")

	result, err = c.Filings(context.Background(), 320193, FilingQuery{Begin: "2026-11-01", End: "2026-11-02"})
	require.NoError(t, err)
	filings = result.Filings
	require.Len(t, filings, 1)
	require.Equal(t, "8-K", filings[0].Form)
	require.Equal(t, "重大事项：经营业绩", filings[0].Description)
	require.Equal(t, "2.02,9.01", filings[0].Items)
	require.True(t, gock.IsDone())
}

// 开始日期早于最近列表时，读取历史分页。
func TestFilingsOlderPages(t *testing.T) {
	defer gock.Off()
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193.json").Reply(200).BodyString(submissionsBody)
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193-submissions-001.json").Reply(200).BodyString(olderBody)
	result, err := client(t).Filings(context.Background(), 320193, FilingQuery{Forms: []string{"10-K"}, Begin: "2005-01-01", End: "2005-12-31"})
	require.NoError(t, err)
	require.Len(t, result.Filings, 1)
	require.Equal(t, "2005-12-01", result.Filings[0].FilingDate)
	require.Equal(t, "2005-12-01T16:45:02.000Z", result.Filings[0].AcceptanceDateTime)
	require.True(t, gock.IsDone())
}

func TestAcceptanceDateTimeOmitEmptyAndShortSlice(t *testing.T) {
	r := recentFilings{
		Accession:          []string{"0000320193-26-000001", "0000320193-26-000002"},
		FilingDate:         []string{"2026-01-10", "2026-01-09"},
		AcceptanceDateTime: []string{"2026-01-10T22:05:00.000Z"}, // 故意少一条，验证安全索引读取
		Form:               []string{"8-K", "8-K"},
	}
	got := r.filings(320193, FilingQuery{})
	require.Len(t, got, 2)
	require.Equal(t, "2026-01-10T22:05:00.000Z", got[0].AcceptanceDateTime)
	require.Empty(t, got[1].AcceptanceDateTime)

	b0, err := json.Marshal(got[0])
	require.NoError(t, err)
	require.Contains(t, string(b0), `"acceptance_date_time":"2026-01-10T22:05:00.000Z"`)

	b1, err := json.Marshal(got[1])
	require.NoError(t, err)
	require.NotContains(t, string(b1), "acceptance_date_time")
}

func TestErrors(t *testing.T) {
	defer gock.Off()
	_, err := (&Client{CacheDir: t.TempDir()}).Lookup(context.Background(), "AAPL")
	require.ErrorContains(t, err, "没有配置 SEC 联系邮箱")

	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193.json").Reply(403)
	_, err = client(t).Filings(context.Background(), 320193, FilingQuery{})
	require.ErrorContains(t, err, "me@example.org")

	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193.json").Reply(404)
	_, err = client(t).Filings(context.Background(), 320193, FilingQuery{})
	require.ErrorContains(t, err, "找不到 https://data.sec.gov/submissions/CIK0000320193.json")
	require.NotErrorIs(t, err, ErrNotFound, "只有代码查不到才是 ErrNotFound")

	_, err = client(t).Download(context.Background(), "https://example.com/a.htm")
	require.ErrorContains(t, err, "不是 SEC 申报文件地址")
}

func TestNormalizeTicker(t *testing.T) {
	require.Equal(t, "BRK-B", NormalizeTicker(" $brk.b "))
	require.Equal(t, []string{"NYSE", "OTC"}, unique([]string{"NYSE", "OTC", "NYSE", "", "NYSE"}))
	require.Equal(t, "AAPL", NormalizeTicker("aapl"))
}

func TestDescribe(t *testing.T) {
	require.Equal(t, "年报", Describe("10-K", ""))
	require.Equal(t, "年报（修订）", Describe("10-K/A", ""))
	require.Equal(t, "重大事项：经营业绩", Describe("8-K", "2.02,9.01"))
	require.Equal(t, "重大事项：董事或高管变动、股东大会表决结果", Describe("8-K", "5.02,5.07"))
	require.Equal(t, "重大事项", Describe("8-K", "9.01"))
	require.Equal(t, "", Describe("N-CSR", ""))
}

// 按类型筛选后不够 Want 条时继续读历史分页；没有开始日期时最多读 maxOlderPages 页，读到上限标记 Truncated。
func TestFilingsWantReadsOlderPages(t *testing.T) {
	defer gock.Off()
	files := `"files":[`
	for i := 1; i <= maxOlderPages+1; i++ {
		if i > 1 {
			files += ","
		}
		files += fmt.Sprintf(`{"name":"CIK0000886982-submissions-%03d.json","filingFrom":"20%02d-01-01"}`, i, 25-i)
	}
	files += "]"
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000886982.json").Reply(200).BodyString(`{"name":"GOLDMAN SACHS","filings":{"recent":{"accessionNumber":["a-1","a-2"],"filingDate":["2026-02-20","2026-01-02"],"form":["10-K","424B2"]},` + files + `}}`)
	mockPages := func() {
		for i := 1; i <= maxOlderPages; i++ {
			gock.New("https://data.sec.gov").Get(fmt.Sprintf("/submissions/CIK0000886982-submissions-%03d.json", i)).
				Reply(200).BodyString(fmt.Sprintf(`{"accessionNumber":["b-%d","c-%d"],"filingDate":["20%02d-02-20","20%02d-01-02"],"form":["10-K","424B2"]}`, i, i, 25-i, 25-i))
		}
	}
	mockPages()
	result, err := client(t).Filings(context.Background(), 886982, FilingQuery{Forms: []string{"10-K"}, Want: 3})
	require.NoError(t, err)
	require.Len(t, result.Filings, 3, "凑够 3 份就停")
	require.False(t, result.Truncated)

	gock.Off()
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000886982.json").Reply(200).BodyString(`{"name":"GOLDMAN SACHS","filings":{"recent":{"accessionNumber":["a-1"],"filingDate":["2026-02-20"],"form":["10-K"]},` + files + `}}`)
	mockPages()
	result, err = client(t).Filings(context.Background(), 886982, FilingQuery{Forms: []string{"10-K"}, Want: 100})
	require.NoError(t, err)
	require.Len(t, result.Filings, 1+maxOlderPages)
	require.True(t, result.Truncated, "读到上限时还有更早的分页")
}

// 同一个代码对应多家公司时，按对照表的顺序保留排在前面的，每次结果一样。
func TestParseTickersOrder(t *testing.T) {
	body := `{"0":{"cik_str":1,"ticker":"DUP","title":"First"}`
	for i := 1; i < 50; i++ {
		body += fmt.Sprintf(`,"%d":{"cik_str":%d,"ticker":"DUP","title":"Other"}`, i, i+1)
	}
	body += "}"
	for range 20 {
		companies, ordered, err := parseTickers([]byte(body))
		require.NoError(t, err)
		require.Equal(t, 1, companies["DUP"].CIK)
		require.Equal(t, 1, ordered[0].CIK)
	}
}

// 磁盘缓存写坏时重新下载。
func TestTickersCorruptCache(t *testing.T) {
	defer gock.Off()
	c := client(t)
	require.NoError(t, os.WriteFile(filepath.Join(c.CacheDir, "company_tickers.json"), []byte(`{"0":{"cik_str":1`), 0600))
	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(tickersBody)
	company, err := c.Lookup(context.Background(), "AAPL")
	require.NoError(t, err)
	require.Equal(t, 320193, company.CIK)
	data, err := os.ReadFile(filepath.Join(c.CacheDir, "company_tickers.json"))
	require.NoError(t, err)
	require.JSONEq(t, tickersBody, string(data))
}

func TestIsDocumentURL(t *testing.T) {
	require.True(t, IsDocumentURL("https://www.sec.gov/Archives/edgar/data/320193/000032019326000026/aapl-20260926.htm"))
	for _, raw := range []string{
		"https://www.sec.gov/Archives/edgar/data/../../cgi-bin/browse-edgar",
		"https://www.sec.gov/Archives/edgar/data/1/%2e%2e/x",
		"https://www.sec.gov/Archives/edgar/data//1/a.htm",
		"https://www.sec.gov/cgi-bin/browse-edgar",
		"http://www.sec.gov/Archives/edgar/data/1/a.htm",
		"https://sec.gov.evil.com/Archives/edgar/data/1/a.htm",
		"https://www.sec.gov/Archives/edgar/data/1/a.htm?x=1",
	} {
		require.False(t, IsDocumentURL(raw), raw)
	}
}

func TestProfile(t *testing.T) {
	defer gock.Off()
	gock.New("https://data.sec.gov").Get("/submissions/CIK0000320193.json").Reply(200).BodyString(submissionsBody)
	p, err := client(t).Profile(context.Background(), 320193)
	require.NoError(t, err)
	require.Equal(t, "Large accelerated filer", p.Category)
	require.Equal(t, "ONE APPLE PARK WAY, CUPERTINO, CA 95014", p.Address)
	require.Equal(t, "3571", p.SIC)
	require.Equal(t, []FormerName{{"APPLE INC", "2007-01-10", "2019-08-05"}}, p.FormerNames)
}

func TestDisableDiskCacheTickers(t *testing.T) {
	defer gock.Off()
	resetTickerCache(t)
	home := isolateHome(t)
	workDir := t.TempDir()
	t.Chdir(workDir)
	ignoredDir := t.TempDir()

	// 冷缓存时尊重 ctx 取消，且不触碰磁盘。
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := (&Client{Email: "me@example.org", DisableDiskCache: true}).Lookup(canceledCtx, "AAPL")
	require.ErrorIs(t, err, context.Canceled)

	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(tickersBody)
	c1 := &Client{Email: "me@example.org", DisableDiskCache: true}
	company, err := c1.Lookup(context.Background(), "AAPL")
	require.NoError(t, err)
	require.Equal(t, 320193, company.CIK)

	// 同一进程内另一 DisableDiskCache 客户端（即使配置了 CacheDir）复用内存缓存，不再请求且不写磁盘。
	c2 := &Client{Email: "me@example.org", CacheDir: ignoredDir, DisableDiskCache: true}
	list, err := c2.Companies(context.Background())
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, "AAPL", list[0].Ticker)
	require.True(t, gock.IsDone())

	// 内存缓存过期后，上游短暂错误回退旧缓存；若 ctx 已取消则返回取消错误。
	tickerCache.Lock()
	tickerCache.memory.loadedAt = time.Now().Add(-tickersTTL - time.Minute)
	tickerCache.Unlock()

	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(500)
	company, err = c1.Lookup(context.Background(), "BRK.B")
	require.NoError(t, err)
	require.Equal(t, 1067983, company.CIK)
	require.True(t, gock.IsDone())

	_, err = c1.Lookup(canceledCtx, "AAPL")
	require.ErrorIs(t, err, context.Canceled)

	_, err = os.Stat(filepath.Join(home, ".sec"))
	require.ErrorIs(t, err, os.ErrNotExist, "禁用磁盘缓存时不应创建 ~/.sec")
	requireEmptyDir(t, workDir)
	requireEmptyDir(t, ignoredDir)
}

func TestTickerCacheMemoryDiskIsolation(t *testing.T) {
	defer gock.Off()
	resetTickerCache(t)
	home := isolateHome(t)
	diskDir := t.TempDir()

	memBody := `{"0":{"cik_str":1001,"ticker":"MEMA","title":"Memory Corp"}}`
	diskBody := `{"0":{"cik_str":2002,"ticker":"DSKB","title":"Disk Corp"}}`

	memClient := &Client{Email: "me@example.org", DisableDiskCache: true}
	diskClient := &Client{Email: "me@example.org", CacheDir: diskDir}

	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(memBody)
	got, err := memClient.Lookup(context.Background(), "MEMA")
	require.NoError(t, err)
	require.Equal(t, 1001, got.CIK)
	require.True(t, gock.IsDone())

	gock.New("https://www.sec.gov").Get("/files/company_tickers.json").Reply(200).BodyString(diskBody)
	got, err = diskClient.Lookup(context.Background(), "DSKB")
	require.NoError(t, err)
	require.Equal(t, 2002, got.CIK)
	require.True(t, gock.IsDone())

	// 交替查询互不误命中、互不驱逐，均命中各自内存缓存（不再发起 HTTP 请求）。
	got, err = memClient.Lookup(context.Background(), "MEMA")
	require.NoError(t, err)
	require.Equal(t, 1001, got.CIK)
	_, err = memClient.Lookup(context.Background(), "DSKB")
	require.ErrorIs(t, err, ErrNotFound)

	got, err = diskClient.Lookup(context.Background(), "DSKB")
	require.NoError(t, err)
	require.Equal(t, 2002, got.CIK)
	_, err = diskClient.Lookup(context.Background(), "MEMA")
	require.ErrorIs(t, err, ErrNotFound)

	// DisableDiskCache: true 即使设置了相同 CacheDir 也只命中内存模式缓存，不读磁盘缓存。
	memWithDir := &Client{Email: "me@example.org", CacheDir: diskDir, DisableDiskCache: true}
	got, err = memWithDir.Lookup(context.Background(), "MEMA")
	require.NoError(t, err)
	require.Equal(t, 1001, got.CIK)
	require.True(t, gock.IsDone())

	_, err = os.Stat(filepath.Join(diskDir, "company_tickers.json"))
	require.NoError(t, err, "磁盘模式客户端仍应正常写入 CacheDir")
	_, err = os.Stat(filepath.Join(home, ".sec"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestCustomAppName(t *testing.T) {
	defer gock.Off()

	// 自定义 AppName（自动裁剪前后空白）生效。
	gock.New("https://data.sec.gov").
		Get("/submissions/CIK0000320193.json").
		MatchHeader("User-Agent", `^opensec/1\.2\.3 me@example\.org$`).
		Reply(200).BodyString(submissionsBody)
	c := &Client{Email: "me@example.org", AppName: "  opensec/1.2.3  ", DisableDiskCache: true}
	p, err := c.Profile(context.Background(), 320193)
	require.NoError(t, err)
	require.Equal(t, "Apple Inc.", p.Name)
	require.True(t, gock.IsDone())

	// 仅空白 AppName 回退默认 alwqx-sec/<version>。
	gock.New("https://data.sec.gov").
		Get("/submissions/CIK0000320193.json").
		MatchHeader("User-Agent", `^alwqx-sec/.* me@example\.org$`).
		Reply(200).BodyString(submissionsBody)
	blankClient := &Client{Email: "me@example.org", AppName: "  \t  ", DisableDiskCache: true}
	_, err = blankClient.Profile(context.Background(), 320193)
	require.NoError(t, err)
	require.True(t, gock.IsDone())

	// 含换行符或非法控制字符的 AppName 应直接拒绝，不发起 HTTP 请求。
	for _, bad := range []string{
		"opensec/1.0\r\nX-Injected: 1",
		"opensec/1.0\n",
		"opensec/1.0\r",
		"\r\n",
		"opensec\x00/1.0",
		"opensec\x7f/1.0",
	} {
		badClient := &Client{Email: "me@example.org", AppName: bad, DisableDiskCache: true}
		_, err := badClient.Profile(context.Background(), 320193)
		require.ErrorContains(t, err, "换行符或控制字符", "bad AppName: %q", bad)
	}
}
