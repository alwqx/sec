package cninfo

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestAnnualReportYear(t *testing.T) {
	valid := []struct {
		title string
		year  int
	}{
		{"贵州茅台2025年年度报告", 2025},
		{"<em>2024</em>年年度报告", 2024},
		{"招商银行股份有限公司2025年度报告", 2025},
		{"2023年年度报告全文", 2023},
		{"江苏今世缘酒业股份有限公司2022年年度报告（修订）", 2022},
		{"2024年年度报告（更新后）", 2024},
		{"2021年年报(更正后)", 2021},
	}
	for _, tc := range valid {
		year, ok := AnnualReportYear(tc.title)
		require.True(t, ok, tc.title)
		require.Equal(t, tc.year, year, tc.title)
	}

	invalid := []string{
		"",
		"贵州茅台2025年年度报告摘要",
		"2024年年度报告摘要（更新后）",
		"贵州茅台2025年年度报告（英文版）",
		"2023年度报告（英文）",
		"2024年年度报告（已取消）",
		"2025年半年度报告",
		"2025年第一季度报告",
		"关于2024年年度报告的更正公告",
		"2024年年度报告修订说明",
		"关于披露2024年年度报告的提示性公告",
	}
	for _, title := range invalid {
		_, ok := AnnualReportYear(title)
		require.False(t, ok, title)
	}
}

func TestQueryAnnualReportsDeduplicatesByYear(t *testing.T) {
	defer gock.Off()
	gock.New("https://www.cninfo.com.cn").Post("/new/hisAnnouncement/query").Reply(200).JSON(map[string]any{
		"totalAnnouncement": 5,
		"totalpages":        1,
		"hasMore":           false,
		"announcements": []map[string]any{
			{"announcementId": "1", "secCode": "603369", "secName": "今世缘", "announcementTitle": "2024年年度报告摘要", "announcementTime": 1745942400000, "adjunctUrl": "finalpage/2025-04-30/101.PDF"},
			{"announcementId": "2", "secCode": "603369", "secName": "今世缘", "announcementTitle": "2024年年度报告", "announcementTime": 1745942400000, "adjunctUrl": "finalpage/2025-04-30/102.PDF"},
			{"announcementId": "3", "secCode": "603369", "secName": "今世缘", "announcementTitle": "2023年年度报告（修订）", "announcementTime": 1721001600000, "adjunctUrl": "finalpage/2024-07-15/103.PDF"},
			{"announcementId": "4", "secCode": "603369", "secName": "今世缘", "announcementTitle": "2023年年度报告", "announcementTime": 1714435200000, "adjunctUrl": "finalpage/2024-04-30/104.PDF"},
			{"announcementId": "5", "secCode": "603369", "secName": "今世缘", "announcementTitle": "2023年度报告（英文版）", "announcementTime": 1717200000000, "adjunctUrl": "finalpage/2024-06-01/105.PDF"},
		},
	})
	filings, err := QueryAnnualReports(context.Background(), "603369,gssh0603369", 2)
	require.NoError(t, err)
	require.Len(t, filings, 2)
	require.Equal(t, 2024, filings[0].Year)
	require.Equal(t, "102", filings[0].ID)
	require.Equal(t, 2023, filings[1].Year)
	require.Equal(t, "103", filings[1].ID, "同一年份优先取最新修订全文")
	require.True(t, gock.IsDone())
}

func TestCollectDocumentPagesPanicIsolation(t *testing.T) {
	// 1. 年报模式（toleratePagePanic: true）隔离单页解析 panic 并记入 failed
	pages, failed, err := collectDocumentPages(context.Background(), 3, annualReportLimits, func(n int) string {
		if n == 2 {
			panic("corrupt vector stream on divider page")
		}
		return "第三节 管理层讨论与分析"
	})
	require.NoError(t, err)
	require.Len(t, pages, 3)
	require.Equal(t, []int{2}, failed)
	require.Empty(t, pages[1].Text)
	require.Equal(t, "第三节 管理层讨论与分析", pages[2].Text)

	// 2. 所有页面均 panic 且无任何有效文本时返回 ErrDocument
	_, _, err = collectDocumentPages(context.Background(), 2, annualReportLimits, func(n int) string {
		panic("all pages unreadable")
	})
	require.ErrorIs(t, err, ErrDocument)
	require.ErrorContains(t, err, "2 页解析失败")

	// 3. 普通公告模式（toleratePagePanic: false）任一页 panic 即整体返回 ErrDocument
	_, _, err = collectDocumentPages(context.Background(), 2, announcementLimits, func(n int) string {
		if n == 2 {
			panic("corrupt page")
		}
		return "正文"
	})
	require.ErrorIs(t, err, ErrDocument)
}
