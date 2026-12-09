package industry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/provider/csindex"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func day(text string) time.Time {
	t, _ := time.Parse(time.DateOnly, text)
	return t
}

type fakeUpstream struct {
	csiErr     error
	csiCalls   int
	cbondErr   error
	cbondCalls int
	usCalls    int
}

// useFakeStore 让命令读写临时目录，并用固定数据代替官网。
func useFakeStore(t *testing.T, up *fakeUpstream) {
	t.Helper()
	dir := t.TempDir()
	oldStore, oldNames, oldUS, oldResolve := NewStore, StockNames, NewUSFetcher, Resolve
	t.Cleanup(func() { NewStore, StockNames, NewUSFetcher, Resolve = oldStore, oldNames, oldUS, oldResolve })
	NewUSFetcher = func(context.Context) classify.USFetcher {
		return func(_ context.Context, ticker string) (classify.USCompany, error) {
			up.usCalls++
			switch ticker {
			case "AAPL":
				return classify.USCompany{CIK: 320193, Name: "Apple Inc.", SIC: "3571", SICDescription: "Electronic Computers"}, nil
			case "MSFT":
				return classify.USCompany{CIK: 789019, Name: "MICROSOFT CORP", SIC: "7372", SICDescription: "Services-Prepackaged Software"}, nil
			case "SPAC":
				return classify.USCompany{CIK: 1, Name: "Blank Check Corp", SIC: "6770", SICDescription: "Blank Checks"}, nil
			}
			return classify.USCompany{}, fmt.Errorf("%w：%s", classify.ErrUSNotFound, ticker)
		}
	}
	Resolve = func(_ context.Context, key string) ([]*sina.BasicSecurity, error) {
		switch key {
		case "AAPL", "苹果":
			return []*sina.BasicSecurity{{ExCode: "$aapl", Name: "苹果", SecurityType: types.SecurityTypeStock}}, nil
		case "SPAC":
			return []*sina.BasicSecurity{{ExCode: "$spac", Name: "", SecurityType: types.SecurityTypeStock}}, nil
		case "腾讯控股":
			return []*sina.BasicSecurity{{ExCode: "hk00700", Name: "腾讯控股", SecurityType: types.SecurityTypeStock}}, nil
		}
		return nil, nil
	}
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
			FetchHK: func(context.Context) ([]eastmoney.HKIndustry, error) {
				return []eastmoney.HKIndustry{
					{Code: "00700", Name: "腾讯控股", Industry: "软件服务"},
					{Code: "00981", Name: "中芯国际", Industry: "半导体"},
					{Code: "00005", Name: "汇丰控股", Industry: "银行"},
				}, nil
			},
			FetchCBonds: func(context.Context) ([]eastmoney.ConvertibleBond, error) {
				up.cbondCalls++
				if up.cbondErr != nil {
					return nil, up.cbondErr
				}
				return []eastmoney.ConvertibleBond{
					{
						Code: "113600", ExCode: "SH113600", Name: "长电转债", BondType: "可转债-普通可转债",
						StockCode: "600584", StockExCode: "SH600584", StockName: "长电科技",
						ListingDate: "2023-06-01",
					},
					{
						Code: "110059", ExCode: "SH110059", Name: "长电旧债", BondType: "可转债-普通可转债",
						StockCode: "600584", StockExCode: "SH600584", StockName: "长电科技",
						ListingDate: "2020-01-01", DelistDate: "2024-01-01", Expired: true,
					},
					{
						Code: "132026", ExCode: "SH132026", Name: "中芯EB", BondType: "可交换债券-普通可交换债",
						Exchangeable: true, Issuer: "某股东集团",
						StockCode: "688981", StockExCode: "", StockName: "中芯国际", // StockExCode 为空时退回 StockCode
						ListingDate: "2022-08-01",
					},
					{
						Code: "125302", ExCode: "SZ125302", Name: "无正股转债", BondType: "可转债-普通可转债",
						ListingDate: "2019-01-01", DelistDate: "2023-01-01", Expired: true,
					},
					{
						Code: "404001", ExCode: "NQ404001", Name: "退市转债NQ", BondType: "可转债-普通可转债",
						StockCode: "400194", StockExCode: "NQ400194", StockName: "R退股1",
						ListingDate: "2023-09-18", DelistDate: "2024-08-20", Expired: true,
					},
				}, nil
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
	_, err = run(t, "list", "-s", "xyz")
	require.ErrorContains(t, err, "不支持的分类口径")
	data = runJSON(t, "list", "-s", "gics")
	require.Len(t, data["results"], 11)
	require.Equal(t, "Energy", data["results"].([]any)[0].(map[string]any)["en_name"])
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
	require.Len(t, results, 4)
	gics := results[3].(map[string]any)
	require.Equal(t, "gics", gics["scheme"])
	require.Equal(t, "45", gics["assignment"].(map[string]any)["code"])
	require.Equal(t, "sw2021", gics["gics"].(map[string]any)["from"])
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

func TestShowCBond(t *testing.T) {
	defer gock.Off()
	up := &fakeUpstream{}
	useFakeStore(t, up)

	// 1. 在市可交换债：按标的股票查询三套口径。
	data := runJSON(t, "show", "132026")
	require.Equal(t, "SH132026", data["ex_code"])
	require.Equal(t, "中芯EB", data["name"])
	bond := data["bond"].(map[string]any)
	require.Equal(t, true, bond["exchangeable"])
	require.Equal(t, "在市", bond["status"])
	require.Equal(t, "SH688981", bond["stock_ex_code"])
	results := data["results"].([]any)
	require.Equal(t, "270101", results[0].(map[string]any)["assignment"].(map[string]any)["code"])
	require.Equal(t, "45301030", results[1].(map[string]any)["assignment"].(map[string]any)["code"])

	out, err := run(t, "show", "132026", "-s", "sw")
	require.NoError(t, err)
	require.Contains(t, out, "中芯EB（可交换债，在市）")
	require.Contains(t, out, "标的股票：SH688981 中芯国际")
	require.Contains(t, out, "电子 > 半导体 > 分立器件")

	// 2. 已退市转债：查今天显示已退市，仍返回正股当前行业；查历史日期按当时正股行业与存续状态返回。
	data = runJSON(t, "show", "110059", "-s", "sw")
	require.Equal(t, "已退市", data["bond"].(map[string]any)["status"])
	require.Equal(t, "270101", data["results"].([]any)[0].(map[string]any)["assignment"].(map[string]any)["code"])

	data = runJSON(t, "show", "110059", "--date", "20221231", "-s", "sw")
	require.Equal(t, "在市", data["bond"].(map[string]any)["status"])
	require.Equal(t, "270102", data["results"].([]any)[0].(map[string]any)["assignment"].(map[string]any)["code"], "2022-12-31 时正股在半导体材料")

	// 3. 按简称查询（新浪搜索无 A 股结果时回退到可转债列表）。
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).BodyString(`var suggestvalue="";`)
	data = runJSON(t, "show", "中芯EB", "-s", "sw")
	require.Equal(t, "SH132026", data["ex_code"])

	// 4. 缺少正股代码或非 A 股正股时，不拉取行业数据并明确说明原因。
	csiBefore := up.csiCalls
	data = runJSON(t, "show", "125302")
	item := data["results"].([]any)[0].(map[string]any)
	require.Nil(t, item["assignment"])
	require.Contains(t, item["note"], "缺少正股代码")
	require.Equal(t, csiBefore, up.csiCalls, "缺少正股代码时不必拉取中证数据")

	data = runJSON(t, "show", "404001")
	item = data["results"].([]any)[0].(map[string]any)
	require.Nil(t, item["assignment"])
	require.Contains(t, item["note"], "不是沪深北 A 股")

	// 5. 不存在的可转债代码报错。
	_, err = run(t, "show", "119999")
	require.ErrorContains(t, err, "未找到可转债或可交换债")

	// 6. 按简称查询时若可转债列表加载失败，不静默吞错。
	useFakeStore(t, &fakeUpstream{cbondErr: errors.New("东财不可达")})
	gock.New("https://suggest3.sinajs.cn").Get("/suggest/").Reply(200).BodyString(`var suggestvalue="";`)
	_, err = run(t, "show", "南银转债")
	require.ErrorContains(t, err, "获取可转债列表失败")
	require.ErrorContains(t, err, "东财不可达")
}

func TestMembersIncludeCB(t *testing.T) {
	useFakeStore(t, &fakeUpstream{})

	// 不加 --include-cb 时输出不含可转债，也不带 include_cb/bond_count。
	plain := runJSON(t, "members", "半导体")
	require.Nil(t, plain["include_cb"])
	require.Nil(t, plain["bond_count"])
	require.Len(t, plain["results"], 3)

	// 加 --include-cb：包含在市的长电转债和可交换债中芯EB，不含已退市的长电旧债。
	data := runJSON(t, "members", "半导体", "--include-cb")
	require.Equal(t, true, data["include_cb"])
	require.Equal(t, 2.0, data["bond_count"])
	results := data["results"].([]any)
	require.Len(t, results, 5, "3 只股票 + 2 只在市转债/可交换债")
	require.Equal(t, "stock", results[0].(map[string]any)["type"])
	cb := results[3].(map[string]any)
	require.Equal(t, "SH113600", cb["ex_code"])
	require.Equal(t, "cb", cb["type"])
	require.Equal(t, "SH600584", cb["underlying"])
	require.Equal(t, true, cb["listed"])
	eb := results[4].(map[string]any)
	require.Equal(t, "SH132026", eb["ex_code"])
	require.Equal(t, "eb", eb["type"])
	require.Equal(t, "SH688981", eb["underlying"])

	// --include-cb --all：同时保留已退市的长电旧债，且 listed 为 false。
	allData := runJSON(t, "members", "半导体", "--include-cb", "--all")
	require.Equal(t, 3.0, allData["bond_count"])
	allResults := allData["results"].([]any)
	delistedBond := allResults[4].(map[string]any)
	require.Equal(t, "SH110059", delistedBond["ex_code"])
	require.Equal(t, false, delistedBond["listed"])

	// 按历史日期查询：2022-12-31 时 600584 在半导体材料，只有长电旧债在市（长电转债尚未上市）。
	hist := runJSON(t, "members", "半导体材料", "--date", "20221231", "--include-cb")
	require.Equal(t, 1.0, hist["bond_count"])
	histResults := hist["results"].([]any)
	require.Len(t, histResults, 2, "600584 + SH110059")
	require.Equal(t, "SH110059", histResults[1].(map[string]any)["ex_code"])

	// 文本输出带类型列和正股列。
	out, err := run(t, "members", "半导体", "--include-cb")
	require.NoError(t, err)
	require.Contains(t, out, "股票 3 只，可转债/可交换债 2 只")
	require.Contains(t, out, "可转债")
	require.Contains(t, out, "可交换债")
	require.Contains(t, out, "SH688981 中芯国际")
}

func TestShowForeign(t *testing.T) {
	up := &fakeUpstream{}
	useFakeStore(t, up)
	data := runJSON(t, "show", "AAPL")
	require.Equal(t, "us", data["market"])
	require.Equal(t, "AAPL", data["ex_code"])
	require.Equal(t, "苹果", data["name"])
	require.Equal(t, "3571", data["sic"])
	gics := data["gics"].(map[string]any)
	require.Equal(t, "45", gics["sector"].(map[string]any)["code"])
	require.Equal(t, "sic", gics["from"])

	// 第二次读缓存，不再访问 SEC。
	out, err := run(t, "show", "苹果")
	require.NoError(t, err)
	require.Equal(t, 1, up.usCalls)
	require.Contains(t, out, "3571 Electronic Computers")
	require.Contains(t, out, "45 信息技术（Information Technology）")

	// 空白支票公司没有对应的板块。
	data = runJSON(t, "show", "SPAC")
	require.Nil(t, data["gics"])
	require.Contains(t, data["note"], "没有对应的 GICS 一级板块")
	require.Equal(t, "Blank Check Corp", data["name"])

	data = runJSON(t, "show", "700")
	require.Equal(t, "hk", data["market"])
	require.Equal(t, "HK00700", data["ex_code"])
	require.Equal(t, "软件服务", data["industry"])
	require.Equal(t, "45", data["gics"].(map[string]any)["sector"].(map[string]any)["code"])
	data = runJSON(t, "show", "腾讯控股")
	require.Equal(t, "HK00700", data["ex_code"])
	_, err = run(t, "show", "09999")
	require.ErrorContains(t, err, "没有 HK09999 的所属行业")

	// A 股只查 GICS 时只输出 GICS 一级这一项。
	data = runJSON(t, "show", "600584", "-s", "gics")
	results := data["results"].([]any)
	require.Len(t, results, 1)
	require.Equal(t, "45", results[0].(map[string]any)["assignment"].(map[string]any)["code"])
}

func TestMembersGICS(t *testing.T) {
	up := &fakeUpstream{}
	useFakeStore(t, up)
	// 还没有美股缓存时提示怎么补上。
	out, err := run(t, "members", "信息技术", "-s", "gics", "--market", "us")
	require.NoError(t, err)
	require.Contains(t, out, "本地还没有美股 SIC 缓存，没有列出美股：用 --us")

	data := runJSON(t, "members", "信息技术", "-s", "gics", "--us", "AAPL,MSFT,NOPE")
	require.Equal(t, "45", data["sector"].(map[string]any)["code"])
	counts := data["counts"].(map[string]any)
	require.Equal(t, 3.0, counts["a"], "600584、688981 和今天进入申万的新股，600171 已退市被排除")
	require.Equal(t, 2.0, counts["hk"], "腾讯（软件服务）、中芯（半导体）")
	require.Equal(t, 2.0, counts["us"])
	results := data["results"].([]any)
	require.Len(t, results, 7)
	first := results[0].(map[string]any)
	require.Equal(t, "a", first["market"])
	require.Equal(t, "SH600584", first["ex_code"])
	require.Contains(t, first["source"], "申万2021 电子 > 半导体")
	last := results[6].(map[string]any)
	require.Equal(t, "MSFT", last["ex_code"])
	require.Equal(t, "7372", last["source_code"])
	require.Contains(t, data["notes"], "美股 NOPE 查询 SIC 失败：SEC EDGAR 没有这个股票代码：NOPE")

	// 查不到的代码不算进缓存的股票列表，也不再提示失败。
	data = runJSON(t, "members", "45", "-s", "gics", "--market", "us")
	require.NotContains(t, fmt.Sprint(data["notes"]), "NOPE")

	// 美股范围是本地缓存：不加 --us 也能列出，且不再访问 SEC。
	calls := up.usCalls
	data = runJSON(t, "members", "45", "-s", "gics", "--market", "us")
	require.Equal(t, 2.0, data["counts"].(map[string]any)["us"])
	require.Equal(t, calls, up.usCalls)

	// 中证口径、其他板块、文本输出。
	data = runJSON(t, "members", "Information Technology", "-s", "gics", "--market", "a", "--a-scheme", "csi")
	require.Equal(t, 2.0, data["counts"].(map[string]any)["a"])
	data = runJSON(t, "members", "金融", "-s", "gics", "--market", "hk,us")
	require.Equal(t, 1.0, data["counts"].(map[string]any)["hk"])
	require.Equal(t, 0.0, data["counts"].(map[string]any)["us"])
	out, err = run(t, "members", "信息技术", "-s", "gics")
	require.NoError(t, err)
	require.Contains(t, out, "GICS 一级 45 信息技术（Information Technology）")
	require.Contains(t, out, "腾讯控股")
	require.Contains(t, out, "Apple Inc.")

	_, err = run(t, "members", "信息技术", "-s", "gics", "--market", "jp")
	require.ErrorContains(t, err, "--market 只支持")
	_, err = run(t, "members", "信息技术", "-s", "gics", "--a-scheme", "csrc")
	require.ErrorContains(t, err, "--a-scheme 只支持")
	_, err = run(t, "members", "科技", "-s", "gics")
	require.ErrorContains(t, err, "GICS 一级里没有")
}

func TestClassifyCrossBorderETF(t *testing.T) {
	up := &fakeUpstream{}
	useFakeStore(t, up)
	oldHoldings := FetchFundHoldings
	t.Cleanup(func() { FetchFundHoldings = oldHoldings })
	FetchFundHoldings = func(_ context.Context, code string) (*eastmoney.FundHoldingsReport, error) {
		return &eastmoney.FundHoldingsReport{Code: code, ReportDate: "2026-06-30", Full: true, Holdings: []eastmoney.FundHolding{
			{Code: "AAPL", Name: "苹果", Weight: 40}, {Code: "MSFT", Name: "微软", Weight: 30},
			{Code: "00005", Name: "汇丰控股", Weight: 20}, {Code: "NOPE", Name: "查不到", Weight: 10},
		}}, nil
	}
	res := ClassifyETF(context.Background(), classify.ETFInput{Code: "513100", Name: "纳指ETF", Type: "指数型-海外股票", Tracking: "纳斯达克100指数", Listed: true})
	require.NotNil(t, res)
	require.Equal(t, classify.ETFCategoryCrossBorder, res.Category)
	exp := res.Exposure
	require.NotNil(t, exp)
	require.Equal(t, classify.GICS, exp.Scheme)
	require.Equal(t, "信息技术", exp.PrimaryL1)
	require.Equal(t, 90.0, exp.CoveredWeight)
	require.Equal(t, 1, exp.UnmatchedCount)
	require.Contains(t, exp.Note, "1 只美股持仓（占净值 10.00%）在 SEC EDGAR 查不到 SIC")
	require.Equal(t, "金融", exp.Level1[1].Name)

	// 查不到的代码已负缓存，第二次不再访问 SEC。
	calls := up.usCalls
	res = ClassifyETF(context.Background(), classify.ETFInput{Code: "513100", Name: "纳指ETF", Type: "指数型-海外股票", Tracking: "纳斯达克100指数", Listed: true})
	require.Equal(t, calls, up.usCalls)
	require.Contains(t, res.Exposure.Note, "查不到 SIC")

	// 超时没来得及查询的持仓写明占净值的比例。
	oldBudget := usLookupBudget
	t.Cleanup(func() { usLookupBudget = oldBudget })
	usLookupBudget = 0
	FetchFundHoldings = func(_ context.Context, code string) (*eastmoney.FundHoldingsReport, error) {
		return &eastmoney.FundHoldingsReport{Code: code, ReportDate: "2026-06-30", Full: true, Holdings: []eastmoney.FundHolding{
			{Code: "AAPL", Name: "苹果", Weight: 40}, {Code: "AMZN", Name: "亚马逊", Weight: 15}, {Code: "TSLA", Name: "特斯拉", Weight: 5},
		}}, nil
	}
	res = ClassifyETF(context.Background(), classify.ETFInput{Code: "513100", Name: "纳指ETF", Type: "指数型-海外股票", Tracking: "纳斯达克100指数", Listed: true})
	require.Contains(t, res.Exposure.Note, "2 只美股持仓（占净值 20.00%）在 0s 内没来得及查询 SIC")
	require.Contains(t, res.Exposure.Note, "头部板块可能偏高")
}
