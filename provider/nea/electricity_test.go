package nea

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func loadDoc(t *testing.T, name string) *goquery.Document {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(raw)))
	require.NoError(t, err)
	return doc
}

func requireFloatPtr(t *testing.T, got *float64, want float64) {
	t.Helper()
	require.NotNil(t, got)
	require.InDelta(t, want, *got, 1e-9)
}

func TestParseSavedFixtures(t *testing.T) {
	t.Run("202610 modern full release with sub-sector clauses and negative residential YoY", func(t *testing.T) {
		doc := loadDoc(t, "release-202610.html")
		obs, err := parseRelease(doc, release{
			Period:        "202610",
			Title:         "2026年1-10月份全社会用电量同比增长3.7%",
			URL:           "https://www.nea.gov.cn/20261123/c7b24ed8e9f84139bfdb5dc4a37325e2/c.html",
			PublishedDate: "2026-11-23",
		})
		require.NoError(t, err)
		require.Equal(t, "complete", obs.Status)
		require.Equal(t, "202601-202610", obs.YTDPeriod)
		require.Equal(t, "2026-11-23", obs.PublishedDate)
		require.NotNil(t, obs.PublishedAt)
		requireFloatPtr(t, obs.Value, 8709)
		requireFloatPtr(t, obs.YoY, 1.6)
		requireFloatPtr(t, obs.YTDValue, 89442)
		requireFloatPtr(t, obs.YTDGrowth, 3.7)

		require.Len(t, obs.MonthlySectors, 4)
		require.Equal(t, "primary", obs.MonthlySectors[0].Key)
		requireFloatPtr(t, obs.MonthlySectors[0].Value, 124)
		requireFloatPtr(t, obs.MonthlySectors[0].YoY, 3.3)
		requireFloatPtr(t, obs.MonthlySectors[1].Value, 5790)
		requireFloatPtr(t, obs.MonthlySectors[1].YoY, 1.8)
		requireFloatPtr(t, obs.MonthlySectors[2].Value, 1714)
		requireFloatPtr(t, obs.MonthlySectors[2].YoY, 6.3)
		requireFloatPtr(t, obs.MonthlySectors[3].Value, 1081)
		requireFloatPtr(t, obs.MonthlySectors[3].YoY, -6.4)

		require.Len(t, obs.YTDSectors, 4)
		requireFloatPtr(t, obs.YTDSectors[0].Value, 1306)
		requireFloatPtr(t, obs.YTDSectors[0].YoY, 3.4)
		requireFloatPtr(t, obs.YTDSectors[1].Value, 56886)
		requireFloatPtr(t, obs.YTDSectors[1].YoY, 3.9)
		requireFloatPtr(t, obs.YTDSectors[2].Value, 17823)
		requireFloatPtr(t, obs.YTDSectors[2].YoY, 6.8)
		requireFloatPtr(t, obs.YTDSectors[3].Value, 13427)
		requireFloatPtr(t, obs.YTDSectors[3].YoY, -0.8)
	})

	t.Run("202608 trillion-kWh phrasing and em-dash YTD", func(t *testing.T) {
		doc := loadDoc(t, "release-202608.html")
		obs, err := parseRelease(doc, release{
			Period:        "202608",
			Title:         "8月份全社会用电量再破万亿，负荷创历史新高",
			URL:           "https://www.nea.gov.cn/20260920/bd277235282140f4b43e9e0f5f0af3d9/c.html",
			PublishedDate: "2026-09-20",
		})
		require.NoError(t, err)
		require.Equal(t, "complete", obs.Status)
		requireFloatPtr(t, obs.Value, 10332)
		requireFloatPtr(t, obs.YoY, 1.7)
		requireFloatPtr(t, obs.YTDValue, 71730)
		requireFloatPtr(t, obs.YTDGrowth, 4.3)
		require.Len(t, obs.MonthlySectors, 4)
		require.Len(t, obs.YTDSectors, 4)
	})

	t.Run("202602 combined Jan-Feb YTD only", func(t *testing.T) {
		doc := loadDoc(t, "release-202602.html")
		obs, err := parseRelease(doc, release{
			Period:        "202602",
			Title:         "2026年1-2月份全社会用电量同比增长6.1%",
			URL:           "https://www.nea.gov.cn/20260317/9d1ddd561f854bf096f88edc1bbf9a1d/c.html",
			PublishedDate: "2026-03-17",
		})
		require.NoError(t, err)
		require.Equal(t, "ytd-only", obs.Status)
		require.Nil(t, obs.Value)
		require.Nil(t, obs.YoY)
		require.Contains(t, obs.Note, "1—2月合并")
		requireFloatPtr(t, obs.YTDValue, 16546)
		requireFloatPtr(t, obs.YTDGrowth, 6.1)
		require.Empty(t, obs.MonthlySectors)
		require.Len(t, obs.YTDSectors, 4)
	})

	t.Run("202512 annual release with 4-day catalog date lag", func(t *testing.T) {
		doc := loadDoc(t, "release-202512.html")
		obs, err := parseRelease(doc, release{
			Period:        "202512",
			Title:         "2025年全社会用电量同比增长5.0%",
			URL:           "https://www.nea.gov.cn/20260121/715f79826488476a9162da7c8bd77c80/c.html",
			PublishedDate: "2026-01-21",
		})
		require.NoError(t, err)
		require.Equal(t, "ytd-only", obs.Status)
		require.Nil(t, obs.Value)
		require.Nil(t, obs.YoY)
		require.Contains(t, obs.Note, "全年累计")
		require.Equal(t, "2026-01-17", obs.PublishedDate)
		requireFloatPtr(t, obs.YTDValue, 103682)
		requireFloatPtr(t, obs.YTDGrowth, 5.0)
		require.Len(t, obs.YTDSectors, 4)
	})

	t.Run("202211 tilde YTD and monthly sectors without YoY", func(t *testing.T) {
		doc := loadDoc(t, "release-202211.html")
		obs, err := parseRelease(doc, release{
			Period:        "202211",
			Title:         "1~11月全社会用电量同比增长3.5%",
			URL:           "https://www.nea.gov.cn/2022-12/15/c_1310684089.htm",
			PublishedDate: "2022-12-15",
		})
		require.NoError(t, err)
		requireFloatPtr(t, obs.Value, 6828)
		requireFloatPtr(t, obs.YoY, 0.4)
		requireFloatPtr(t, obs.YTDValue, 78588)
		requireFloatPtr(t, obs.YTDGrowth, 3.5)
		require.Len(t, obs.MonthlySectors, 4)
		requireFloatPtr(t, obs.MonthlySectors[0].Value, 88)
		require.Nil(t, obs.MonthlySectors[0].YoY)
		require.Len(t, obs.YTDSectors, 4)
		requireFloatPtr(t, obs.YTDSectors[0].YoY, 9.7)
	})

	t.Run("202106 introductory clause before total", func(t *testing.T) {
		doc := loadDoc(t, "release-202106.html")
		obs, err := parseRelease(doc, release{
			Period:        "202106",
			Title:         "6月份全社会用电量同比增长9.8%",
			URL:           "https://www.nea.gov.cn/2021-07/14/c_1310060966.htm",
			PublishedDate: "2021-07-14",
		})
		require.NoError(t, err)
		requireFloatPtr(t, obs.Value, 7033)
		requireFloatPtr(t, obs.YoY, 9.8)
		requireFloatPtr(t, obs.YTDValue, 39339)
		requireFloatPtr(t, obs.YTDGrowth, 16.2)
		require.Len(t, obs.MonthlySectors, 4)
		require.Len(t, obs.YTDSectors, 4)
	})

	t.Run("202002 COVID decline with both Feb monthly and Jan-Feb YTD", func(t *testing.T) {
		doc := loadDoc(t, "release-202002.html")
		obs, err := parseRelease(doc, release{
			Period:        "202002",
			Title:         "国家能源局发布2月份全社会用电量",
			URL:           "https://www.nea.gov.cn/2020-03/20/c_138898634.htm",
			PublishedDate: "2020-03-20",
		})
		require.NoError(t, err)
		require.Equal(t, "complete", obs.Status)
		requireFloatPtr(t, obs.Value, 4398)
		requireFloatPtr(t, obs.YoY, -10.1)
		requireFloatPtr(t, obs.YTDValue, 10203)
		requireFloatPtr(t, obs.YTDGrowth, -7.8)
		require.Len(t, obs.MonthlySectors, 4)
		requireFloatPtr(t, obs.MonthlySectors[2].YoY, -10)
		require.Len(t, obs.YTDSectors, 4)
		requireFloatPtr(t, obs.YTDSectors[1].YoY, -12)
	})

	t.Run("201606 omitted 全社会 prefix and appended HTML table ignored", func(t *testing.T) {
		doc := loadDoc(t, "release-201606.html")
		obs, err := parseRelease(doc, release{
			Period:        "201606",
			Title:         "国家能源局发布6月份全社会用电量",
			URL:           "https://www.nea.gov.cn/2016-07/15/c_135516219.htm",
			PublishedDate: "2016-07-15",
		})
		require.NoError(t, err)
		requireFloatPtr(t, obs.Value, 4925)
		requireFloatPtr(t, obs.YoY, 2.6)
		requireFloatPtr(t, obs.YTDValue, 27759)
		requireFloatPtr(t, obs.YTDGrowth, 2.7)
		require.Empty(t, obs.MonthlySectors)
		require.Len(t, obs.YTDSectors, 4)
	})

	t.Run("201111 earliest archive release", func(t *testing.T) {
		doc := loadDoc(t, "release-201111.html")
		obs, err := parseRelease(doc, release{
			Period:        "201111",
			Title:         "国家能源局发布11月份全社会用电量",
			URL:           "https://www.nea.gov.cn/2011-12/14/c_131306440.htm",
			PublishedDate: "2011-12-14",
		})
		require.NoError(t, err)
		require.Equal(t, "2011-12-14", obs.PublishedDate)
		require.Nil(t, obs.PublishedAt)
		requireFloatPtr(t, obs.Value, 3836)
		requireFloatPtr(t, obs.YoY, 9.91)
		requireFloatPtr(t, obs.YTDValue, 42835)
		requireFloatPtr(t, obs.YTDGrowth, 11.85)
		require.Empty(t, obs.MonthlySectors)
		require.Len(t, obs.YTDSectors, 4)
	})
}

func TestParseReleaseRejectsUnexpectedPatterns(t *testing.T) {
	wrap := func(title, pubDate, body string) *goquery.Document {
		html := `<!doctype html><html><head><meta name="ArticleTitle" content="` + title + `"><meta name="PubDate" content="` + pubDate + `"></head><body><span id="detailContent">` + body + `</span></body></html>`
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
		require.NoError(t, err)
		return doc
	}
	baseRel := release{Period: "202610", Title: "2026年1-10月份全社会用电量同比增长3.7%", URL: "https://www.nea.gov.cn/20261123/test/c.html", PublishedDate: "2026-11-23"}

	cases := []struct {
		name string
		doc  *goquery.Document
		want string
	}{
		{
			name: "unexpected unit trillion kWh",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量0.87万亿千瓦时，同比增长1.6%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "未预期",
		},
		{
			name: "missing YoY on monthly total",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，保持平稳。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "未预期",
		},
		{
			name: "wrong month number in body",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>9月份，全社会用电量8709亿千瓦时，同比增长1.6%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "未预期",
		},
		{
			name: "missing monthly sentence in regular month",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "缺少 10 月单月",
		},
		{
			name: "missing YTD sentence",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。</p>`),
			want: "缺少累计",
		},
		{
			name: "partial sector breakdown",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。第一产业用电量124亿千瓦时，同比增长3.3%；第二产业用电量5790亿千瓦时，同比增长1.8%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "不完整",
		},
		{
			name: "sector sum deviates from total",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。第一产业用电量124亿千瓦时，同比增长3.3%；第二产业用电量5000亿千瓦时，同比增长1.8%；第三产业用电量1714亿千瓦时，同比增长6.3%；城乡居民生活用电量1081亿千瓦时，同比下降6.4%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "偏差过大",
		},
		{
			name: "title period mismatch",
			doc:  wrap("2026年1-9月份全社会用电量同比增长3.9%", "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "不符",
		},
		{
			name: "date drift too large",
			doc:  wrap(baseRel.Title, "2026-09-01 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "相差过大",
		},
		{
			name: "duplicate monthly total",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。10月份，全社会用电量8710亿千瓦时，同比增长1.7%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "重复出现",
		},
		{
			name: "unexpected sector YoY unit",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。</p><p>第一产业用电量124亿千瓦时，同比增长3.3个百分点；第二产业用电量5790亿千瓦时，同比增长1.8%；第三产业用电量1714亿千瓦时，同比增长6.3%；城乡居民生活用电量1081亿千瓦时，同比下降6.4%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "同比句式未预期",
		},
		{
			name: "unexpected sector YoY phrasing",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。</p><p>第一产业用电量124亿千瓦时，同比增加约3%；第二产业用电量5790亿千瓦时，同比增长1.8%；第三产业用电量1714亿千瓦时，同比增长6.3%；城乡居民生活用电量1081亿千瓦时，同比下降6.4%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "同比句式未预期",
		},
		{
			name: "duplicate sector in separate paragraph",
			doc:  wrap(baseRel.Title, "2026-11-23 16:00:00", `<p>10月份，全社会用电量8709亿千瓦时，同比增长1.6%。</p><p>第一产业用电量124亿千瓦时，同比增长3.3%；第一产业用电量125亿千瓦时，同比增长3.4%；第二产业用电量5790亿千瓦时，同比增长1.8%；第三产业用电量1714亿千瓦时，同比增长6.3%；城乡居民生活用电量1081亿千瓦时，同比下降6.4%。</p><p>1-10月，全社会用电量累计89442亿千瓦时，同比增长3.7%。</p>`),
			want: "分产业用电量重复出现",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseRelease(tc.doc, baseRel)
			require.Error(t, err)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestElectricityConsumptionEndToEndWithFixtures(t *testing.T) {
	defer gock.Off()
	listHTML, err := os.ReadFile("testdata/list-ghs.htm")
	require.NoError(t, err)
	rel202512, err := os.ReadFile("testdata/release-202512.html")
	require.NoError(t, err)
	rel202602, err := os.ReadFile("testdata/release-202602.html")
	require.NoError(t, err)

	ghsJSON, err := json.Marshal(datasourceResponse{Datasource: []datasourceItem{
		{ShowTitle: "2026年1-2月份全社会用电量同比增长6.1%", PublishURL: "../../20260317/9d1ddd561f854bf096f88edc1bbf9a1d/c.html", PublishTime: "2026-03-17 11:24:49"},
		{ShowTitle: "2025年全社会用电量同比增长5.0%", PublishURL: "../../20260121/715f79826488476a9162da7c8bd77c80/c.html", PublishTime: "2026-01-21 10:00:00"},
		{ShowTitle: "无关新闻：全国用电负荷创历史新高", PublishURL: "../../20260710/other/c.html", PublishTime: "2026-07-10 10:00:00"},
	}})
	require.NoError(t, err)
	xwfbJSON, err := json.Marshal(datasourceResponse{Datasource: []datasourceItem{
		// 与规划司重复同一链接，但日期更早，应正常去重并保留较早日期。
		{ShowTitle: "2025年全社会用电量同比增长5.0%", PublishURL: "../20260121/715f79826488476a9162da7c8bd77c80/c.html", PublishTime: "2026-01-17 00:00:00"},
	}})
	require.NoError(t, err)

	gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/index.htm").Reply(200).BodyString(string(listHTML))
	gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/ds_99a01b29f9a24ab58f7d64b36489500e.json").Reply(200).BodyString(string(ghsJSON))
	gock.New("https://www.nea.gov.cn").Get("/xwfb/index.htm").Reply(200).BodyString(`<html><body><ul data="datasource:4f3484af7ea244e7ab18d094856c82a6" preview="ds_"></ul></body></html>`)
	gock.New("https://www.nea.gov.cn").Get("/xwfb/ds_4f3484af7ea244e7ab18d094856c82a6.json").Reply(200).BodyString(string(xwfbJSON))
	gock.New("https://www.nea.gov.cn").Get("/20260121/715f79826488476a9162da7c8bd77c80/c.html").Reply(200).BodyString(string(rel202512))
	gock.New("https://www.nea.gov.cn").Get("/20260317/9d1ddd561f854bf096f88edc1bbf9a1d/c.html").Reply(200).BodyString(string(rel202602))

	cacheDir := t.TempDir()
	client := NewClient(cacheDir)
	res, err := client.ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: "202512", End: "202602", Sectors: true})
	require.NoError(t, err)
	require.Len(t, res.Observations, 3)

	// 2025-12: 全年累计
	require.Equal(t, "202512", res.Observations[0].Period)
	require.Equal(t, "ytd-only", res.Observations[0].Status)
	require.Nil(t, res.Observations[0].Value)
	requireFloatPtr(t, res.Observations[0].YTDValue, 103682)

	// 2026-01: 1月不单独发布
	require.Equal(t, "202601", res.Observations[1].Period)
	require.Equal(t, "missing-release", res.Observations[1].Status)
	require.Nil(t, res.Observations[1].Value)
	require.Nil(t, res.Observations[1].YTDValue)
	require.Contains(t, res.Observations[1].Note, "1月不单独发布")

	// 2026-02: 1-2月合并
	require.Equal(t, "202602", res.Observations[2].Period)
	require.Equal(t, "ytd-only", res.Observations[2].Status)
	require.Nil(t, res.Observations[2].Value)
	requireFloatPtr(t, res.Observations[2].YTDValue, 16546)

	// 第二次调用应完全命中磁盘缓存，不再发起网络请求。
	res2, err := client.ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: "202512", End: "202602", Sectors: true})
	require.NoError(t, err)
	require.Len(t, res2.Observations, 3)
	require.True(t, gock.IsDone())
}

func TestRequestValidate(t *testing.T) {
	require.Error(t, (*ElectricityRequest)(nil).Validate())
	require.ErrorContains(t, (&ElectricityRequest{Begin: "2026-01", End: "202602"}).Validate(), "无效月份")
	require.ErrorContains(t, (&ElectricityRequest{Begin: "202605", End: "202602"}).Validate(), "不能晚于")
	require.ErrorContains(t, (&ElectricityRequest{Begin: "201110", End: "201112"}).Validate(), EarliestMonth)
	require.ErrorContains(t, (&ElectricityRequest{Begin: "202601", End: "209912"}).Validate(), "当前北京时间")
	require.NoError(t, (&ElectricityRequest{Begin: EarliestMonth, End: "202610"}).Validate())
}

func TestResolveRejectsExternalHost(t *testing.T) {
	c := NewClient("")
	_, err := c.resolve("https://www.nea.gov.cn/xwfb/index.htm", "https://example.com/evil.html")
	require.ErrorContains(t, err, "非国家能源局官方链接")
	got, err := c.resolve("https://www.nea.gov.cn/xwfb/index.htm", "http://www.nea.gov.cn/2024-11/20/c_1310787334.htm")
	require.NoError(t, err)
	require.Equal(t, "https://www.nea.gov.cn/2024-11/20/c_1310787334.htm", got)
}

func TestArchiveChannelsAndDiscoveryErrors(t *testing.T) {
	t.Run("loads archive channels when begin < 202301", func(t *testing.T) {
		defer gock.Off()
		rel201111, err := os.ReadFile("testdata/release-201111.html")
		require.NoError(t, err)
		emptyItem := `{"datasource":[{"showTitle":"无关动态","publishUrl":"/2020/other.htm","publishTime":"2020-01-01 00:00:00"}]}`
		zhsJSON := `{"datasource":[{"showTitle":"国家能源局发布11月份全社会用电量","publishUrl":"http://www.nea.gov.cn/2011-12/14/c_131306440.htm","publishTime":"2011-12-14 09:00:00"}]}`

		for _, ch := range []struct {
			page, ds, body string
		}{
			{"/sjzz/ghs/index.htm", "/sjzz/ghs/ds_1111.json", emptyItem},
			{"/xwfb/index.htm", "/xwfb/ds_2222.json", emptyItem},
			{"/news/jwzdt.htm", "/news/ds_3333.json", emptyItem},
			{"/sjzz/dls/index.htm", "/sjzz/dls/ds_4444.json", emptyItem},
			{"/policy/qt.htm", "/policy/ds_5555.json", emptyItem},
			{"/sjzz/zhs/index.htm", "/sjzz/zhs/ds_6666.json", zhsJSON},
		} {
			id := strings.TrimSuffix(strings.TrimPrefix(ch.ds[strings.LastIndex(ch.ds, "/")+1:], "ds_"), ".json")
			gock.New("https://www.nea.gov.cn").Get(ch.page).Reply(200).BodyString(`<html><body><ul data="datasource:` + id + `" preview="ds_"></ul></body></html>`)
			gock.New("https://www.nea.gov.cn").Get(ch.ds).Reply(200).BodyString(ch.body)
		}
		gock.New("https://www.nea.gov.cn").Get("/2011-12/14/c_131306440.htm").Reply(200).BodyString(string(rel201111))

		res, err := NewClient("").ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: "201111", End: "201111"})
		require.NoError(t, err)
		require.Len(t, res.Observations, 1)
		requireFloatPtr(t, res.Observations[0].Value, 3836)
		requireFloatPtr(t, res.Observations[0].YTDValue, 42835)
		require.True(t, gock.IsDone())
	})

	t.Run("conflicting URLs for same period fail loudly", func(t *testing.T) {
		defer gock.Off()
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/index.htm").Reply(200).BodyString(`<html><body><ul data="datasource:aaaa" preview="ds_"></ul></body></html>`)
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/ds_aaaa.json").Reply(200).BodyString(`{"datasource":[{"showTitle":"2026年1-10月份全社会用电量同比增长3.7%","publishUrl":"../../20261123/a/c.html","publishTime":"2026-11-23 16:00:00"}]}`)
		gock.New("https://www.nea.gov.cn").Get("/xwfb/index.htm").Reply(200).BodyString(`<html><body><ul data="datasource:bbbb" preview="ds_"></ul></body></html>`)
		gock.New("https://www.nea.gov.cn").Get("/xwfb/ds_bbbb.json").Reply(200).BodyString(`{"datasource":[{"showTitle":"2026年1-10月份全社会用电量同比增长3.7%","publishUrl":"../20261123/b/c.html","publishTime":"2026-11-23 16:00:00"}]}`)

		_, err := NewClient("").ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: "202610", End: "202610"})
		require.ErrorContains(t, err, "重复所属期")
	})

	t.Run("missing datasource attribute fails loudly", func(t *testing.T) {
		defer gock.Off()
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/index.htm").Reply(200).BodyString(`<html><body><ul></ul></body></html>`)
		_, err := NewClient("").ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: "202610", End: "202610"})
		require.ErrorContains(t, err, "缺少数据源标识")
	})

	t.Run("empty datasource JSON fails loudly", func(t *testing.T) {
		defer gock.Off()
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/index.htm").Reply(200).BodyString(`<html><body><ul data="datasource:aaaa" preview="ds_"></ul></body></html>`)
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/ds_aaaa.json").Reply(200).BodyString(`{"datasource":[]}`)
		_, err := NewClient("").ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: "202610", End: "202610"})
		require.ErrorContains(t, err, "栏目列表为空")
	})

	t.Run("primary channel unexpected release title fails loudly", func(t *testing.T) {
		defer gock.Off()
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/index.htm").Reply(200).BodyString(`<html><body><ul data="datasource:aaaa" preview="ds_"></ul></body></html>`)
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/ds_aaaa.json").Reply(200).BodyString(`{"datasource":[{"showTitle":"2026年11月份全社会用电量保持稳健走势","publishUrl":"../../20261220/x/c.html","publishTime":"2026-12-20 16:00:00"}]}`)
		_, err := NewClient("").ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: "202610", End: "202610"})
		require.ErrorContains(t, err, "未预期的全社会用电量标题")
	})
}

func TestLiveFullArchiveAudit(t *testing.T) {
	t.Skip("仅用于开发调试")
	client := NewClient("")
	res, err := client.ElectricityConsumption(context.Background(), &ElectricityRequest{Begin: EarliestMonth, End: "202610", Sectors: true})
	require.NoError(t, err)
	complete, ytdOnly, missing := 0, 0, 0
	for _, o := range res.Observations {
		switch o.Status {
		case "complete":
			complete++
		case "ytd-only":
			ytdOnly++
		case "missing-release":
			missing++
		}
	}
	t.Logf("total=%d complete=%d ytdOnly=%d missing=%d", len(res.Observations), complete, ytdOnly, missing)
}
