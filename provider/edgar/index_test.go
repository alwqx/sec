package edgar

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const sampleFormIdx = "Description:           Daily Index of EDGAR Dissemination Feed by Form Type\r\n" +
	"Last Data Received:    March 15, 2026\r\n" +
	"Comments:              webmaster@sec.gov\r\n" +
	"Anonymous FTP:         ftp://ftp.sec.gov/edgar/\r\n" +
	"\r\n" +
	"Form Type   Company Name                                                  CIK         Date Filed  File Name\r\n" +
	"---------------------------------------------------------------------------------------------------------------------------------------------\r\n" +
	"10-K        Apple Inc.                                                    320193      2026-03-15  edgar/data/320193/0000320193-26-000026.txt\r\n" +
	"DEF 14A     BERKSHIRE HATHAWAY INC                                        1067983     20260315    edgar/data/1067983/0001067983-26-000001.txt\r\n" +
	"SCHEDULE 13D/A ACTIVIST VALUE PARTNERS LP                                 1234567     2026-03-15  edgar/data/1234567/0001234567-26-000009.txt\r\n" +
	"SCHEDULE 13D LONG HORIZON CAPITAL MANAGEMENT LP                           1234568     20260314    edgar/data/1234568/0001234568-26-000002.txt\r\n" +
	"8-K         THE EXTRAORDINARILY LONG NAMED INTERNATIONAL HOLDINGS AND CAPITAL MANAGEMENT CORP 732717 2026-03-15 edgar/data/732717/0000732717-26-000010.txt\r\n" +
	"4           AT&T INC. /DE/ 2025 SERIES A                                  732717      2026-03-15  edgar/data/732717/0000732717-26-000011.txt\r\n"

const sampleMasterIdx = `Description:           Master Index of EDGAR Dissemination Feed
Last Data Received:    December 31, 2025
Comments:              webmaster@sec.gov
Anonymous FTP:         ftp://ftp.sec.gov/edgar/

CIK|Company Name|Form Type|Date Filed|Filename
--------------------------------------------------------------------------------
320193|Apple Inc.|10-K|2025-11-03|edgar/data/320193/0000320193-25-000079.txt
1067983|BERKSHIRE HATHAWAY INC|SCHEDULE 13D/A|20251104|edgar/data/1067983/0001067983-25-000012.txt
999999|FOO | BAR HOLDINGS INC|DEF 14A|2025-11-05|edgar/data/999999/0000999999-25-000001.txt
`

func TestParseFormIndex(t *testing.T) {
	// 附带 UTF-8 BOM 验证兼容性。
	entries, err := ParseIndex(append([]byte{0xef, 0xbb, 0xbf}, []byte(sampleFormIdx)...))
	require.NoError(t, err)
	require.Len(t, entries, 6)

	require.Equal(t, IndexEntry{
		CIK:         320193,
		CompanyName: "Apple Inc.",
		Form:        "10-K",
		FilingDate:  "2026-03-15",
		FileName:    "edgar/data/320193/0000320193-26-000026.txt",
		Accession:   "0000320193-26-000026",
		URL:         "https://www.sec.gov/Archives/edgar/data/320193/0000320193-26-000026.txt",
		IndexURL:    "https://www.sec.gov/Archives/edgar/data/320193/000032019326000026/0000320193-26-000026-index.htm",
	}, entries[0])

	// 带空格表单 + YYYYMMDD 历史日期格式。
	require.Equal(t, "DEF 14A", entries[1].Form)
	require.Equal(t, "BERKSHIRE HATHAWAY INC", entries[1].CompanyName)
	require.Equal(t, 1067983, entries[1].CIK)
	require.Equal(t, "2026-03-15", entries[1].FilingDate)

	// 超出 12 列宽的 SCHEDULE 13D/A（14 字符）。
	require.Equal(t, "SCHEDULE 13D/A", entries[2].Form)
	require.Equal(t, "ACTIVIST VALUE PARTNERS LP", entries[2].CompanyName)
	require.Equal(t, 1234567, entries[2].CIK)
	require.Equal(t, "2026-03-15", entries[2].FilingDate)

	// 恰好 12 字符的 SCHEDULE 13D + YYYYMMDD 日期。
	require.Equal(t, "SCHEDULE 13D", entries[3].Form)
	require.Equal(t, "LONG HORIZON CAPITAL MANAGEMENT LP", entries[3].CompanyName)
	require.Equal(t, "2026-03-14", entries[3].FilingDate)

	// 超长公司名溢出 CIK 列宽。
	require.Equal(t, "8-K", entries[4].Form)
	require.Equal(t, "THE EXTRAORDINARILY LONG NAMED INTERNATIONAL HOLDINGS AND CAPITAL MANAGEMENT CORP", entries[4].CompanyName)
	require.Equal(t, 732717, entries[4].CIK)
	require.Equal(t, "0000732717-26-000010", entries[4].Accession)

	// 含特殊符号与年份数字的公司名。
	require.Equal(t, "4", entries[5].Form)
	require.Equal(t, "AT&T INC. /DE/ 2025 SERIES A", entries[5].CompanyName)
}

func TestParseFormIndexDynamicHeaderWidth(t *testing.T) {
	// 验证不写死 12 列宽：表头更宽时动态适配。
	custom := strings.Join([]string{
		"Form Type         Company Name                       CIK      Date Filed  File Name",
		"----------------------------------------------------------------------------------------------------------",
		"SCHEDULE 13G/A    EXAMPLE GLOBAL INVESTORS LLC       320193   2026-02-01  edgar/data/320193/0000320193-26-000001.txt",
	}, "\n")
	entries, err := ParseIndex([]byte(custom))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "SCHEDULE 13G/A", entries[0].Form)
	require.Equal(t, "EXAMPLE GLOBAL INVESTORS LLC", entries[0].CompanyName)
	require.Equal(t, "2026-02-01", entries[0].FilingDate)
}

func TestParseFormIndexWrappedHeader(t *testing.T) {
	// 2026-12-22 真实 form.idx 片段：表头折成两行（"Form Type ... CIK" 与 "Date Filed  File Name"），
	// 数据行 Company Name 实际从第 17 列开始，与表头第 12 列不一致。
	data, err := os.ReadFile(filepath.Join("testdata", "form.20261222.idx"))
	require.NoError(t, err)
	entries, err := ParseIndex(data)
	require.NoError(t, err)
	require.Len(t, entries, 13)

	require.Equal(t, IndexEntry{
		CIK:         2170891,
		CompanyName: "BLAQclouds Global Technology, Inc.",
		Form:        "1-A",
		FilingDate:  "2026-12-22",
		FileName:    "edgar/data/2170891/0001683168-26-009733.txt",
		Accession:   "0001683168-26-009733",
		URL:         "https://www.sec.gov/Archives/edgar/data/2170891/0001683168-26-009733.txt",
		IndexURL:    "https://www.sec.gov/Archives/edgar/data/2170891/000168316826009733/0001683168-26-009733-index.htm",
	}, entries[0])

	byForm := map[string]IndexEntry{}
	for _, e := range entries {
		require.Equal(t, "2026-12-22", e.FilingDate)
		byForm[e.Form] = e
	}
	require.Equal(t, "MODE MOBILE, INC.", byForm["1-A POS"].CompanyName)
	require.Equal(t, "Sagard Private Income Fund Inc.", byForm["10-12G/A"].CompanyName)
	require.Equal(t, 70858, byForm["424B2"].CIK)
	require.Equal(t, "ATMOS ENERGY CORP", byForm["DEF 14A"].CompanyName)
	require.Equal(t, "ADVENT INTERNATIONAL, L.P.", byForm["SCHEDULE 13D/A"].CompanyName)
	require.Equal(t, "BOSTON OMAHA Corp", byForm["SCHEDULE 13G"].CompanyName)
	require.Equal(t, "BrandywineGLOBAL-Global Income Opportunities Fund Inc", byForm["SCHEDULE 13G/A"].CompanyName)
	require.Equal(t, 1504545, byForm["SCHEDULE 13G/A"].CIK)
}

func TestParseFormIndexWrappedHeaderRequiresFormType(t *testing.T) {
	// 只有 "Date Filed  File Name" 而上一行不是 Form Type 表头时仍应报错，不能误拼接说明行。
	bad := "Anonymous FTP:         ftp://ftp.sec.gov/edgar/\n      Date Filed  File Name\n----------\n"
	_, err := ParseIndex([]byte(bad))
	require.ErrorContains(t, err, "表头格式无效")
}

func TestParseMasterIndex(t *testing.T) {
	entries, err := ParseIndex([]byte(sampleMasterIdx))
	require.NoError(t, err)
	require.Len(t, entries, 3)

	require.Equal(t, IndexEntry{
		CIK:         320193,
		CompanyName: "Apple Inc.",
		Form:        "10-K",
		FilingDate:  "2025-11-03",
		FileName:    "edgar/data/320193/0000320193-25-000079.txt",
		Accession:   "0000320193-25-000079",
		URL:         "https://www.sec.gov/Archives/edgar/data/320193/0000320193-25-000079.txt",
		IndexURL:    "https://www.sec.gov/Archives/edgar/data/320193/000032019325000079/0000320193-25-000079-index.htm",
	}, entries[0])

	require.Equal(t, "SCHEDULE 13D/A", entries[1].Form)
	require.Equal(t, "2025-11-04", entries[1].FilingDate)
	require.Equal(t, "FOO | BAR HOLDINGS INC", entries[2].CompanyName)
	require.Equal(t, "DEF 14A", entries[2].Form)

	// 兼容每日索引中 File Name 带空格的表头写法。
	dailyMaster := "CIK|Company Name|Form Type|Date Filed|File Name\n--------\n320193|Apple Inc.|8-K|20260401|edgar/data/320193/0000320193-26-000030.txt\n"
	entries, err = ParseIndex([]byte(dailyMaster))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "2026-04-01", entries[0].FilingDate)
}

func TestParseIndexEmptyAndInvalid(t *testing.T) {
	// 有表头和分隔线但无数据行时返回空切片。
	emptyIdx := "Form Type   Company Name   CIK   Date Filed  File Name\n--------------------------------------------------\n\n"
	entries, err := ParseIndex([]byte(emptyIdx))
	require.NoError(t, err)
	require.Empty(t, entries)

	for _, tc := range []struct {
		name string
		body string
	}{
		{"missing_separator", "<html><body>error</body></html>"},
		{"bad_form_header", "ColA   ColB   ColC\n------------------\n1 2 3\n"},
		{"bad_master_header", "A|B|C|D|E\n---------\n1|x|10-K|2026-01-01|edgar/data/1/a.txt\n"},
		{"bad_date", "CIK|Company Name|Form Type|Date Filed|Filename\n---------\n320193|Apple|10-K|2026-99-99|edgar/data/320193/a.txt\n"},
		{"bad_cik", "CIK|Company Name|Form Type|Date Filed|Filename\n---------\nabc|Apple|10-K|2026-01-02|edgar/data/320193/a.txt\n"},
		{"path_traversal", "CIK|Company Name|Form Type|Date Filed|Filename\n---------\n320193|Apple|10-K|2026-01-02|edgar/data/../secret.txt\n"},
		{"trailing_slash_path", "CIK|Company Name|Form Type|Date Filed|Filename\n---------\n320193|Apple|10-K|2026-01-02|edgar/data/320193/\n"},
		{"master_too_few_cols", "CIK|Company Name|Form Type|Date Filed|Filename\n---------\n320193|Apple|10-K\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseIndex([]byte(tc.body))
			require.Error(t, err)
		})
	}
}

func TestClientDailyIndexAndFullIndex(t *testing.T) {
	defer gock.Off()
	home := isolateHome(t)

	c := &Client{Email: "me@example.org", AppName: "opensec/1.0", DisableDiskCache: true}

	// QTR1: March 15 -> /daily-index/2026/QTR1/form.20260315.idx
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/2026/QTR1/form.20260315.idx").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).
		BodyString(sampleFormIdx)
	entries, err := c.DailyIndex(context.Background(), time.Date(2026, 3, 15, 18, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Len(t, entries, 6)
	require.Equal(t, 320193, entries[0].CIK)

	// QTR4: December 31 -> /daily-index/2025/QTR4/form.20251231.idx
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/2025/QTR4/form.20251231.idx").
		Reply(200).
		BodyString(sampleMasterIdx)
	entries, err = c.DailyIndex(context.Background(), time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Len(t, entries, 3)

	// FullIndex QTR2
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/full-index/2025/QTR2/form.idx").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).
		BodyString(sampleFormIdx)
	entries, err = c.FullIndex(context.Background(), 2025, 2)
	require.NoError(t, err)
	require.Len(t, entries, 6)

	require.True(t, gock.IsDone())
	_, err = os.Stat(filepath.Join(home, ".sec"))
	require.ErrorIs(t, err, os.ErrNotExist, "DisableDiskCache 下不应触碰 ~/.sec")
}

func TestClientIndexErrorsAndHolidayNotFound(t *testing.T) {
	defer gock.Off()
	c := &Client{Email: "me@example.org", DisableDiskCache: true}

	// 1. 节假日 HTTP 404 -> ErrIndexNotFound。
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/2026/QTR1/form.20260101.idx").
		Reply(404).
		BodyString("Not Found")
	_, err := c.DailyIndex(context.Background(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	require.ErrorIs(t, err, ErrIndexNotFound)

	// 2. 周末/未生成索引时底层对象存储返回 HTTP 403 + XML AccessDenied / NoSuchKey -> ErrIndexNotFound。
	s3Denied := `<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>Access Denied</Message><RequestId>ABC</RequestId></Error>`
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/2026/QTR1/form.20260103.idx").
		Reply(403).
		BodyString(s3Denied)
	_, err = c.DailyIndex(context.Background(), time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC))
	require.ErrorIs(t, err, ErrIndexNotFound)
	require.ErrorContains(t, err, "AccessDenied")

	s3NoSuchKey := `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/2026/QTR1/form.20260104.idx").
		Reply(403).
		BodyString(s3NoSuchKey)
	_, err = c.DailyIndex(context.Background(), time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC))
	require.ErrorIs(t, err, ErrIndexNotFound)
	require.ErrorContains(t, err, "NoSuchKey")

	// 3. 联系邮箱无效导致的 Akamai HTML 403 -> 不得误判为 ErrIndexNotFound。
	akamai403 := `<!DOCTYPE html><html><head><title>SEC.gov | Request Rate Threshold Exceeded</title></head><body>Your Request Originates from an Undeclared Automated Tool</body></html>`
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/2026/QTR1/form.20260105.idx").
		Reply(403).
		BodyString(akamai403)
	_, err = c.DailyIndex(context.Background(), time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC))
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrIndexNotFound)
	require.ErrorContains(t, err, "me@example.org")

	// 4. 非法 quarter / year / 零值日期参数校验（不发 HTTP 请求）。
	_, err = c.DailyIndex(context.Background(), time.Time{})
	require.ErrorContains(t, err, "日期不能为空")
	for _, q := range []int{-1, 0, 5} {
		_, err = c.FullIndex(context.Background(), 2026, q)
		require.ErrorContains(t, err, "季度无效")
	}
	for _, y := range []int{0, 1992, 10000} {
		_, err = c.FullIndex(context.Background(), y, 1)
		require.ErrorContains(t, err, "年份无效")
	}

	// 5. 超过体积上限保护。
	origLimit := maxIndexBytes
	maxIndexBytes = 64
	t.Cleanup(func() { maxIndexBytes = origLimit })
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/full-index/2026/QTR1/form.idx").
		Reply(200).
		BodyString(sampleFormIdx)
	_, err = c.FullIndex(context.Background(), 2026, 1)
	require.ErrorIs(t, err, errTooLarge)

	// 6. ctx 已取消。
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.FullIndex(canceled, 2026, 1)
	require.ErrorIs(t, err, context.Canceled)

	require.True(t, gock.IsDone())
}
