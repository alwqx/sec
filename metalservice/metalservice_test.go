package metalservice

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/metal"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// mockSGE 注册一次上交所日行情响应；上游记录可以无序，provider 会排序并计算昨收。
func mockSGE(t *testing.T, inst, body string) {
	t.Helper()
	// provider 有进程内缓存，每个测试用不同的 TTL 窗口不可控，直接关掉。
	orig := metal.CacheTTL
	metal.CacheTTL = 0
	t.Cleanup(func() { metal.CacheTTL = orig })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	gock.New("https://www.sge.com.cn").Get("/graph/Dailyhq").MatchParam("instid", inst).Reply(200).BodyString(body)
}

const sgeBody = `{"time":[["2016-12-30",265,266,264,267],["2016-12-21",261,260,259,262],["2016-12-19",261,262,260,263],["2016-12-20",262,264,261,265]]}`

func TestNewDay(t *testing.T) {
	first := NewDay(&metal.DailyHQItem{Date: "2016-12-19", Open: 261, Close: 262, High: 263, Low: 260, YClose: -1})
	require.Nil(t, first.YClose)
	require.Nil(t, first.Change)
	require.Nil(t, first.ChangeRate)
	require.Nil(t, NewDay(&metal.DailyHQItem{Close: 262}).YClose, "昨收为 0 时没有涨跌")

	item := &metal.DailyHQItem{Date: "2016-12-20", Close: 264, YClose: 262, Change: 2, ChangeRate: 2.0 / 262}
	day := NewDay(item)
	require.Equal(t, 262.0, *day.YClose)
	require.Equal(t, 2.0, *day.Change)
	require.Equal(t, item.ChangeRate*100, *day.ChangeRate, "和 provider 的比例乘 100 逐位一致")
	item.YClose = 0
	require.Equal(t, 262.0, *day.YClose, "输出行不引用 provider 的记录")
}

// --json 和 Desktop 接口的字段名和顺序不能变。
func TestDayJSONFields(t *testing.T) {
	raw, err := json.Marshal(NewDay(&metal.DailyHQItem{Date: "2016-12-19"}))
	require.NoError(t, err)
	keys := []string{}
	for _, part := range strings.Split(strings.Trim(string(raw), "{}"), ",") {
		keys = append(keys, strings.Trim(strings.SplitN(part, ":", 2)[0], `"`))
	}
	require.Equal(t, []string{"date", "open", "close", "high", "low", "yclose", "change", "change_rate"}, keys)
}

func TestDaily(t *testing.T) {
	defer gock.Off()
	mockSGE(t, "Au99.99", sgeBody)
	inst, items, err := Daily(context.Background(), Query{Start: "2016-12-20", End: "2016-12-21"})
	require.NoError(t, err)
	require.Equal(t, "Au99.99", inst.ID)
	require.Len(t, items, 2)
	require.Equal(t, "2016-12-20", items[0].Date)
	require.Equal(t, 262.0, items[0].YClose, "区间首日的昨收来自区间外的前一交易日")

	mockSGE(t, "Au99.99", sgeBody)
	_, items, err = Daily(context.Background(), Query{Start: "2016-12-19", End: "2016-12-31", LatestOnly: true, Fresh: true})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "2016-12-30", items[0].Date)
	require.True(t, gock.IsDone())

	_, _, err = Daily(context.Background(), Query{Inst: "nope", Start: "2016-12-19", End: "2016-12-31"})
	require.Error(t, err)
}

func TestDailyLatestOnlyEmpty(t *testing.T) {
	defer gock.Off()
	mockSGE(t, "Au99.99", sgeBody)
	_, items, err := Daily(context.Background(), Query{Start: "2010-01-01", End: "2010-01-10", LatestOnly: true})
	require.NoError(t, err)
	require.Empty(t, items)
}

func TestGetOverview(t *testing.T) {
	defer gock.Off()
	mockSGE(t, "Au99.99", sgeBody)
	inst, err := metal.FindInstrument("")
	require.NoError(t, err)
	today := time.Now().Format("2006-01-02")
	overview, err := GetOverview(context.Background(), OverviewQuery{Inst: inst.ID, Begin: "2016-12-20", End: "2016-12-21", Today: today})
	require.NoError(t, err)
	require.True(t, gock.IsDone())
	require.Equal(t, "Au99.99", overview.Inst)
	require.Equal(t, "Au99.99", overview.Name)
	require.Equal(t, inst.Name, overview.Description)
	require.Equal(t, "元/克", overview.Unit)
	require.Equal(t, metal.Instruments, overview.Instruments)
	require.Equal(t, "2016-12-30", overview.Latest.Date, "最新一天独立于历史区间")
	require.Len(t, overview.Results, 2)
	require.InDelta(t, 2, *overview.Results[0].Change, 1e-9)
	require.InDelta(t, 2.0/262*100, *overview.Results[0].ChangeRate, 1e-9)
	require.InDelta(t, -4, *overview.Results[1].Change, 1e-9)

	overview.Instruments[0].ID = "changed"
	require.NotEqual(t, "changed", metal.Instruments[0].ID, "返回的品种列表是副本")
}

func TestGetOverviewEmptyRange(t *testing.T) {
	defer gock.Off()
	mockSGE(t, "Au99.99", sgeBody)
	inst, err := metal.FindInstrument("")
	require.NoError(t, err)
	overview, err := GetOverview(context.Background(), OverviewQuery{Inst: inst.ID, Begin: "2010-01-01", End: "2010-01-10", Today: time.Now().Format("2006-01-02")})
	require.NoError(t, err)
	require.NotNil(t, overview.Results)
	require.Empty(t, overview.Results)
	require.NotNil(t, overview.Latest)
}

func TestGetOverviewUpstreamError(t *testing.T) {
	defer gock.Off()
	mockSGE(t, "Au99.99", "")
	// 覆盖上面注册的 200 响应，模拟上游失败。
	gock.Off()
	gock.New("https://www.sge.com.cn").Get("/graph/Dailyhq").MatchParam("instid", "Au99.99").Reply(500).BodyString("boom")
	inst, err := metal.FindInstrument("")
	require.NoError(t, err)
	_, err = GetOverview(context.Background(), OverviewQuery{Inst: inst.ID, Begin: "2016-12-20", End: "2016-12-21", Today: time.Now().Format("2006-01-02"), Fresh: true})
	require.Error(t, err)
}

// 调用方只给别名或不给品种时，结果使用 provider 解析出的完整品种信息。
func TestGetOverviewResolvesInstrument(t *testing.T) {
	defer gock.Off()
	mockSGE(t, "Ag99.99", `{"time":[["2016-12-30",4100,4120,4090,4130]]}`)
	overview, err := GetOverview(context.Background(), OverviewQuery{Inst: "ag999", Begin: "2016-12-01", End: "2016-12-31", Today: time.Now().Format("2006-01-02")})
	require.NoError(t, err)
	require.Equal(t, "Ag99.99", overview.Inst)
	require.Equal(t, "Ag99.99", overview.Name)
	require.NotEmpty(t, overview.Description)
	require.NotEmpty(t, overview.Unit)

	mockSGE(t, "Au99.99", sgeBody)
	overview, err = GetOverview(context.Background(), OverviewQuery{Begin: "2016-12-20", End: "2016-12-21", Today: time.Now().Format("2006-01-02"), Fresh: true})
	require.NoError(t, err)
	require.Equal(t, "Au99.99", overview.Inst)
	require.Equal(t, "元/克", overview.Unit)
}
