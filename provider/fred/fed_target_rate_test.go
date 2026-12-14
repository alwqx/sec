package fred

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// 基于 FRED 官方 DFEDTAR 历史样本构造的日历日阶梯序列（含重复日、整数基点与 1980s 分数基点调整）。
var dfedtarSample = strings.Join([]string{
	"observation_date,DFEDTAR",
	"1982-09-27,10.2500",
	"1982-09-28,10.2500",
	"1982-09-29,10.2500",
	"1982-10-01,10.0000",
	"1982-10-02,10.0000",
	"1982-10-08,9.5000",
	"1983-03-30,8.5000",
	"1983-03-31,8.6250",
	"1983-08-11,9.5625",
	"1983-08-17,9.5000",
	"2008-10-29,1.0000",
	"2008-12-14,1.0000",
	"2008-12-15,1.0000",
}, "\n") + "\n"

func mockDFEDTAR(status int, body string) *gock.Response {
	return gock.New("https://fred.stlouisfed.org").
		Get("/graph/fredgraph.csv").
		MatchParam("id", FedTargetRateSeriesID).
		MatchHeader("User-Agent", "^curl$").
		Reply(status).
		BodyString(body)
}

func TestFedTargetRateParseAndEventDeduplication(t *testing.T) {
	defer gock.Off()
	mockDFEDTAR(200, dfedtarSample)

	client := NewClient(t.TempDir())
	got, err := client.FedTargetRate(context.Background(), nil)
	require.NoError(t, err)
	require.True(t, gock.IsDone())

	require.Equal(t, "US", got.Region)
	require.Equal(t, "target-rate", got.Indicator)
	require.Equal(t, FedTargetRateSeriesID, got.SeriesID)
	require.Equal(t, FedTargetRateRegime, got.Regime)
	require.Equal(t, "daily", got.Frequency)
	require.Equal(t, "observation-date", got.DateBasis)
	require.Equal(t, "%", got.Unit)
	require.Equal(t, "1982-09-27", got.Begin)
	require.Equal(t, "2008-12-15", got.End)
	require.Equal(t, "Board of Governors of the Federal Reserve System (US)", got.Publisher)
	require.Equal(t, "FRED", got.Source)
	require.Equal(t, "https://fred.stlouisfed.org/graph/fredgraph.csv?id=DFEDTAR", got.SourceURL)
	require.Equal(t, "https://fred.stlouisfed.org/series/DFEDTAR", got.SeriesSource)
	require.Equal(t, "latest-available", got.DataVersion)
	require.False(t, got.FetchedAt.IsZero())
	require.Nil(t, got.PublishedAt)
	require.Nil(t, got.RevisionID)
	require.Equal(t, 13, got.ObservationCount)
	require.Nil(t, got.Baseline)

	// 13 条日历观测去重后应提取 8 条事件（含首条起点）。
	require.Len(t, got.Events, 8)

	// 首条有效观测作为序列起点，不伪造前值或调息幅度。
	first := got.Events[0]
	require.Equal(t, "1982-09-27", first.EffectiveDate)
	require.Equal(t, 10.25, first.RatePercent)
	require.Equal(t, "10.2500", first.RawValue)
	require.Empty(t, first.PreviousEffectiveDate)
	require.Nil(t, first.ChangeBasisPoints)
	require.Nil(t, first.PublishedAt)

	// 后续变更事件记录前一次变更生效日与精确基点变化。
	second := got.Events[1]
	require.Equal(t, "1982-10-01", second.EffectiveDate)
	require.Equal(t, 10.0, second.RatePercent)
	require.Equal(t, "1982-09-27", second.PreviousEffectiveDate)
	require.NotNil(t, second.ChangeBasisPoints)
	require.Equal(t, -25.0, *second.ChangeBasisPoints)
	require.Nil(t, second.PublishedAt)

	third := got.Events[2]
	require.Equal(t, "1982-10-08", third.EffectiveDate)
	require.Equal(t, 9.5, third.RatePercent)
	require.Equal(t, "1982-10-01", third.PreviousEffectiveDate)
	require.Equal(t, -50.0, *third.ChangeBasisPoints)

	// 校验 1980s 分数基点（+12.5 bp 与 -6.25 bp）无损保留。
	require.Equal(t, "1983-03-31", got.Events[4].EffectiveDate)
	require.Equal(t, 12.5, *got.Events[4].ChangeBasisPoints)
	require.Equal(t, "1983-08-17", got.Events[6].EffectiveDate)
	require.Equal(t, -6.25, *got.Events[6].ChangeBasisPoints)

	// 末条变更后即使后续多日重复 1.0000，也不产生多余事件，Current 指向 2008-10-29。
	last := got.Events[7]
	require.Equal(t, "2008-10-29", last.EffectiveDate)
	require.Equal(t, 1.0, last.RatePercent)
	require.Equal(t, "1983-08-17", last.PreviousEffectiveDate)
	require.Equal(t, -850.0, *last.ChangeBasisPoints)
	require.NotNil(t, got.Current)
	require.Equal(t, last, *got.Current)
}

func TestFedTargetRateDateRangeFiltering(t *testing.T) {
	defer gock.Off()
	mockDFEDTAR(200, dfedtarSample)

	client := NewClient(t.TempDir())

	// 支持 YYYYMMDD 与 YYYY-MM-DD 区间筛选，命中缓存不重复请求。
	filtered, err := client.FedTargetRate(context.Background(), &FedTargetRateRequest{Begin: "19821001", End: "1982-10-08"})
	require.NoError(t, err)
	require.Equal(t, "1982-10-01", filtered.Begin)
	require.Equal(t, "1982-10-08", filtered.End)
	require.Equal(t, 3, filtered.ObservationCount)
	require.NotNil(t, filtered.Baseline)
	require.Equal(t, "1982-09-27", filtered.Baseline.EffectiveDate)
	require.Len(t, filtered.Events, 2)
	require.Equal(t, "1982-10-01", filtered.Events[0].EffectiveDate)
	require.Equal(t, "1982-09-27", filtered.Events[0].PreviousEffectiveDate)
	require.Equal(t, -25.0, *filtered.Events[0].ChangeBasisPoints)
	require.Equal(t, "1982-10-08", filtered.Events[1].EffectiveDate)
	require.NotNil(t, filtered.Current)
	require.Equal(t, "1982-10-08", filtered.Current.EffectiveDate)

	// 无利率变动的区间：Events 为空非 nil 切片，Baseline 与 Current 均指向当时生效的利率。
	noChange, err := client.FedTargetRate(context.Background(), &FedTargetRateRequest{Begin: "1982-10-02", End: "1982-10-07"})
	require.NoError(t, err)
	require.NotNil(t, noChange.Events)
	require.Empty(t, noChange.Events)
	require.NotNil(t, noChange.Baseline)
	require.Equal(t, "1982-10-01", noChange.Baseline.EffectiveDate)
	require.NotNil(t, noChange.Current)
	require.Equal(t, "1982-10-01", noChange.Current.EffectiveDate)

	// 单边 Begin / End 查询：未指定一侧回退到快照边界。
	fromLate, err := client.FedTargetRate(context.Background(), &FedTargetRateRequest{Begin: "2008-10-29"})
	require.NoError(t, err)
	require.Equal(t, "2008-10-29", fromLate.Begin)
	require.Equal(t, "2008-12-15", fromLate.End)
	require.Equal(t, 3, fromLate.ObservationCount)
	require.NotNil(t, fromLate.Baseline)
	require.Equal(t, "1983-08-17", fromLate.Baseline.EffectiveDate)
	require.Len(t, fromLate.Events, 1)
	require.Equal(t, "2008-10-29", fromLate.Events[0].EffectiveDate)

	untilEarly, err := client.FedTargetRate(context.Background(), &FedTargetRateRequest{End: "19821001"})
	require.NoError(t, err)
	require.Equal(t, "1982-09-27", untilEarly.Begin)
	require.Equal(t, "1982-10-01", untilEarly.End)
	require.Equal(t, 4, untilEarly.ObservationCount)
	require.Nil(t, untilEarly.Baseline)
	require.Len(t, untilEarly.Events, 2)
	require.Equal(t, "1982-10-01", untilEarly.Current.EffectiveDate)
	require.True(t, gock.IsDone())
}

func TestFedTargetRateMissingValuesBOMAndHeaderVariants(t *testing.T) {
	defer gock.Off()
	raw := "\ufeffDFEDTAR,DATE\r\n" +
		".,1982-09-26\r\n" +
		"10.2500,1982-09-27\r\n" +
		",1982-09-28\r\n" +
		".,1982-09-29\r\n" +
		"10.25,1982-09-30\r\n" +
		" ,1982-10-01\r\n" +
		"0.0000,1982-10-02\r\n" +
		".,1982-10-03\r\n"
	mockDFEDTAR(200, raw)

	client := NewClient("")
	got, err := client.FedTargetRate(context.Background(), nil)
	require.NoError(t, err)
	require.True(t, gock.IsDone())

	require.Equal(t, "1982-09-27", got.Begin)
	require.Equal(t, "1982-10-02", got.End)
	require.Equal(t, 3, got.ObservationCount)
	require.Len(t, got.Events, 2)

	require.Equal(t, "1982-09-27", got.Events[0].EffectiveDate)
	require.Equal(t, 10.25, got.Events[0].RatePercent)
	require.Empty(t, got.Events[0].PreviousEffectiveDate)
	require.Nil(t, got.Events[0].ChangeBasisPoints)

	// 中间缺失值 "." 和空单元格不会触发虚假事件，且 1982-09-30 同值不重复产出事件。
	require.Equal(t, "1982-10-02", got.Events[1].EffectiveDate)
	require.Zero(t, got.Events[1].RatePercent)
	require.Equal(t, "1982-09-27", got.Events[1].PreviousEffectiveDate)
	require.NotNil(t, got.Events[1].ChangeBasisPoints)
	require.Equal(t, -1025.0, *got.Events[1].ChangeBasisPoints)
}

func TestFedTargetRateValidationRejectsBadCSV(t *testing.T) {
	cases := map[string]string{
		"html error":     "<html>error</html>",
		"empty":          "",
		"missing column": "observation_date\n1982-09-27\n",
		"extra column":   "observation_date,DFEDTAR,DFF\n1982-09-27,10.25,10.1\n",
		"unknown column": "observation_date,DFF\n1982-09-27,10.25\n",
		"duplicate col":  "DATE,observation_date\n1982-09-27,1982-09-27\n",
		"short row":      "observation_date,DFEDTAR\n1982-09-27\n",
		"long row":       "observation_date,DFEDTAR\n1982-09-27,10.25,extra\n",
		"invalid date":   "observation_date,DFEDTAR\n1982-02-30,10.25\n",
		"non-canonical":  "observation_date,DFEDTAR\n1982-9-27,10.25\n",
		"duplicate date": "observation_date,DFEDTAR\n1982-09-27,10.25\n1982-09-27,10.00\n",
		"out of order":   "observation_date,DFEDTAR\n1982-09-28,10.25\n1982-09-27,10.00\n",
		"before start":   "observation_date,DFEDTAR\n1982-09-26,10.25\n",
		"after end":      "observation_date,DFEDTAR\n2008-12-16,0.25\n",
		"negative":       "observation_date,DFEDTAR\n1982-09-27,-0.25\n",
		"negative zero":  "observation_date,DFEDTAR\n1982-09-27,-0.0\n",
		"nan":            "observation_date,DFEDTAR\n1982-09-27,NaN\n",
		"inf":            "observation_date,DFEDTAR\n1982-09-27,Inf\n",
		"non-numeric":    "observation_date,DFEDTAR\n1982-09-27,N/A\n",
		"header only":    "observation_date,DFEDTAR\n",
		"all missing":    "observation_date,DFEDTAR\n1982-09-27,.\n1982-09-28,\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseFedTargetRateCSV(body)
			require.Error(t, err)
		})
	}
}

func TestFedTargetRateZeroValueClientAndNoDiskCache(t *testing.T) {
	defer gock.Off()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	workDir := t.TempDir()
	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(workDir))
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// 两次调用应均走网络，且零值 &Client{} 与 nil Client 均回退至默认 DFEDTAR URL。
	mockDFEDTAR(200, dfedtarSample)
	mockDFEDTAR(200, dfedtarSample)

	zeroClient := &Client{}
	got1, err := zeroClient.FedTargetRate(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, got1.Events, 8)
	require.Equal(t, "https://fred.stlouisfed.org/graph/fredgraph.csv?id=DFEDTAR", got1.SourceURL)

	var nilClient *Client
	got2, err := nilClient.FedTargetRate(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, got2.Events, 8)

	require.True(t, gock.IsDone())

	// CacheDir == "" 时严禁在 HOME 或当前工作目录写入任何文件。
	homeEntries, err := os.ReadDir(home)
	require.NoError(t, err)
	require.Empty(t, homeEntries)
	wdEntries, err := os.ReadDir(workDir)
	require.NoError(t, err)
	require.Empty(t, wdEntries)
}

func TestFedTargetRateCacheLifecycleAndFailureProtection(t *testing.T) {
	defer gock.Off()
	cacheDir := t.TempDir()
	client := NewClient(cacheDir)
	cachePath := filepath.Join(cacheDir, "dfedtar.json")

	// 1. 首次拉取并写入缓存，第二次命中缓存。
	mockDFEDTAR(200, dfedtarSample)
	got1, err := client.FedTargetRate(context.Background(), nil)
	require.NoError(t, err)
	got2, err := client.FedTargetRate(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, got1, got2)
	require.True(t, gock.IsDone())

	before, err := os.ReadFile(cachePath)
	require.NoError(t, err)

	// 2. Refresh 遇 503 或坏 CSV 时失败且不覆盖已有有效缓存。
	client.Refresh = true
	mockDFEDTAR(503, "upstream down")
	_, err = client.FedTargetRate(context.Background(), nil)
	require.ErrorContains(t, err, "503")

	mockDFEDTAR(200, "observation_date,WRONG\n1982-09-27,10.25\n")
	_, err = client.FedTargetRate(context.Background(), nil)
	require.Error(t, err)

	after, err := os.ReadFile(cachePath)
	require.NoError(t, err)
	require.Equal(t, before, after, "异常响应不能覆盖有效缓存")

	// 3. 过期 / 损坏 / 来源不符缓存会自动重新拉取。
	client.Refresh = false
	for _, stale := range []csvCache{
		{Source: client.targetRateEndpoint(), FetchedAt: time.Now().Add(-7 * time.Hour), CSV: dfedtarSample},
		{Source: client.targetRateEndpoint(), FetchedAt: time.Now(), CSV: "invalid"},
		{Source: "https://example.com/other", FetchedAt: time.Now(), CSV: dfedtarSample},
	} {
		data, marshalErr := json.Marshal(stale)
		require.NoError(t, marshalErr)
		require.NoError(t, os.WriteFile(cachePath, data, 0600))
		mockDFEDTAR(200, dfedtarSample)
		_, err = client.FedTargetRate(context.Background(), nil)
		require.NoError(t, err)
	}
	require.True(t, gock.IsDone())
}

func TestFedTargetRateContextCancelAndRequestValidation(t *testing.T) {
	defer gock.Off()
	client := NewClient(t.TempDir())

	// 已取消的 ctx 应立即返回 context.Canceled，不发起网络请求。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := client.FedTargetRate(ctx, nil)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, got)

	// 请求边界校验：直接调用 Validate（含 nil 接收者）与通过 FedTargetRate 均强制限制在 1982-09-27 ~ 2008-12-15。
	var nilReq *FedTargetRateRequest
	require.NoError(t, nilReq.Validate())
	require.NoError(t, (&FedTargetRateRequest{}).Validate())
	require.NoError(t, (&FedTargetRateRequest{Begin: "19820927", End: "2008-12-15"}).Validate())

	badReqs := []*FedTargetRateRequest{
		{Begin: "19820926"},
		{Begin: "1982-09-26"},
		{Begin: "20081216"},
		{End: "2008-12-16"},
		{End: "1982-09-26"},
		{Begin: "20000102", End: "20000101"},
		{Begin: "2000-02-30"},
		{End: "bad-date"},
	}
	for _, req := range badReqs {
		require.Error(t, req.Validate(), "req=%+v", req)
		res, err := client.FedTargetRate(context.Background(), req)
		require.Error(t, err, "req=%+v", req)
		require.Nil(t, res)
	}

	// 单边区间超出局部快照有效范围时，Begin/End 钳位保持 Begin <= End。
	partialCSV := "observation_date,DFEDTAR\n1990-01-01,8.2500\n1990-06-01,8.0000\n"
	mockDFEDTAR(200, partialCSV)
	afterSnap, err := client.FedTargetRate(context.Background(), &FedTargetRateRequest{Begin: "2000-01-01"})
	require.NoError(t, err)
	require.Equal(t, "2000-01-01", afterSnap.Begin)
	require.Equal(t, "2000-01-01", afterSnap.End)
	require.Empty(t, afterSnap.Events)
	require.Zero(t, afterSnap.ObservationCount)
	require.NotNil(t, afterSnap.Baseline)
	require.Equal(t, "1990-06-01", afterSnap.Baseline.EffectiveDate)
	require.NotNil(t, afterSnap.Current)
	require.Equal(t, "1990-06-01", afterSnap.Current.EffectiveDate)

	beforeSnap, err := client.FedTargetRate(context.Background(), &FedTargetRateRequest{End: "1985-01-01"})
	require.NoError(t, err)
	require.Equal(t, "1985-01-01", beforeSnap.Begin)
	require.Equal(t, "1985-01-01", beforeSnap.End)
	require.Empty(t, beforeSnap.Events)
	require.Zero(t, beforeSnap.ObservationCount)
	require.Nil(t, beforeSnap.Baseline)
	require.Nil(t, beforeSnap.Current)
	require.True(t, gock.IsDone())
}
