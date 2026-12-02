package bls

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// philadelphiafed-employ-releases.xlsx 为2026-12-01从费城联储RTDSM下载的真实档案（更新于2026-11-09）。
func releasesFixture(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/philadelphiafed-employ-releases.xlsx")
	require.NoError(t, err)
	return raw
}

func TestParsePayrollReleases(t *testing.T) {
	archive, err := parsePayrollReleases(releasesFixture(t))
	require.NoError(t, err)
	require.Equal(t, "November 9, 2026", archive.UpdatedText)
	require.NotNil(t, archive.Updated)
	require.Len(t, archive.Values, 744)
	first := archive.Values["196411"]
	require.Equal(t, 418.0, *first.First)
	require.Equal(t, 489.0, *first.Second)
	require.Equal(t, 496.0, *first.Third)
	require.Equal(t, 425.0, *first.MostRecent)

	sep := archive.Values["202609"]
	require.Equal(t, 29.0, *sep.First)
	require.Equal(t, 60.0, *sep.Second)
	require.Nil(t, sep.Third, "第三次尚未公布")
	require.Equal(t, "#N/A", sep.RawThird)

	// 停摆期受影响的公布按档案原样保留缺失，不以其他版本补值。
	oct := archive.Values["202510"]
	require.Nil(t, oct.First)
	require.Nil(t, oct.Second)
	require.Nil(t, oct.Third)
	require.Equal(t, -140.0, *oct.MostRecent)
	aug := archive.Values["202508"]
	require.Equal(t, 22.0, *aug.First)
	require.Nil(t, aug.Second)

	oct26 := archive.Values["202610"]
	require.Equal(t, 165.0, *oct26.First)
	require.Nil(t, oct26.Second)
}

// rewriteXLSX 替换共享字符串中的文本，用于构造列含义或单位不符的档案。
func rewriteXLSX(t *testing.T, raw []byte, old, replacement string) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, file := range reader.File {
		src, err := file.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(src)
		require.NoError(t, err)
		src.Close()
		if file.Name == "xl/sharedStrings.xml" {
			require.Contains(t, string(data), old)
			data = []byte(strings.ReplaceAll(string(data), old, replacement))
		}
		dst, err := writer.Create(file.Name)
		require.NoError(t, err)
		_, err = dst.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return out.Bytes()
}

func TestParsePayrollReleasesRejectsUnexpectedLayout(t *testing.T) {
	raw := releasesFixture(t)
	_, err := parsePayrollReleases(rewriteXLSX(t, raw, "Most_Recent", "Latest"))
	require.ErrorContains(t, err, "列含义")
	_, err = parsePayrollReleases(rewriteXLSX(t, raw, "Unit of Measurement: M/M Change (Thousands of Employees, Seasonally Adjusted)", "Unit of Measurement: M/M Growth"))
	require.ErrorContains(t, err, "单位")
	_, err = parsePayrollReleases(rewriteXLSX(t, raw, "Variable ID: EMPLOY", "Variable ID: HOURS"))
	require.ErrorContains(t, err, "变量")
	_, err = parsePayrollReleases([]byte("<html>error</html>"))
	require.Error(t, err)
}

// payrollSampleFrom 只保留不早于first年的BLS样本，与按开始月份前一月计算的查询批次一致。
func payrollSampleFrom(t *testing.T, first string) []byte {
	t.Helper()
	var response rawResponse
	require.NoError(t, json.Unmarshal(sample(t, "payrolls-2024-2026"), &response))
	points := response.Results.Series[0].Data[:0]
	for _, point := range response.Results.Series[0].Data {
		if point.Year >= first {
			points = append(points, point)
		}
	}
	response.Results.Series[0].Data = points
	raw, err := json.Marshal(response)
	require.NoError(t, err)
	return raw
}

func TestPayrollsWithOfficialReleases(t *testing.T) {
	bl := payrollSampleFrom(t, "2025")
	blsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(bl) }))
	defer blsServer.Close()
	var hits atomic.Int32
	workbook := releasesFixture(t)
	releaseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(workbook)
	}))
	defer releaseServer.Close()
	client := NewClient(t.TempDir())
	client.endpoint, client.releasesEndpoint = blsServer.URL, releaseServer.URL
	req := &PayrollRequest{Begin: "202508", End: "202609", Releases: true}
	got, err := client.Payrolls(context.Background(), req)
	require.NoError(t, err)
	require.True(t, got.ReleasesRequested)
	require.False(t, got.OfficialVintageArchiveAvailable, "公布值档案不等于BLS岗位水平版本档案")
	require.Equal(t, releaseServer.URL, got.ReleasesSource)
	require.Equal(t, "196411", got.ReleasesFirstPeriod)
	require.Equal(t, "202610", got.ReleasesLastPeriod)
	require.Equal(t, "2026-11-09", got.ReleasesUpdated)
	require.NotNil(t, got.ReleasesFetchedAt)
	require.Nil(t, got.PublishedAt)
	last := got.Observations[len(got.Observations)-1]
	require.Equal(t, "202609", last.Period)
	require.Equal(t, 29.0, *last.Change, "BLS当前值")
	require.Equal(t, 29.0, *last.OfficialReleases.First)
	require.Equal(t, 60.0, *last.OfficialReleases.Second)
	require.Nil(t, last.OfficialReleases.Third)
	require.Equal(t, "202510", got.Observations[2].Period)
	require.Nil(t, got.Observations[2].OfficialReleases.First)

	_, err = client.Payrolls(context.Background(), req)
	require.NoError(t, err)
	require.EqualValues(t, 1, hits.Load(), "六小时内复用档案缓存")
	client.Refresh = true
	_, err = client.Payrolls(context.Background(), req)
	require.NoError(t, err)
	require.EqualValues(t, 2, hits.Load())

	// 未请求时不下载档案，也不输出公布值。
	client.Refresh = false
	plain, err := client.Payrolls(context.Background(), &PayrollRequest{Begin: "202508", End: "202609"})
	require.NoError(t, err)
	require.False(t, plain.ReleasesRequested)
	require.Nil(t, plain.ReleasesFetchedAt)
	require.Nil(t, plain.Observations[0].OfficialReleases)
	require.EqualValues(t, 2, hits.Load())
}

func TestPayrollReleasesSourceFailure(t *testing.T) {
	bl := payrollSampleFrom(t, "2026")
	blsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(bl) }))
	defer blsServer.Close()
	releaseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer releaseServer.Close()
	client := NewClient("")
	client.endpoint, client.releasesEndpoint = blsServer.URL, releaseServer.URL
	_, err := client.Payrolls(context.Background(), &PayrollRequest{Begin: "202609", End: "202609", Releases: true})
	require.ErrorContains(t, err, "HTTP 403")
}
