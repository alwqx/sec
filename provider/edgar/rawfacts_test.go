package edgar

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// mixedCompanyFacts 同时含 us-gaap、ifrs-full、dei、srt，Revenues 的 2023 年数在两份年报里出现（首次披露与重述）。
const mixedCompanyFacts = `{
  "cik": 1234,
  "entityName": "Mixed Corp",
  "facts": {
    "us-gaap": {
      "Revenues": {"label": "Revenues", "description": "Revenue", "units": {"USD": [
        {"start": "2024-01-01", "end": "2024-12-31", "val": 120, "fy": 2024, "fp": "FY", "form": "10-K", "filed": "2025-02-01", "accn": "0000001234-25-000001", "frame": "CY2024"},
        {"start": "2023-01-01", "end": "2023-12-31", "val": 105, "fy": 2024, "fp": "FY", "form": "10-K", "filed": "2025-02-01", "accn": "0000001234-25-000001", "frame": "CY2023"},
        {"start": "2023-01-01", "end": "2023-12-31", "val": 100, "fy": 2023, "fp": "FY", "form": "10-K", "filed": "2024-02-01", "accn": "0000001234-24-000001"}
      ]}},
      "EarningsPerShareBasic": {"label": "EPS Basic", "units": {"USD/shares": [
        {"start": "2024-01-01", "end": "2024-12-31", "val": 1.5, "fy": 2024, "fp": "FY", "form": "10-K", "filed": "2025-02-01", "accn": "0000001234-25-000001"}
      ]}}
    },
    "ifrs-full": {
      "Revenue": {"label": "Revenue", "units": {"EUR": [
        {"start": "2024-01-01", "end": "2024-12-31", "val": 99, "fy": 2024, "fp": "FY", "form": "10-K", "filed": "2025-02-01", "accn": "0000001234-25-000001"}
      ]}}
    },
    "dei": {
      "EntityCommonStockSharesOutstanding": {"label": "Entity Common Stock, Shares Outstanding", "units": {"shares": [
        {"end": "2025-01-20", "val": 1000, "fy": 2024, "fp": "FY", "form": "10-K", "filed": "2025-02-01", "accn": "0000001234-25-000001", "frame": "CY2024Q4I"}
      ]}}
    },
    "srt": {
      "ProductOrServiceRevenue": {"label": "SRT Revenue", "units": {"USD": [
        {"start": "2024-01-01", "end": "2024-12-31", "val": 7, "fy": 2024, "fp": "FY", "form": "10-K", "filed": "2025-02-01", "accn": "0000001234-25-000001"}
      ]}}
    }
  }
}`

const deiOnlyCompanyFacts = `{"cik": 99, "entityName": "Shell Co", "facts": {"dei": {
  "EntityPublicFloat": {"label": "Entity Public Float", "units": {"USD": [
    {"end": "2024-06-30", "val": 5000000, "fy": 2024, "fp": "FY", "form": "10-K", "filed": "2025-03-01", "accn": "0000000099-25-000001", "frame": "CY2024Q2I"}
  ]}}
}}}`

func TestParseRawFactsMixedTaxonomies(t *testing.T) {
	raw, err := ParseRawFacts(0, []byte(mixedCompanyFacts))
	require.NoError(t, err)
	require.Equal(t, 1234, raw.CIK, "cik 为 0 时用 JSON 中的 cik")
	require.Equal(t, "Mixed Corp", raw.EntityName)
	require.Len(t, raw.Facts, 7)
	require.True(t, slices.IsSortedFunc(raw.Facts, compareRawFacts))

	var taxonomies []string
	for _, f := range raw.Facts {
		if len(taxonomies) == 0 || taxonomies[len(taxonomies)-1] != f.Taxonomy {
			taxonomies = append(taxonomies, f.Taxonomy)
		}
	}
	require.Equal(t, []string{"dei", "ifrs-full", "srt", "us-gaap"}, taxonomies)

	// 2023 年收入的首次披露和重述都保留，按申报日排序。
	var rev2023 []RawFact
	for _, f := range raw.Facts {
		if f.Tag == "Revenues" && f.End == "2023-12-31" {
			rev2023 = append(rev2023, f)
		}
	}
	require.Equal(t, []RawFact{
		{Taxonomy: "us-gaap", Tag: "Revenues", Label: "Revenues", Unit: "USD", Start: "2023-01-01", End: "2023-12-31", Val: 100, FY: 2023, FP: "FY", Form: "10-K", Filed: "2024-02-01", Accn: "0000001234-24-000001"},
		{Taxonomy: "us-gaap", Tag: "Revenues", Label: "Revenues", Unit: "USD", Start: "2023-01-01", End: "2023-12-31", Val: 105, FY: 2024, FP: "FY", Form: "10-K", Filed: "2025-02-01", Accn: "0000001234-25-000001", Frame: "CY2023"},
	}, rev2023)

	dei := raw.Facts[0]
	require.Equal(t, "EntityCommonStockSharesOutstanding", dei.Tag)
	require.Equal(t, "Entity Common Stock, Shares Outstanding", dei.Label)
	require.Equal(t, "CY2024Q4I", dei.Frame)
	require.Empty(t, dei.Start)

	// 多次解析的顺序完全一致，不受 map 遍历顺序影响。
	for range 20 {
		again, err := ParseRawFacts(1234, []byte(mixedCompanyFacts))
		require.NoError(t, err)
		require.Equal(t, raw.Facts, again.Facts)
	}
}

func TestParseRawFactsSAPRestatements(t *testing.T) {
	body, err := os.ReadFile("testdata/sap_companyfacts.json")
	require.NoError(t, err)
	raw, err := ParseRawFacts(1000184, body)
	require.NoError(t, err)
	require.Equal(t, 1000184, raw.CIK)
	require.True(t, slices.IsSortedFunc(raw.Facts, compareRawFacts))

	var versions []RawFact
	total := 0
	for _, f := range raw.Facts {
		require.Equal(t, "ifrs-full", f.Taxonomy)
		total++
		if f.Tag == "Revenue" && f.Unit == "EUR" && f.Start == "2021-01-01" && f.End == "2021-12-31" {
			versions = append(versions, f)
		}
	}
	// 2021 年收入在 2022、2023、2024 年的 20-F 里各出现一次，2024 年的是重述数。
	require.GreaterOrEqual(t, len(versions), 3)
	require.Equal(t, 2021, versions[0].FY)
	require.Equal(t, float64(27842000000), versions[0].Val)
	require.Equal(t, "2022-03-03", versions[0].Filed)
	var restated bool
	for _, v := range versions {
		require.Equal(t, "20-F", v.Form)
		if v.FY == 2023 && v.Val == 26953000000 {
			restated = true
		}
	}
	require.True(t, restated)

	// ParseFacts 保留的 ifrs-full 数值与 RawFacts 一致：Facts.RawFacts 不合并重述。
	facts, err := ParseFacts(1000184, body)
	require.NoError(t, err)
	require.Equal(t, raw.Facts, facts.RawFacts())
	require.Equal(t, total, len(facts.RawFacts()))
}

func TestParseRawFactsDEIOnly(t *testing.T) {
	_, err := ParseFacts(99, []byte(deiOnlyCompanyFacts))
	require.ErrorIs(t, err, ErrNoXBRL, "ParseFacts 保持原有行为")

	raw, err := ParseRawFacts(99, []byte(deiOnlyCompanyFacts))
	require.NoError(t, err)
	require.Equal(t, []RawFact{{
		Taxonomy: "dei", Tag: "EntityPublicFloat", Label: "Entity Public Float", Unit: "USD",
		End: "2024-06-30", Val: 5000000, FY: 2024, FP: "FY", Form: "10-K", Filed: "2025-03-01", Accn: "0000000099-25-000001", Frame: "CY2024Q2I",
	}}, raw.Facts)

	raw, err = ParseRawFacts(5, []byte(`{"cik": 5, "entityName": "Empty", "facts": {}}`))
	require.NoError(t, err)
	require.Empty(t, raw.Facts)

	_, err = ParseRawFacts(5, []byte(`{"facts": [`))
	require.Error(t, err)
}

func TestFactsRawFactsKeepsStandardTaxonomyAndDEI(t *testing.T) {
	facts, err := ParseFacts(1234, []byte(mixedCompanyFacts))
	require.NoError(t, err)
	require.Equal(t, USGAAP, facts.Standard)
	got := facts.RawFacts()
	require.True(t, slices.IsSortedFunc(got, compareRawFacts))
	require.Len(t, got, 5, "us-gaap 4 条 + dei 1 条，不含 ifrs-full 和 srt")
	for _, f := range got {
		require.Contains(t, []string{"us-gaap", "dei"}, f.Taxonomy)
		require.NotEmpty(t, f.Label)
	}
	// 返回新切片：修改不影响下次调用。
	got[0].Val = -1
	require.NotEqual(t, float64(-1), facts.RawFacts()[0].Val)
}

func TestFactsRawFactsIncludesLegacyGAAP(t *testing.T) {
	body, err := os.ReadFile("testdata/toyota_companyfacts.json")
	require.NoError(t, err)
	facts, err := ParseFacts(1094517, body)
	require.NoError(t, err)
	require.Equal(t, IFRS, facts.Standard)
	require.NotNil(t, facts.legacy)
	seen := map[string]bool{}
	for _, f := range facts.RawFacts() {
		seen[f.Taxonomy] = true
	}
	require.True(t, seen["ifrs-full"])
	require.True(t, seen["us-gaap"])
}

const sampleCompanyConcept = `{"cik":320193,"taxonomy":"us-gaap","tag":"EarningsPerShareBasic","label":"Earnings Per Share, Basic","description":"The amount of net income per share.","entityName":"Apple Inc.","units":{"USD/shares":[
 {"start":"2023-10-01","end":"2024-09-28","val":6.11,"accn":"0000320193-24-000123","fy":2024,"fp":"FY","form":"10-K","filed":"2024-11-01","frame":"CY2024"},
 {"start":"2022-09-25","end":"2023-09-30","val":6.16,"accn":"0000320193-24-000123","fy":2024,"fp":"FY","form":"10-K","filed":"2024-11-01"},
 {"start":"2022-09-25","end":"2023-09-30","val":6.16,"accn":"0000320193-23-000106","fy":2023,"fp":"FY","form":"10-K","filed":"2023-11-03","frame":"CY2023"}
]}}`

func TestParseCompanyConcept(t *testing.T) {
	c, err := ParseCompanyConcept([]byte(sampleCompanyConcept))
	require.NoError(t, err)
	require.Equal(t, 320193, c.CIK)
	require.Equal(t, "Apple Inc.", c.EntityName)
	require.Equal(t, "us-gaap", c.Taxonomy)
	require.Equal(t, "EarningsPerShareBasic", c.Tag)
	require.Equal(t, "Earnings Per Share, Basic", c.Label)
	require.Equal(t, "The amount of net income per share.", c.Description)
	require.Len(t, c.Facts, 3)
	require.True(t, slices.IsSortedFunc(c.Facts, compareRawFacts))
	require.Equal(t, "2023-11-03", c.Facts[0].Filed)
	require.Equal(t, "CY2023", c.Facts[0].Frame)
	require.Equal(t, "USD/shares", c.Facts[0].Unit)
	require.Equal(t, "2024-11-01", c.Facts[1].Filed)

	for _, body := range []string{``, `not json`, `{}`, `{"taxonomy":"us-gaap"}`, `{"cik":"abc","taxonomy":"us-gaap","tag":"X"}`} {
		_, err := ParseCompanyConcept([]byte(body))
		require.Error(t, err, body)
	}
}

const sampleFrame = `{"taxonomy":"us-gaap","tag":"EarningsPerShareBasic","ccp":"CY2024","uom":"USD/shares","label":"Earnings Per Share, Basic","description":"EPS","pts":2,"data":[
 {"accn":"0000320193-24-000123","cik":320193,"entityName":"Apple Inc.","loc":"US-CA","start":"2023-10-01","end":"2024-09-28","val":6.11},
 {"accn":"0000789019-24-000001","cik":789019,"entityName":"MICROSOFT CORP","loc":"US-WA","start":"2023-07-01","end":"2024-06-30","val":11.86}
]}`

func TestParseFrame(t *testing.T) {
	f, err := ParseFrame([]byte(sampleFrame))
	require.NoError(t, err)
	require.Equal(t, "us-gaap", f.Taxonomy)
	require.Equal(t, "EarningsPerShareBasic", f.Tag)
	require.Equal(t, "CY2024", f.CCP)
	require.Equal(t, "USD/shares", f.UOM)
	require.Equal(t, "Earnings Per Share, Basic", f.Label)
	require.Equal(t, "EPS", f.Description)
	require.Equal(t, 2, f.Pts)
	require.Equal(t, []FrameEntry{
		{Accn: "0000320193-24-000123", CIK: 320193, EntityName: "Apple Inc.", Loc: "US-CA", Start: "2023-10-01", End: "2024-09-28", Val: 6.11},
		{Accn: "0000789019-24-000001", CIK: 789019, EntityName: "MICROSOFT CORP", Loc: "US-WA", Start: "2023-07-01", End: "2024-06-30", Val: 11.86},
	}, f.Data)

	for _, body := range []string{``, `[]`, `{}`, `{"taxonomy":"us-gaap","tag":"X","data":{}}`} {
		_, err := ParseFrame([]byte(body))
		require.Error(t, err, body)
	}
}

func TestFrameUnitAndPathSegment(t *testing.T) {
	for in, want := range map[string]string{
		"USD":            "USD",
		"shares":         "shares",
		"USD/shares":     "USD-per-shares",
		"USD-per-shares": "USD-per-shares",
		"EUR/shares":     "EUR-per-shares",
		"pure":           "pure",
	} {
		got, err := frameUnit(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "/", "USD/", "/shares", "USD/shares/x", "USD shares", "..", "USD\\shares", "USD?x", "USD#x", "US%2FD", "USD\n"} {
		_, err := frameUnit(in)
		require.Error(t, err, in)
	}
	for _, in := range []string{"", "us-gaap/x", "..", "a..b", " Revenues", "Rev\tenues", "Rev\x00", "a\\b"} {
		_, err := pathSegment("tag", in)
		require.Error(t, err, in)
	}
}

func TestClientRawFactsConceptAndFrames(t *testing.T) {
	defer gock.Off()
	home := isolateHome(t)
	c := &Client{Email: "me@example.org", AppName: "opensec/1.0", DisableDiskCache: true}
	ctx := context.Background()

	gock.New("https://data.sec.gov").
		Get("/api/xbrl/companyfacts/CIK0000001234.json").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).BodyString(mixedCompanyFacts)
	raw, err := c.RawCompanyFacts(ctx, 1234)
	require.NoError(t, err)
	require.Len(t, raw.Facts, 7)

	gock.New("https://data.sec.gov").
		Get("/api/xbrl/companyconcept/CIK0000320193/us-gaap/EarningsPerShareBasic.json").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).BodyString(sampleCompanyConcept)
	concept, err := c.CompanyConcept(ctx, 320193, "us-gaap", "EarningsPerShareBasic")
	require.NoError(t, err)
	require.Len(t, concept.Facts, 3)

	// USD/shares 在 frames 路径中写成 USD-per-shares。
	gock.New("https://data.sec.gov").
		Get("/api/xbrl/frames/us-gaap/EarningsPerShareBasic/USD-per-shares/CY2024.json").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).BodyString(sampleFrame)
	frame, err := c.Frames(ctx, "us-gaap", "EarningsPerShareBasic", "USD/shares", "CY2024")
	require.NoError(t, err)
	require.Len(t, frame.Data, 2)

	gock.New("https://data.sec.gov").
		Get("/api/xbrl/frames/us-gaap/AccountsPayableCurrent/USD/CY2019Q1I.json").
		Reply(200).BodyString(`{"taxonomy":"us-gaap","tag":"AccountsPayableCurrent","ccp":"CY2019Q1I","uom":"USD","pts":0,"data":[]}`)
	frame, err = c.Frames(ctx, "us-gaap", "AccountsPayableCurrent", "USD", "CY2019Q1I")
	require.NoError(t, err)
	require.Empty(t, frame.Data)
	require.Equal(t, "CY2019Q1I", frame.CCP)

	require.True(t, gock.IsDone())
	_, err = os.Stat(filepath.Join(home, ".sec"))
	require.ErrorIs(t, err, os.ErrNotExist, "DisableDiskCache 下不应触碰 ~/.sec")
}

func TestClientConceptAndFramesErrors(t *testing.T) {
	defer gock.Off()
	c := &Client{Email: "me@example.org", DisableDiskCache: true}
	ctx := context.Background()

	gock.New("https://data.sec.gov").
		Get("/api/xbrl/companyconcept/CIK0000320193/us-gaap/NoSuchTag.json").
		Reply(404)
	_, err := c.CompanyConcept(ctx, 320193, "us-gaap", "NoSuchTag")
	require.Error(t, err)
	var nf notFoundError
	require.ErrorAs(t, err, &nf)

	gock.New("https://data.sec.gov").
		Get("/api/xbrl/frames/us-gaap/Revenues/USD/CY2099.json").
		Reply(404)
	_, err = c.Frames(ctx, "us-gaap", "Revenues", "USD", "CY2099")
	require.ErrorAs(t, err, &nf)

	gock.New("https://data.sec.gov").
		Get("/api/xbrl/frames/us-gaap/Revenues/USD/CY2024.json").
		Reply(200).BodyString(`<html>oops</html>`)
	_, err = c.Frames(ctx, "us-gaap", "Revenues", "USD", "CY2024")
	require.ErrorContains(t, err, "格式无效")

	gock.New("https://data.sec.gov").
		Get("/api/xbrl/companyconcept/CIK0000000001/us-gaap/Revenues.json").
		Reply(200).BodyString(`{"broken":`)
	_, err = c.CompanyConcept(ctx, 1, "us-gaap", "Revenues")
	require.ErrorContains(t, err, "格式无效")
	require.True(t, gock.IsDone())

	// 参数校验在发请求之前失败。
	gock.CleanUnmatchedRequest()
	for _, call := range []func() error{
		func() error { _, err := c.RawCompanyFacts(ctx, 0); return err },
		func() error { _, err := c.CompanyConcept(ctx, -1, "us-gaap", "Revenues"); return err },
		func() error { _, err := c.CompanyConcept(ctx, 1, "", "Revenues"); return err },
		func() error { _, err := c.CompanyConcept(ctx, 1, "us-gaap", "../x"); return err },
		func() error { _, err := c.CompanyConcept(ctx, 1, "us gaap", "Revenues"); return err },
		func() error { _, err := c.Frames(ctx, "us-gaap", "Revenues", "", "CY2024"); return err },
		func() error { _, err := c.Frames(ctx, "us-gaap", "Revenues", "USD/shares/x", "CY2024"); return err },
		func() error { _, err := c.Frames(ctx, "us-gaap", "Revenues", "USD", ""); return err },
		func() error { _, err := c.Frames(ctx, "us-gaap", "Revenues", "USD", "2024"); return err },
		func() error { _, err := c.Frames(ctx, "us-gaap", "Revenues", "USD", "CY2024Q5"); return err },
		func() error { _, err := c.Frames(ctx, "us-gaap", "Rev/enues", "USD", "CY2024"); return err },
	} {
		require.Error(t, call())
	}
	require.False(t, gock.HasUnmatchedRequest())

	// ctx 已取消时不发请求。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = c.Frames(canceled, "us-gaap", "Revenues", "USD", "CY2024")
	require.ErrorIs(t, err, context.Canceled)
}

func TestRawFactsJSONFieldNames(t *testing.T) {
	// 确保导出字段带 snake_case JSON 标签，便于下游服务直接序列化。
	f := RawFact{Taxonomy: "dei", Tag: "X", Unit: "shares", End: "2024-01-01"}
	b, err := json.Marshal(f)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(b), `{"taxonomy":"dei","tag":"X","unit":"shares","end":"2024-01-01","val":0`))
}

func TestFlexCIK(t *testing.T) {
	padded := strings.Replace(mixedCompanyFacts, `"cik": 1234`, `"cik": "0000001234"`, 1)
	raw, err := ParseRawFacts(0, []byte(padded))
	require.NoError(t, err)
	require.Equal(t, 1234, raw.CIK)
	raw, err = ParseRawFacts(1234, []byte(padded))
	require.NoError(t, err)
	require.Equal(t, 1234, raw.CIK)
	require.Len(t, raw.Facts, 7)

	// 负数入参、JSON 没有 cik 时为 0，不保留负数。
	raw, err = ParseRawFacts(-5, []byte(`{"facts": {}}`))
	require.NoError(t, err)
	require.Equal(t, 0, raw.CIK)

	c, err := ParseCompanyConcept([]byte(strings.Replace(sampleCompanyConcept, `"cik":320193`, `"cik":"0000320193"`, 1)))
	require.NoError(t, err)
	require.Equal(t, 320193, c.CIK)

	f, err := ParseFrame([]byte(strings.Replace(sampleFrame, `"cik":320193`, `"cik":"0000320193"`, 1)))
	require.NoError(t, err)
	require.Equal(t, 320193, f.Data[0].CIK)

	for in, want := range map[string]int{`320193`: 320193, `"320193"`: 320193, `"0000320193"`: 320193, `null`: 0, `""`: 0, `0`: 0} {
		var got flexCIK
		require.NoError(t, json.Unmarshal([]byte(in), &got), in)
		require.Equal(t, want, int(got), in)
	}
	for _, in := range []string{`-1`, `"-1"`, `"abc"`, `1.5`, `"12a"`, `true`, `{}`, `"99999999999999999999999"`} {
		var got flexCIK
		require.Error(t, json.Unmarshal([]byte(in), &got), in)
	}
	_, err = ParseCompanyConcept([]byte(`{"cik":-1,"taxonomy":"us-gaap","tag":"X"}`))
	require.Error(t, err)
}

func TestPathSegmentRejectsDot(t *testing.T) {
	for _, in := range []string{".", ".."} {
		_, err := pathSegment("taxonomy", in)
		require.Error(t, err, in)
		_, err = frameUnit(in)
		require.Error(t, err, in)
	}
	got, err := pathSegment("tag", "a.b")
	require.NoError(t, err)
	require.Equal(t, "a.b", got)
}

func TestFactsRawFactsEmptyAndConcurrent(t *testing.T) {
	require.NotNil(t, (&Facts{}).RawFacts())
	require.Empty(t, (&Facts{}).RawFacts())

	facts, err := ParseFacts(1234, []byte(mixedCompanyFacts))
	require.NoError(t, err)
	want := facts.RawFacts()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := facts.RawFacts()
			got[0].Val = -1 // 修改自己的副本，不影响其他调用方
			_, _ = facts.Build(Income, false, 0), facts.SharesOutstanding()
		}()
	}
	wg.Wait()
	require.Equal(t, want, facts.RawFacts())
}

func TestWalkCompanyFactsZipRawWithParseRawFacts(t *testing.T) {
	files := map[string]string{
		"CIK0000001234.json": mixedCompanyFacts,
		"CIK0000000099.json": deiOnlyCompanyFacts,
	}
	data := buildTestZip(t, files, []string{"CIK0000001234.json", "CIK0000000099.json"})
	got := map[int]int{}
	err := WalkCompanyFactsZipRaw(context.Background(), bytes.NewReader(data), int64(len(data)), func(cik int, _ string, body []byte) error {
		raw, err := ParseRawFacts(cik, body)
		if err != nil {
			return err
		}
		got[raw.CIK] = len(raw.Facts)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, map[int]int{1234: 7, 99: 1}, got)
}
