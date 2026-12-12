package nbs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 目录与系列 ID 取自 2026-12-11 录制的发布库响应（testdata/rail-*.json、power-*.json）。
const (
	monthlyRootID    = "fc982599aa684be7969d7b90b1bd0e84"
	transportGroupID = "54a7826037284f8d8905120290b80192"
	railCatalogID    = "4ffd205006714e39a08e9b725e7b15e7"
	energyGroupID    = "a8ac252ded0b45289261c98468e60234"
	energyProductsID = "a4a27f0ac4424ba69e27070d4121cfec"
	powerCatalogID   = "1abb1cfea75847b8bf1a0e395d85966b"
)

type volumeFixture struct {
	trees              map[string]string
	catalog, root      string
	seriesFile, values string
	ids                []string
}

var volumeFixtures = map[string]volumeFixture{
	"rail-freight": {
		trees:   map[string]string{"": "root", monthlyRootID: "categories", transportGroupID: "rail-catalogs"},
		catalog: railCatalogID, root: transportGroupID, seriesFile: "rail-series", values: "rail-values",
		ids: []string{"b8ae070718be4f42a24012af242270cc", "c72310105ec04c30935b9a109f68d828", "f04350a7781b4ba5a68b52a66e783a07", "32d7197bb3674316ab843030a6cf1276"},
	},
	"power-generation": {
		trees:   map[string]string{"": "root", monthlyRootID: "categories", energyGroupID: "power-groups", energyProductsID: "power-catalogs"},
		catalog: powerCatalogID, root: energyGroupID, seriesFile: "power-series", values: "power-values",
		ids: []string{"baafe3a9a09d4b39a366e5b625574aea", "a4c1c4e322c040488527169fb322844c", "5cc686f383d84ed9bd11f4293ab4170e", "619254b0b9f24a5aa0c336bdf5998c4e"},
	},
}

func volumeServer(t *testing.T, f volumeFixture, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return volumeServerDates(t, f, calls, "202412MM-202603MM")
}

func volumeServerDates(t *testing.T, f volumeFixture, calls *atomic.Int32, dates string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/new/queryIndexTreeAsync":
			name, ok := f.trees[r.URL.Query().Get("pid")]
			if !ok {
				http.Error(w, "错误目录", 400)
				return
			}
			w.Write(fixture(t, name))
		case "/new/queryIndicatorsByCid":
			if r.URL.Query().Get("cid") != f.catalog {
				http.Error(w, "错误指标目录", 400)
				return
			}
			w.Write(fixture(t, f.seriesFile))
		case "/stream/esData":
			var body struct {
				IDs     []string `json:"indicatorIds"`
				Dates   []string `json:"dts"`
				Catalog string   `json:"cid"`
				Root    string   `json:"rootId"`
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Dates) != 1 || body.Dates[0] != dates || body.Catalog != f.catalog || body.Root != f.root {
				http.Error(w, "错误查询参数", 400)
				return
			}
			require.Equal(t, f.ids, body.IDs, "只能按名称选中全国四项系列，不混入其他运输方式或电源分项")
			w.Write(fixture(t, f.values))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestRailFreight(t *testing.T) {
	var calls atomic.Int32
	server := volumeServer(t, volumeFixtures["rail-freight"], &calls)
	defer server.Close()
	client := NewClient(t.TempDir())
	client.baseURL = server.URL
	req := VolumeRequest{"202412", "202603"}
	items, err := client.RailFreight(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, items, 16)
	byPeriod := map[string]VolumeObservation{}
	for _, item := range items {
		byPeriod[item.Period] = item
		require.Equal(t, "rail-freight", item.Indicator)
		require.Equal(t, "万吨", item.ValueUnit)
		require.Equal(t, railCatalogID, item.CatalogID)
	}
	require.Equal(t, "202412", items[0].Period)
	require.Equal(t, "202603", items[15].Period)
	// 2025 年 1、2 月合并发布：1 月全空，2 月只有累计值。
	jan25 := byPeriod["202501"]
	require.Nil(t, jan25.Value)
	require.Nil(t, jan25.YTDValue)
	require.Equal(t, volumeJanNote, jan25.Note)
	feb25 := byPeriod["202502"]
	require.Nil(t, feb25.Value)
	require.Nil(t, feb25.YoY)
	require.Equal(t, 80790.0, *feb25.YTDValue)
	require.Equal(t, 0.3, *feb25.YTDGrowth)
	require.Equal(t, "202501-202502", feb25.YTDPeriod)
	require.Equal(t, volumeFebNote, feb25.Note)
	// 2026 年 2 月单独发布当月值，1 月仍不单独发布，也不用累计值反推。
	jan26 := byPeriod["202601"]
	require.Nil(t, jan26.Value)
	require.Equal(t, volumeJanNote, jan26.Note)
	feb26 := byPeriod["202602"]
	require.Equal(t, 38241.0, *feb26.Value)
	require.Equal(t, -0.6, *feb26.YoY)
	require.Equal(t, 82066.0, *feb26.YTDValue)
	require.Empty(t, feb26.Note)
	mar26 := byPeriod["202603"]
	require.Equal(t, 46036.0, *mar26.Value)
	require.Equal(t, 128102.0, *mar26.YTDValue)
	require.Equal(t, 3.4, *mar26.YoY)
	require.Equal(t, 2.2, *mar26.YTDGrowth)
	require.Empty(t, mar26.Note)
	require.Equal(t, int32(5), calls.Load())

	cached, err := client.RailFreight(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, items, cached)
	require.Equal(t, int32(5), calls.Load())
	client.Refresh = true
	_, err = client.RailFreight(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, int32(10), calls.Load())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.RailFreight(ctx, req)
	require.ErrorIs(t, err, context.Canceled)
}

func TestPowerGeneration(t *testing.T) {
	var calls atomic.Int32
	server := volumeServer(t, volumeFixtures["power-generation"], &calls)
	defer server.Close()
	client := NewClient("")
	client.baseURL = server.URL
	items, err := client.PowerGeneration(context.Background(), VolumeRequest{"202412", "202603"})
	require.NoError(t, err)
	require.Len(t, items, 16)
	require.Equal(t, int32(6), calls.Load(), "四级目录、指标列表与数据各一次")
	byPeriod := map[string]VolumeObservation{}
	for _, item := range items {
		byPeriod[item.Period] = item
		require.Equal(t, "power-generation", item.Indicator)
		require.Equal(t, "亿千瓦时", item.ValueUnit)
		require.False(t, item.SeasonallyAdjusted)
	}
	for _, month := range []string{"202501", "202601"} {
		require.Nil(t, byPeriod[month].Value)
		require.Nil(t, byPeriod[month].YTDValue)
		require.Equal(t, volumeJanNote, byPeriod[month].Note)
	}
	feb := byPeriod["202602"]
	require.Nil(t, feb.Value)
	require.Nil(t, feb.YoY)
	require.Equal(t, 15717.9, *feb.YTDValue)
	require.Equal(t, 4.1, *feb.YTDGrowth)
	require.Equal(t, volumeFebNote, feb.Note)
	dec := byPeriod["202512"]
	require.Equal(t, 8586.2, *dec.Value)
	require.Equal(t, 97158.8, *dec.YTDValue)
	require.Equal(t, 0.1, *dec.YoY)
	require.Equal(t, 2.2, *dec.YTDGrowth)
	require.Equal(t, "202501-202512", dec.YTDPeriod)
}

func volumeSamples(t *testing.T) ([]valueRow, []series) {
	t.Helper()
	var response struct {
		Data []valueRow `json:"data"`
	}
	var metadata struct {
		Data struct {
			List []series `json:"list"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(fixture(t, "power-values"), &response))
	require.NoError(t, json.Unmarshal(fixture(t, "power-series"), &metadata))
	return response.Data, metadata.Data.List[:4]
}

func TestVolumeValues(t *testing.T) {
	spec := volumeSpecs["power-generation"]
	req := VolumeRequest{"202603", "202603"}
	for _, test := range []struct {
		name, raw string
		field     int
		fail      bool
	}{
		{"zero", `0`, 0, false}, {"missing", `"--"`, 0, false},
		{"negative-growth", `"-20.5"`, 2, false}, {"negative-value", `-1`, 0, true},
		{"negative-ytd", `-1`, 1, true}, {"invalid", `"NaN"`, 3, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows, selected := volumeSamples(t)
			rows[0].Values[test.field].Value = json.RawMessage(test.raw)
			items, err := parseVolume(rows, spec, req, "catalog", selected, time.Time{})
			if test.fail {
				require.Error(t, err)
				require.Nil(t, items)
				return
			}
			require.NoError(t, err)
			require.Len(t, items, 1)
			switch test.name {
			case "zero":
				require.Equal(t, 0.0, *items[0].Value)
			case "missing":
				require.Nil(t, items[0].Value)
			case "negative-growth":
				require.Equal(t, -20.5, *items[0].YoY)
			}
		})
	}
	rows, selected := volumeSamples(t)
	rows[0].Values = rows[0].Values[1:]
	items, err := parseVolume(rows, spec, req, "catalog", selected, time.Time{})
	require.NoError(t, err)
	require.Nil(t, items[0].Value, "缺少当期值时不能用累计值补值")
	rows, selected = volumeSamples(t)
	rows = append(rows, rows[0])
	_, err = parseVolume(rows, spec, req, "catalog", selected, time.Time{})
	require.ErrorContains(t, err, "重复月份")
	rows, selected = volumeSamples(t)
	rows[0].Values = append(rows[0].Values, rows[0].Values[0])
	_, err = parseVolume(rows, spec, req, "catalog", selected, time.Time{})
	require.ErrorContains(t, err, "重复观测值")
	rows, selected = volumeSamples(t)
	rows[0].Code = "202613MM"
	_, err = parseVolume(rows, spec, req, "catalog", selected, time.Time{})
	require.ErrorContains(t, err, "无效")
	_, err = parseVolume(rows, spec, req, "catalog", selected[:3], time.Time{})
	require.ErrorContains(t, err, "元数据不完整")
	_, err = NewClient("").PowerGeneration(context.Background(), VolumeRequest{"202609", "202601"})
	require.ErrorContains(t, err, "不能晚于")
}

func TestVolumeMetadataErrors(t *testing.T) {
	for _, mode := range []string{"missing", "truncated", "duplicate", "catalog"} {
		t.Run(mode, func(t *testing.T) {
			var metadata struct {
				Data struct {
					Total int      `json:"total"`
					List  []series `json:"list"`
				} `json:"data"`
				Success bool `json:"success"`
			}
			require.NoError(t, json.Unmarshal(fixture(t, "rail-series"), &metadata))
			tree := `{"success":true,"data":[{"_id":"any","_name":"月度数据"},{"_id":"any","_name":"交通运输"},{"_id":"any","_name":"货物运输量"}]}`
			switch mode {
			case "missing":
				// 删掉铁路当期值后，不能退而选用其他运输方式的货运量。
				list := metadata.Data.List[:0]
				for _, s := range metadata.Data.List {
					if compact(s.Name) != "铁路货运量_当期值(万吨)" {
						list = append(list, s)
					}
				}
				metadata.Data.List = list
				metadata.Data.Total = len(list)
			case "truncated":
				metadata.Data.Total++
			case "duplicate":
				metadata.Data.List = append(metadata.Data.List, metadata.Data.List[4])
				metadata.Data.Total++
			case "catalog":
				tree = `{"success":true,"data":[{"_id":"any","_name":"月度数据"},{"_id":"any","_name":"交通运输"}]}`
			}
			raw, err := json.Marshal(metadata)
			require.NoError(t, err)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/new/queryIndexTreeAsync":
					w.Write([]byte(tree))
				case "/new/queryIndicatorsByCid":
					w.Write(raw)
				default:
					http.Error(w, "不应发起数据请求", 400)
				}
			}))
			defer server.Close()
			client := NewClient("")
			client.baseURL = server.URL
			items, err := client.RailFreight(context.Background(), VolumeRequest{"202601", "202609"})
			require.Error(t, err)
			require.Nil(t, items)
		})
	}
}

// 截至月为 1 月时多取同年 2 月判断合并发布，但只输出请求范围内的月份。
func TestVolumeJanuaryOnlyQueriesFebruary(t *testing.T) {
	var calls atomic.Int32
	server := volumeServerDates(t, volumeFixtures["power-generation"], &calls, "202501MM-202502MM")
	defer server.Close()
	client := NewClient("")
	client.baseURL = server.URL
	items, err := client.PowerGeneration(context.Background(), VolumeRequest{"202501", "202501"})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "202501", items[0].Period)
	require.Nil(t, items[0].Value)
	require.Equal(t, volumeJanNote, items[0].Note)
}

func TestVolumeNotesOnlyForCombinedRelease(t *testing.T) {
	spec := volumeSpecs["power-generation"]
	_, selected := volumeSamples(t)
	row := func(code string, values ...string) valueRow {
		r := valueRow{Code: code}
		for i, s := range selected {
			r.Values = append(r.Values, struct {
				ID    string          `json:"_id"`
				Area  string          `json:"da"`
				Value json.RawMessage `json:"value"`
			}{s.ID, "000000000000", json.RawMessage(values[i])})
		}
		return r
	}
	empty := []string{`""`, `""`, `""`, `""`}
	// 1996 年整年缺失：1、2 月都空，不是合并发布，不能加说明。
	rows := []valueRow{row("199601MM", empty...), row("199602MM", empty...), row("199603MM", empty...)}
	items, err := parseVolume(rows, spec, VolumeRequest{"199601", "199603"}, "catalog", selected, time.Time{})
	require.NoError(t, err)
	require.Len(t, items, 3)
	for _, item := range items {
		require.Nil(t, item.Value)
		require.Nil(t, item.YTDValue)
		require.Empty(t, item.Note, item.Period)
	}
	// 2 月尚未发布（整行缺失）时，1 月空值不能断言并入合并发布；请求范围内缺失的最新月份不补虚构记录。
	rows = []valueRow{row("202512MM", `"8586.2"`, `"97158.8"`, `"0.1"`, `"2.2"`), row("202601MM", empty...)}
	items, err = parseVolume(rows, spec, VolumeRequest{"202512", "202602"}, "catalog", selected, time.Time{})
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "202601", items[1].Period)
	require.Empty(t, items[1].Note)
	// 同年 2 月有累计值时 1 月才标注合并发布。
	rows = append(rows, row("202602MM", `""`, `"15717.9"`, `""`, `"4.1"`))
	items, err = parseVolume(rows, spec, VolumeRequest{"202512", "202602"}, "catalog", selected, time.Time{})
	require.NoError(t, err)
	require.Len(t, items, 3)
	require.Equal(t, volumeJanNote, items[1].Note)
	require.Equal(t, volumeFebNote, items[2].Note)
}
