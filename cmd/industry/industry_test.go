package industry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/provider/csindex"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/alwqx/sec/utils"
	"github.com/stretchr/testify/require"
)

func day(text string) time.Time {
	t, _ := time.Parse(time.DateOnly, text)
	return t
}

type fakeUpstream struct {
	csiErr   error
	csiCalls int
}

// useFakeStore 让命令读写临时目录，并用固定数据代替官网。
func useFakeStore(t *testing.T, up *fakeUpstream) {
	t.Helper()
	dir := t.TempDir()
	oldStore, oldNames := NewStore, StockNames
	t.Cleanup(func() { NewStore, StockNames = oldStore, oldNames })
	NewStore = func(refresh bool) (*classify.Store, error) {
		return &classify.Store{
			Dir: dir, Refresh: refresh,
			FetchSW: func(context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
				return []swsresearch.Industry{
						{Code: "270000", L1: "电子"},
						{Code: "270100", L1: "电子", L2: "半导体"},
						{Code: "270101", L1: "电子", L2: "半导体", L3: "分立器件"},
						{Code: "270102", L1: "电子", L2: "半导体", L3: "半导体材料"},
					}, []swsresearch.Assignment{
						{Stock: "600584", Start: day("2003-06-03"), Code: "270102"},
						{Stock: "600584", Start: day("2023-01-01"), Code: "270101"},
						{Stock: "688981", Start: day("2022-07-16"), Code: "270101"},
						{Stock: "600171", Start: day("2010-01-01"), Code: "270101"}, // 已退市，中证快照里没有
						// 今天才进入申万的新股，中证快照里还没有，不能当成退市。
						{Stock: "920099", Start: day(utils.ShanghaiToday().Format(time.DateOnly)), Code: "270101"},
					}, nil
			},
			FetchCSI: func(context.Context) ([]csindex.Classification, error) {
				up.csiCalls++
				if up.csiErr != nil {
					return nil, up.csiErr
				}
				row := func(code, name string) csindex.Classification {
					return csindex.Classification{SecurityCode: code, SecurityName: name,
						Cics1stCode: "45", Cics1stName: "信息技术", Cics2ndCode: "4530", Cics2ndName: "半导体",
						Cics3rdCode: "453010", Cics3rdName: "集成电路", Cics4thCode: "45301030", Cics4thName: "集成电路封测",
						Csrc1stCode: "C", Csrc1stName: "制造业", Csrc2ndCode: "39", Csrc2ndName: "计算机、通信和其他电子设备制造业"}
				}
				return []csindex.Classification{row("600584", "长电科技"), row("688981", "中芯国际")}, nil
			},
		}, nil
	}
	StockNames = func(context.Context) (map[string]string, error) {
		return map[string]string{"600171": "上海贝岭（已退市样本）", "600584": "长电科技"}, nil
	}
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewIndustryCLI()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	cmd.SetContext(context.Background())
	err := cmd.Execute()
	return out.String(), err
}

func runJSON(t *testing.T, args ...string) map[string]any {
	t.Helper()
	out, err := run(t, append(args, "--json")...)
	require.NoError(t, err)
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &data), out)
	return data
}

func TestList(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})
	data := runJSON(t, "list")
	require.Equal(t, "sw2021", data["scheme"])
	require.Len(t, data["results"], 1)
	data = runJSON(t, "list", "-l", "0")
	require.Len(t, data["results"], 4)
	data = runJSON(t, "list", "-s", "csi", "-l", "4")
	require.Equal(t, "45301030", data["results"].([]any)[0].(map[string]any)["code"])

	out, err := run(t, "list", "-l", "3")
	require.NoError(t, err)
	require.Contains(t, out, "分立器件")
	require.Contains(t, out, "电子 > 半导体")
	_, err = run(t, "list", "-l", "4")
	require.ErrorContains(t, err, "只有 3 级")
	_, err = run(t, "list", "-s", "gics")
	require.ErrorContains(t, err, "不支持的分类口径")
}

func TestMembersToday(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})
	data := runJSON(t, "members", "半导体")
	require.Equal(t, "270100", data["industry"].(map[string]any)["code"])
	require.Equal(t, 1.0, data["excluded"], "600171 不在中证当前列表里")
	results := data["results"].([]any)
	require.Len(t, results, 3)
	newStock := results[2].(map[string]any)
	require.Equal(t, "920099", newStock["security"], "快照之后进入申万的新股保留")
	require.Nil(t, newStock["listed"])
	first := results[0].(map[string]any)
	require.Equal(t, "SH600584", first["ex_code"])
	require.Equal(t, "长电科技", first["name"])
	require.Equal(t, "分立器件", first["industry_name"])
	require.Equal(t, true, first["listed"])

	data = runJSON(t, "members", "270100", "--all")
	require.Len(t, data["results"], 4)
	require.Equal(t, 0.0, data["excluded"])
	delisted := data["results"].([]any)[0].(map[string]any)
	require.Equal(t, "600171", delisted["security"])
	require.Equal(t, false, delisted["listed"])
	require.Equal(t, "上海贝岭（已退市样本）", delisted["name"], "简称从巨潮列表补上")

	out, err := run(t, "members", "半导体")
	require.NoError(t, err)
	require.Contains(t, out, "另有 1 只不在 "+utils.ShanghaiToday().Format(time.DateOnly)+" 的中证证券列表里")
	require.Contains(t, out, "中芯国际")
}

func TestMembersByDate(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})
	// 调整前一天，600584 还在半导体材料。
	data := runJSON(t, "members", "半导体材料", "--date", "20221231")
	require.Len(t, data["results"], 1)
	require.Nil(t, data["results"].([]any)[0].(map[string]any)["listed"], "过去的日期不核对是否在市")
	data = runJSON(t, "members", "半导体材料", "--date", "2023-01-01")
	require.Empty(t, data["results"])

	_, err := run(t, "members", "半导体", "--date", "20210729")
	require.ErrorContains(t, err, "数据起点")
	_, err = run(t, "members", "半导体", "--date", "2023/01/01")
	require.ErrorContains(t, err, "格式不对")
	_, err = run(t, "members", "不存在的行业")
	require.ErrorContains(t, err, "没有")
}

func TestMembersCSIUnavailable(t *testing.T) {
	useFakeStore(t, &fakeUpstream{csiErr: errors.New("超时")})
	data := runJSON(t, "members", "半导体")
	require.Len(t, data["results"], 4, "拿不到中证列表时不排除")
	require.Contains(t, data["note"], "超时")
	_, err := run(t, "members", "半导体", "-s", "csi")
	require.ErrorContains(t, err, "超时")
}

func TestMembersCSI(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})
	data := runJSON(t, "members", "集成电路", "-s", "csi")
	require.Len(t, data["results"], 2)
	require.Equal(t, "集成电路封测", data["results"].([]any)[0].(map[string]any)["industry_name"])
	data = runJSON(t, "members", "C39", "-s", "csrc")
	require.Len(t, data["results"], 2)
}

func TestShow(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})
	data := runJSON(t, "show", "SH600584")
	require.Equal(t, "长电科技", data["name"])
	results := data["results"].([]any)
	require.Len(t, results, 3)
	sw := results[0].(map[string]any)["assignment"].(map[string]any)
	require.Equal(t, "270101", sw["code"])
	require.Equal(t, "2023-01-01", sw["start_date"])
	csi := results[1].(map[string]any)["assignment"].(map[string]any)
	require.Equal(t, "45301030", csi["code"])
	csrc := results[2].(map[string]any)["assignment"].(map[string]any)
	require.Equal(t, "C39", csrc["code"])

	// 指定日期：申万在调整前，中证早于第一次快照。
	data = runJSON(t, "show", "600584", "--date", "20221231")
	results = data["results"].([]any)
	require.Equal(t, "270102", results[0].(map[string]any)["assignment"].(map[string]any)["code"])
	require.Nil(t, results[1].(map[string]any)["assignment"])
	require.Contains(t, results[1].(map[string]any)["note"], "数据起点")

	// 实施前是旧版代码。
	data = runJSON(t, "show", "600584", "--date", "20200101", "-s", "sw")
	results = data["results"].([]any)
	require.Len(t, results, 1)
	require.Equal(t, true, results[0].(map[string]any)["assignment"].(map[string]any)["legacy"])
	require.Equal(t, "长电科技", data["name"], "只查申万时简称从巨潮列表补上")

	out, err := run(t, "show", "600584")
	require.NoError(t, err)
	require.Contains(t, out, "电子 > 半导体 > 分立器件")
	require.Contains(t, out, "信息技术 > 半导体 > 集成电路 > 集成电路封测")
}

func TestShowAllSchemesFail(t *testing.T) {
	useFakeStore(t, &fakeUpstream{csiErr: errors.New("超时")})
	_, err := run(t, "show", "600584", "-s", "csi")
	require.ErrorContains(t, err, "超时")
	// 部分口径失败时其他口径照常输出。
	data := runJSON(t, "show", "600584")
	results := data["results"].([]any)
	require.NotNil(t, results[0].(map[string]any)["assignment"])
	require.Contains(t, results[1].(map[string]any)["note"], "超时")
}

func TestSWAssignment(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})
	a, err := SWAssignment(context.Background(), "SH600584")
	require.NoError(t, err)
	require.Equal(t, []string{"电子", "半导体", "分立器件"}, []string{a.Level(1), a.Level(2), a.Level(3)})
	a, err = SWAssignment(context.Background(), "HK00700")
	require.NoError(t, err)
	require.Nil(t, a)
	_, err = SWAssignment(context.Background(), "SH600000")
	require.ErrorIs(t, err, classify.ErrNotFound)
}

func TestParseDate(t *testing.T) {
	date, err := ParseDate("")
	require.NoError(t, err)
	require.Equal(t, utils.ShanghaiToday().Format(time.DateOnly), date)
	date, err = ParseDate("20230101")
	require.NoError(t, err)
	require.Equal(t, "2023-01-01", date)
	date, err = ParseDate("2023-01-01")
	require.NoError(t, err)
	require.Equal(t, "2023-01-01", date)
	_, err = ParseDate("01/01/2023")
	require.Error(t, err)
}

// --refresh 时 show 先后读中证和证监会，只取一次中证数据。
func TestShowRefreshFetchesCSIOnce(t *testing.T) {
	up := &fakeUpstream{}
	useFakeStore(t, up)
	_, err := run(t, "show", "600584", "--refresh", "--json")
	require.NoError(t, err)
	require.Equal(t, 1, up.csiCalls)
	_, err = run(t, "show", "600584", "--json")
	require.NoError(t, err)
	require.Equal(t, 1, up.csiCalls, "有效期内不再取数")
	_, err = run(t, "members", "半导体", "--refresh", "--json")
	require.NoError(t, err)
	require.Equal(t, 2, up.csiCalls)
}

// 申万代码表里没有的代码：show 给出代码和说明。
func TestShowUnknownCode(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})
	old := NewStore
	NewStore = func(refresh bool) (*classify.Store, error) {
		store, err := old(refresh)
		if err != nil {
			return nil, err
		}
		fetch := store.FetchSW
		store.FetchSW = func(ctx context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
			industries, assignments, err := fetch(ctx)
			return industries, append(assignments, swsresearch.Assignment{Stock: "600000", Start: day("2024-01-01"), Code: "480301"}), err
		}
		return store, nil
	}
	data := runJSON(t, "show", "600000", "-s", "sw")
	item := data["results"].([]any)[0].(map[string]any)
	require.Equal(t, true, item["assignment"].(map[string]any)["unknown_code"])
	require.Contains(t, item["note"], "代码表")
	out, err := run(t, "show", "600000", "-s", "sw")
	require.NoError(t, err)
	require.Contains(t, out, "未知代码")
}
