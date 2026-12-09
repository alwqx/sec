package csindex

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func mockPage(t *testing.T, num int, file string) {
	t.Helper()
	body, err := os.ReadFile("testdata/" + file)
	require.NoError(t, err)
	gock.New(DefaultBaseURL).Post(searchPath).MatchType("json").
		JSON(map[string]any{"searchInput": "", "pageNum": num, "pageSize": 2}).
		Reply(200).BodyString(string(body))
}

func setPageSize(t *testing.T, n int) {
	old := pageSize
	pageSize = n
	t.Cleanup(func() { pageSize = old })
}

func TestAllPages(t *testing.T) {
	defer gock.Off()
	setPageSize(t, 2)
	mockPage(t, 1, "page1.json")
	mockPage(t, 2, "page2.json")

	rows, err := NewClient().All(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.True(t, gock.IsDone())
	require.Equal(t, "平安银行", rows[0].SecurityName)
	require.Equal(t, "40101010", rows[0].Cics4thCode)
	require.Equal(t, "66", rows[0].Csrc2ndCode)
	require.True(t, rows[0].IsAShare())
	require.False(t, rows[1].IsAShare())
	require.True(t, rows[2].IsAShare())
}

func TestAllIncomplete(t *testing.T) {
	defer gock.Off()
	setPageSize(t, 2)
	mockPage(t, 1, "page1.json")
	gock.New(DefaultBaseURL).Post(searchPath).Reply(200).BodyString(`{"data":[],"total":3,"code":"200","success":true}`)

	_, err := NewClient().All(context.Background())
	require.ErrorContains(t, err, "不完整")
}

func TestAllUpstreamError(t *testing.T) {
	defer gock.Off()
	gock.New(DefaultBaseURL).Post(searchPath).Reply(200).BodyString(`{"code":"500","msg":"服务器异常,请联系管理员","data":null,"success":false}`)
	_, err := NewClient().All(context.Background())
	require.ErrorContains(t, err, "服务器异常")

	gock.New(DefaultBaseURL).Post(searchPath).Reply(502)
	_, err = NewClient().All(context.Background())
	require.ErrorContains(t, err, "HTTP 502")
}

func TestIsAShare(t *testing.T) {
	require.True(t, Classification{SecurityCode: "920001"}.IsAShare())
	require.False(t, Classification{SecurityCode: "0700.HK"}.IsAShare())
	require.False(t, Classification{SecurityCode: "60003A"}.IsAShare())
}

func TestLive(t *testing.T) {
	t.Skip("仅用于开发调试")
	rows, err := NewClient().All(context.Background())
	require.NoError(t, err)
	t.Log(len(rows))
}
