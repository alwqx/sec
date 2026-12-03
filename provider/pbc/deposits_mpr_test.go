package pbc

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func mprSample(t *testing.T, quarter string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/mpr-deposits-" + strings.ToLower(quarter) + ".txt")
	require.NoError(t, err)
	return string(raw)
}

func TestHouseholdDepositYoYEmbeddedHistory(t *testing.T) {
	history, err := loadHouseholdDepositYoY()
	require.NoError(t, err)
	require.Equal(t, "2026Q3", history.VerifiedThrough)
	require.Len(t, history.Releases, 42, "2016年二季度起每季报告都有人民币存款结构表")
	require.Equal(t, "2016Q2", history.Releases[0].Quarter)
	for _, release := range history.Releases {
		parsed, err := parseMPRHouseholdDeposit(mprSample(t, release.Quarter))
		require.NoError(t, err, release.Quarter)
		parsed.ReportTitle, parsed.ReportPublishedDate, parsed.Source, parsed.Document, parsed.FetchedAt = release.ReportTitle, release.ReportPublishedDate, release.Source, release.Document, release.FetchedAt
		require.Equal(t, release, parsed, "快照字段需与官方样本一致")
		require.Equal(t, release.Quarter[:4]+"年第"+[]string{"一", "二", "三", "四"}[release.Quarter[5]-'1']+"季度中国货币政策执行报告", release.ReportTitle)
		require.True(t, strings.HasPrefix(release.Source, "https://www.pbc.gov.cn/zhengcehuobisi/125207/125227/125957/"), release.Source)
		require.True(t, strings.HasSuffix(release.Document, ".pdf"))
		require.Greater(t, strings.ReplaceAll(release.ReportPublishedDate, "-", "")[:6], release.Period, "报告在季末之后公布")
	}
	byQuarter := map[string]HouseholdDepositYoYRelease{}
	for _, release := range history.Releases {
		byQuarter[release.Quarter] = release
	}
	require.Equal(t, 18.1, byQuarter["2023Q1"].YoYPercent, "2023年纳入新机构后官方仍公布可比同比")
	require.Equal(t, 1639848.0, byQuarter["2025Q3"].Balance)
	require.Equal(t, "14.3", byQuarter["2020Q2"].RawYoY, "列名带（%）时数值不带百分号")
	require.Equal(t, "202012", byQuarter["2020Q4"].Period)
}

func TestParseMPRHouseholdDeposit(t *testing.T) {
	release, err := parseMPRHouseholdDeposit(mprSample(t, "2026Q3"))
	require.NoError(t, err)
	require.Equal(t, "2026Q3", release.Quarter)
	require.Equal(t, "202609", release.Period)
	require.Equal(t, 6.9, release.YoYPercent, "取住户存款行，不取人民币各项存款的7.5%")
	require.Equal(t, 1752979.0, release.Balance)
	require.Equal(t, "住户存款 1752979 6.9% 93897", release.RawRow)
	require.Equal(t, "表3 2026 年前三季度人民币存款结构情况", release.TableTitle)

	release, err = parseMPRHouseholdDeposit(mprSample(t, "2018Q4"))
	require.NoError(t, err)
	require.Equal(t, "201812", release.Period, "年报表头为「2018 年末余额」")
	require.Equal(t, 11.2, release.YoYPercent)

	valid := mprSample(t, "2026Q2")
	for name, mutate := range map[string]func(string) string{
		"非存款结构表": func(s string) string {
			return strings.Replace(s, "人民币存款结构情况", "人民币贷款结构", 1)
		},
		"单位不是亿元":  func(s string) string { return strings.Replace(s, "单位：亿元", "单位：万亿元", 1) },
		"月末与季度不符": func(s string) string { return strings.Replace(s, "6 月末余额", "9 月末余额", 1) },
		"缺少同比列":   func(s string) string { return strings.Replace(s, "同比增速", "", 1) },
		"缺少住户行":   func(s string) string { return strings.Replace(s, "住户存款", "居民存款", 1) },
		"住户行重复": func(s string) string {
			return strings.Replace(s, "数据来源", "住户存款 1734840 7.1% 75758\n数据来源", 1)
		},
		"同比缺少百分号": func(s string) string { return strings.Replace(s, "1734840      7.1%", "1734840      7.1", 1) },
		"住户行缺列": func(s string) string {
			return strings.Replace(s, "1734840      7.1%      75758", "1734840      7.1%", 1)
		},
		"同比超出合理范围": func(s string) string { return strings.Replace(s, "1734840      7.1%", "1734840      171.0%", 1) },
	} {
		mutated := mutate(valid)
		require.NotEqual(t, valid, mutated, name)
		_, err := parseMPRHouseholdDeposit(mutated)
		require.Error(t, err, name)
	}
	percentHeader := mprSample(t, "2020Q2")
	_, err = parseMPRHouseholdDeposit(strings.Replace(percentHeader, "896318        14.3", "896318        14.3%", 1))
	require.Error(t, err, "列名带（%）时数值再带百分号视为格式异常")
}

func TestHouseholdDepositYoYFill(t *testing.T) {
	history, err := loadHouseholdDepositYoY()
	require.NoError(t, err)
	balance := func(n float64) *float64 { return &n }

	item := DepositObservation{DepositBalance: DepositBalance{Period: "202609", Balance: balance(1752979.27)}}
	require.Empty(t, history.fill(&item), "余额差在取整误差内不提示")
	require.Equal(t, 6.9, *item.ReportedHouseholdYoY)
	require.Equal(t, "2026Q3", item.ReportedHouseholdYoYRelease.Quarter)

	item = DepositObservation{DepositBalance: DepositBalance{Period: "202609", Balance: balance(1752990)}}
	require.Equal(t, []string{"季报住户存款余额1752979亿元与当前余额表1752990亿元不同，可能是之后的修订"}, history.fill(&item))
	require.Equal(t, 6.9, *item.ReportedHouseholdYoY, "余额修订时官方同比照原文保留")

	item = DepositObservation{DepositBalance: DepositBalance{Period: "202609"}}
	require.Empty(t, history.fill(&item), "余额缺失时不比较")
	require.NotNil(t, item.ReportedHouseholdYoY)

	item = DepositObservation{DepositBalance: DepositBalance{Period: "202612", Balance: balance(1)}}
	require.Equal(t, []string{"季报官方同比未收录，内置快照核验至2026Q3"}, history.fill(&item))
	require.Nil(t, item.ReportedHouseholdYoY)
	require.Nil(t, item.ReportedHouseholdYoYRelease)

	item = DepositObservation{DepositBalance: DepositBalance{Period: "202608", Balance: balance(1)}}
	require.Empty(t, history.fill(&item), "非季末月份不插值也不提示")
	require.Nil(t, item.ReportedHouseholdYoY)
}

// TestRegenerateHouseholdDepositYoY 在新季报发布后追加快照，步骤见 docs/cn-deposits.md。
// SEC_MPR_DEPOSITS_ADD 指向新增期的出处JSON数组，元素字段同快照的 quarter、report_title、report_published_date、source、document、fetched_at。
func TestRegenerateHouseholdDepositYoY(t *testing.T) {
	path := os.Getenv("SEC_MPR_DEPOSITS_ADD")
	if path == "" {
		t.Skip("仅在更新内置快照时运行")
	}
	history, err := loadHouseholdDepositYoY()
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var additions []HouseholdDepositYoYRelease
	require.NoError(t, json.Unmarshal(raw, &additions))
	require.NotEmpty(t, additions)
	for _, add := range additions {
		release, err := parseMPRHouseholdDeposit(mprSample(t, add.Quarter))
		require.NoError(t, err, add.Quarter)
		require.Equal(t, add.Quarter, release.Quarter, "样本表题季度与出处不符")
		require.Greater(t, release.Period, history.Releases[len(history.Releases)-1].Period, "只能追加更晚的季度")
		require.False(t, add.FetchedAt.IsZero())
		release.ReportTitle, release.ReportPublishedDate, release.Source, release.Document, release.FetchedAt = add.ReportTitle, add.ReportPublishedDate, add.Source, add.Document, add.FetchedAt
		history.Releases = append(history.Releases, release)
		history.VerifiedThrough, history.VerifiedAt = release.Quarter, release.FetchedAt
	}
	out, err := json.MarshalIndent(history, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("data/household-deposit-yoy.json", append(out, '\n'), 0o644))
}
