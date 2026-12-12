package macro

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nbs"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

// mockStandardVolume 用 2026-12-11 录制的发布库响应模拟铁路货运量、发电量的目录、指标与数据请求。
func mockStandardVolume(t *testing.T, indicator string) {
	t.Helper()
	type step struct {
		path, fixture string
		params        map[string]string
	}
	steps := []step{
		{"/new/queryIndexTreeAsync", "root", map[string]string{"code": "1"}},
		{"/new/queryIndexTreeAsync", "categories", map[string]string{"code": "1", "pid": "fc982599aa684be7969d7b90b1bd0e84"}},
	}
	values := "rail-values"
	if indicator == "rail-freight" {
		steps = append(steps,
			step{"/new/queryIndexTreeAsync", "rail-catalogs", map[string]string{"code": "1", "pid": "54a7826037284f8d8905120290b80192"}},
			step{"/new/queryIndicatorsByCid", "rail-series", map[string]string{"cid": "4ffd205006714e39a08e9b725e7b15e7", "pageSize": "1000"}})
	} else {
		values = "power-values"
		steps = append(steps,
			step{"/new/queryIndexTreeAsync", "power-groups", map[string]string{"code": "1", "pid": "a8ac252ded0b45289261c98468e60234"}},
			step{"/new/queryIndexTreeAsync", "power-catalogs", map[string]string{"code": "1", "pid": "a4a27f0ac4424ba69e27070d4121cfec"}},
			step{"/new/queryIndicatorsByCid", "power-series", map[string]string{"cid": "1abb1cfea75847b8bf1a0e395d85966b", "pageSize": "1000"}})
	}
	for _, spec := range steps {
		raw, err := os.ReadFile("../../provider/nbs/testdata/" + spec.fixture + ".json")
		require.NoError(t, err)
		gock.New("https://data.stats.gov.cn").Get("/dg/website/publicrelease/web/external" + spec.path).MatchParams(spec.params).Reply(200).BodyString(string(raw))
	}
	raw, err := os.ReadFile("../../provider/nbs/testdata/" + values + ".json")
	require.NoError(t, err)
	gock.New("https://data.stats.gov.cn").Post("/dg/website/publicrelease/web/external/stream/esData").Reply(200).BodyString(string(raw))
}

func TestVolumeStandardCLI(t *testing.T) {
	defer gock.Off()
	for _, test := range []struct {
		indicator, unit string
		febYTD          float64
		febLevel        *float64
	}{
		{"rail-freight", "tonnes_10000", 82066, func() *float64 { v := 38241.0; return &v }()},
		{"power-generation", "kWh_100_million", 15717.9, nil},
	} {
		t.Run(test.indicator, func(t *testing.T) {
			mockStandardVolume(t, test.indicator)
			cmd := NewMacroCLI()
			cmd.SetArgs([]string{"cn", test.indicator, "--begin", "202601", "--end", "202603", "--standard-json", "--no-cache"})
			var out bytes.Buffer
			cmd.SetOut(&out)
			require.NoError(t, cmd.Execute())
			requirePublicationJSON(t, out.Bytes())
			var d macrodata.Dataset
			require.NoError(t, json.Unmarshal(out.Bytes(), &d))
			require.Equal(t, "CN", d.Region)
			require.Len(t, d.Series, 4)
			require.Len(t, d.Observations, 12)
			require.Equal(t, "cn."+test.indicator+".level", d.Series[0].ID)
			require.Equal(t, test.unit, d.Series[0].Unit)
			require.NotEmpty(t, d.Series[0].Publisher)
			require.NotEmpty(t, d.Series[0].Copyright)
			// 1 月四项均为空并带说明。
			for _, o := range d.Observations[:4] {
				require.Equal(t, "202601", o.Period)
				require.Nil(t, o.Value)
				require.Equal(t, "missing", o.Status)
				require.Contains(t, o.Note, "1月未单独发布")
			}
			require.Equal(t, test.febLevel, d.Observations[4].Value)
			require.Equal(t, test.febYTD, *d.Observations[6].Value)
			require.Equal(t, "202601", d.Observations[6].PeriodBegin)
			require.True(t, gock.IsDone())
		})
	}
}

func TestVolumeOutput(t *testing.T) {
	ytd, growth, zero := 15717.9, 4.1, 0.0
	items := []nbs.VolumeObservation{
		{Period: "202601", YTDPeriod: "202601-202601", Note: "1月未单独发布，1月数据并入2月累计值"},
		{Period: "202602", YTDPeriod: "202601-202602", YTDValue: &ytd, YTDGrowth: &growth, Note: "1—2月合并累计，不是2月单月值"},
		{Period: "202603", Value: &zero, YoY: &zero},
	}
	var out bytes.Buffer
	require.NoError(t, printVolume(&out, volumeCommands["power-generation"], items))
	for _, text := range []string{"当月（亿千瓦时）", "累计同比", "15717.9", "4.1", "—", "202601-202602", "规模以上工业", "1月未单独发布", "不是2月单月值", "不插值"} {
		require.Contains(t, out.String(), text)
	}
	out.Reset()
	require.NoError(t, printVolume(&out, volumeCommands["rail-freight"], nil))
	require.Contains(t, out.String(), "暂无铁路货运量")
}

func TestVolumeArguments(t *testing.T) {
	for _, name := range []string{"rail-freight", "power-generation"} {
		for _, args := range [][]string{
			{"cn", name, "--begin", "202613"},
			{"cn", name, "--begin", "202609", "--end", "202601"},
			{"cn", name, "--end", "20260101"},
			{"cn", name, "--standard-json", "--json", "--no-cache"},
			{"cn", name, "extra"},
		} {
			cmd := NewMacroCLI()
			cmd.SetArgs(args)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			require.Error(t, cmd.Execute(), args)
		}
	}
}
