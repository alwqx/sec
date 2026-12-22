package edgar

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func buildTestZip(t *testing.T, files map[string]string, order []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range order {
		if name[len(name)-1] == '/' {
			_, err := zw.Create(name)
			require.NoError(t, err)
			continue
		}
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(files[name]))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

const sampleGAAPFactsJSON = `{
	"cik": 320193,
	"entityName": "Apple Inc.",
	"facts": {
		"us-gaap": {
			"Revenues": {
				"units": {
					"USD": [
						{"start": "2024-09-29", "end": "2025-09-27", "val": 400000000000, "fp": "FY", "form": "10-K", "filed": "2025-10-31", "accn": "0000320193-25-000079"}
					]
				}
			}
		}
	}
}`

const sampleDEIOnlyFactsJSON = `{
	"cik": 999001,
	"entityName": "Shell Corp",
	"facts": {
		"dei": {
			"EntityCommonStockSharesOutstanding": {
				"units": {
					"shares": [
						{"end": "2025-12-31", "val": 1000000, "fp": "FY", "form": "10-K", "filed": "2026-02-01", "accn": "0000999001-26-000001"}
					]
				}
			}
		}
	}
}`

func TestWalkSubmissionsZipMainAndHistoryPages(t *testing.T) {
	zipBytes := buildTestZip(t, map[string]string{
		"README.txt":                         "ignored text file",
		"__MACOSX/CIK0000320193.json":        "ignored macos metadata",
		".hidden.json":                       "ignored dotfile",
		"CIK0000320193.json":                 submissionsBody,
		"CIK0000320193-submissions-001.json": olderBody,
		"nested/CIK0001067983.json":          `{"cik":"1067983","name":"BERKSHIRE HATHAWAY INC","filings":{"recent":{"accessionNumber":["0001067983-26-000001"],"filingDate":["2026-02-28"],"acceptanceDateTime":["2026-02-28T13:01:00.000Z"],"form":["10-K"]}}}`,
		"other.json":                         `{"ignored":true}`,
	}, []string{
		"nested/",
		"README.txt",
		"__MACOSX/CIK0000320193.json",
		".hidden.json",
		"CIK0000320193.json",
		"CIK0000320193-submissions-001.json",
		"nested/CIK0001067983.json",
		"other.json",
	})

	var got []SubmissionsZipEntry
	err := WalkSubmissionsZip(context.Background(), bytes.NewReader(zipBytes), int64(len(zipBytes)), func(e SubmissionsZipEntry) error {
		got = append(got, e)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, got, 3)

	// 1. 主文件 CIK0000320193.json
	require.Equal(t, 320193, got[0].CIK)
	require.Equal(t, "CIK0000320193.json", got[0].FileName)
	require.False(t, got[0].Page)
	require.NotNil(t, got[0].Profile)
	require.Equal(t, "Apple Inc.", got[0].Profile.Name)
	require.Len(t, got[0].Filings, 4)
	require.Equal(t, "2026-11-03T22:01:15.000Z", got[0].Filings[0].AcceptanceDateTime)

	// 2. 历史分页文件 CIK0000320193-submissions-001.json
	require.Equal(t, 320193, got[1].CIK)
	require.Equal(t, "CIK0000320193-submissions-001.json", got[1].FileName)
	require.True(t, got[1].Page)
	require.Nil(t, got[1].Profile)
	require.Len(t, got[1].Filings, 1)
	require.Equal(t, "0001104659-05-058421", got[1].Filings[0].Accession)
	require.Equal(t, "2005-12-01T16:45:02.000Z", got[1].Filings[0].AcceptanceDateTime)

	// 3. 子目录中的主文件
	require.Equal(t, 1067983, got[2].CIK)
	require.Equal(t, "BERKSHIRE HATHAWAY INC", got[2].Profile.Name)
	require.Len(t, got[2].Filings, 1)

	// 验证本地文件路径便捷封装。
	zipPath := filepath.Join(t.TempDir(), "submissions.zip")
	require.NoError(t, os.WriteFile(zipPath, zipBytes, 0600))
	count := 0
	err = WalkSubmissionsZipFile(context.Background(), zipPath, func(e SubmissionsZipEntry) error {
		count++
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 3, count)
}

func TestWalkSubmissionsZipAbortCancelAndLimit(t *testing.T) {
	zipBytes := buildTestZip(t, map[string]string{
		"CIK0000320193.json":                 submissionsBody,
		"CIK0000320193-submissions-001.json": olderBody,
	}, []string{
		"CIK0000320193.json",
		"CIK0000320193-submissions-001.json",
	})

	// 1. 回调返回错误时立即终止。
	stopErr := errors.New("stop early")
	calls := 0
	err := WalkSubmissionsZip(context.Background(), bytes.NewReader(zipBytes), int64(len(zipBytes)), func(e SubmissionsZipEntry) error {
		calls++
		return stopErr
	})
	require.ErrorIs(t, err, stopErr)
	require.Equal(t, 1, calls)

	// 2. 遍历中途取消 ctx。
	ctx, cancel := context.WithCancel(context.Background())
	calls = 0
	err = WalkSubmissionsZip(ctx, bytes.NewReader(zipBytes), int64(len(zipBytes)), func(e SubmissionsZipEntry) error {
		calls++
		cancel()
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, calls)

	// 3. 启动前已取消 ctx。
	err = WalkSubmissionsZip(ctx, bytes.NewReader(zipBytes), int64(len(zipBytes)), func(e SubmissionsZipEntry) error {
		t.Fatal("已取消的 ctx 不应进入回调")
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)

	// 4. 单条目超过体积上限保护。
	origLimit := maxBulkEntryBytes
	maxBulkEntryBytes = 64
	t.Cleanup(func() { maxBulkEntryBytes = origLimit })
	err = WalkSubmissionsZip(context.Background(), bytes.NewReader(zipBytes), int64(len(zipBytes)), func(e SubmissionsZipEntry) error {
		return nil
	})
	require.ErrorIs(t, err, errTooLarge)
}

func TestWalkCompanyFactsZipAndRaw(t *testing.T) {
	zipBytes := buildTestZip(t, map[string]string{
		"README.txt":         "ignored",
		"CIK0000999001.json": sampleDEIOnlyFactsJSON, // 无 US GAAP/IFRS -> ErrNoXBRL，应跳过
		"CIK0000320193.json": sampleGAAPFactsJSON,
	}, []string{
		"README.txt",
		"CIK0000999001.json",
		"CIK0000320193.json",
	})

	// WalkCompanyFactsZip 跳过 ErrNoXBRL 而不中断遍历。
	var parsedCIKs []int
	var parsedNames []string
	err := WalkCompanyFactsZip(context.Background(), bytes.NewReader(zipBytes), int64(len(zipBytes)), func(cik int, facts *Facts) error {
		parsedCIKs = append(parsedCIKs, cik)
		parsedNames = append(parsedNames, facts.Name)
		require.Equal(t, USGAAP, facts.Standard)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []int{320193}, parsedCIKs)
	require.Equal(t, []string{"Apple Inc."}, parsedNames)

	// WalkCompanyFactsZipRaw 保留原始字节（含仅有 dei 的公司，供 Stage 2 ParseRawFacts 复用）。
	var rawCIKs []int
	err = WalkCompanyFactsZipRaw(context.Background(), bytes.NewReader(zipBytes), int64(len(zipBytes)), func(cik int, fileName string, body []byte) error {
		rawCIKs = append(rawCIKs, cik)
		require.NotEmpty(t, body)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []int{999001, 320193}, rawCIKs)

	// 本地文件路径封装 + 中途取消。
	zipPath := filepath.Join(t.TempDir(), "companyfacts.zip")
	require.NoError(t, os.WriteFile(zipPath, zipBytes, 0600))
	gotFile := 0
	err = WalkCompanyFactsZipFile(context.Background(), zipPath, func(cik int, facts *Facts) error {
		gotFile++
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, gotFile)

	ctx, cancel := context.WithCancel(context.Background())
	rawCalls := 0
	err = WalkCompanyFactsZipFileRaw(ctx, zipPath, func(cik int, fileName string, body []byte) error {
		rawCalls++
		cancel()
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, rawCalls)
}

func TestDownloadBulkZipStreaming(t *testing.T) {
	defer gock.Off()
	home := isolateHome(t)

	subZip := buildTestZip(t, map[string]string{
		"CIK0000320193.json": submissionsBody,
	}, []string{"CIK0000320193.json"})
	factsZip := buildTestZip(t, map[string]string{
		"CIK0000320193.json": sampleGAAPFactsJSON,
	}, []string{"CIK0000320193.json"})

	c := &Client{Email: "me@example.org", AppName: "opensec/2.0", DisableDiskCache: true}

	// 1. 流式下载 submissions.zip 到 io.Writer。
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/bulkdata/submissions.zip").
		MatchHeader("User-Agent", `^opensec/2\.0 me@example\.org$`).
		Reply(200).
		Body(bytes.NewReader(subZip))
	var out bytes.Buffer
	n, err := c.DownloadSubmissionsZip(context.Background(), &out)
	require.NoError(t, err)
	require.Equal(t, int64(len(subZip)), n)
	require.Equal(t, subZip, out.Bytes())

	// 2. 流式下载 companyfacts.zip 到目标文件路径并可直接遍历。
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/bulkdata/companyfacts.zip").
		MatchHeader("User-Agent", `^opensec/2\.0 me@example\.org$`).
		Reply(200).
		Body(bytes.NewReader(factsZip))
	dstDir := t.TempDir()
	dstPath := filepath.Join(dstDir, "companyfacts.zip")
	n, err = c.DownloadCompanyFactsZipFile(context.Background(), dstPath)
	require.NoError(t, err)
	require.Equal(t, int64(len(factsZip)), n)

	var got []int
	err = WalkCompanyFactsZipFile(context.Background(), dstPath, func(cik int, facts *Facts) error {
		got = append(got, cik)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []int{320193}, got)

	// 3. HTTP 403 / ctx 取消不留下临时文件，且绝不触碰 ~/.sec。
	gock.New("https://www.sec.gov").
		Get("/Archives/edgar/daily-index/bulkdata/submissions.zip").
		Reply(403)
	failPath := filepath.Join(dstDir, "failed.zip")
	_, err = c.DownloadSubmissionsZipFile(context.Background(), failPath)
	require.ErrorContains(t, err, "me@example.org")
	_, statErr := os.Stat(failPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.DownloadCompanyFactsZip(canceled, &out)
	require.ErrorIs(t, err, context.Canceled)

	require.True(t, gock.IsDone())
	_, err = os.Stat(filepath.Join(home, ".sec"))
	require.ErrorIs(t, err, os.ErrNotExist, "DisableDiskCache 下不应创建 ~/.sec")
}
