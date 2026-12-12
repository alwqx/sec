package macro

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/nea"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func mockNEAFixtures(t *testing.T) {
	t.Helper()
	listHTML, err := os.ReadFile("../../provider/nea/testdata/list-ghs.htm")
	require.NoError(t, err)
	rel202610, err := os.ReadFile("../../provider/nea/testdata/release-202610.html")
	require.NoError(t, err)
	ghsJSON := `{"datasource":[{"showTitle":"2026年1-10月份全社会用电量同比增长3.7%","publishUrl":"../../20261123/c7b24ed8e9f84139bfdb5dc4a37325e2/c.html","publishTime":"2026-11-23 16:55:30"}]}`
	xwfbJSON := `{"datasource":[{"showTitle":"无关公告","publishUrl":"../20261120/other/c.html","publishTime":"2026-11-20 10:00:00"}]}`

	gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/index.htm").Reply(200).BodyString(string(listHTML))
	gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/ds_99a01b29f9a24ab58f7d64b36489500e.json").Reply(200).BodyString(ghsJSON)
	gock.New("https://www.nea.gov.cn").Get("/xwfb/index.htm").Reply(200).BodyString(`<html><body><ul data="datasource:4f3484af7ea244e7ab18d094856c82a6" preview="ds_"></ul></body></html>`)
	gock.New("https://www.nea.gov.cn").Get("/xwfb/ds_4f3484af7ea244e7ab18d094856c82a6.json").Reply(200).BodyString(xwfbJSON)
	gock.New("https://www.nea.gov.cn").Get("/20261123/c7b24ed8e9f84139bfdb5dc4a37325e2/c.html").Reply(200).BodyString(string(rel202610))
}

func TestElectricityConsumptionCLI(t *testing.T) {
	t.Run("table with sectors", func(t *testing.T) {
		defer gock.Off()
		mockNEAFixtures(t)
		var out bytes.Buffer
		root := NewMacroCLI()
		root.SetOut(&out)
		root.SetArgs([]string{"cn", "electricity-consumption", "--begin", "202610", "--end", "202610", "--sectors", "--no-cache"})
		require.NoError(t, root.Execute())
		text := out.String()
		require.Contains(t, text, "202610")
		require.Contains(t, text, "8709")
		require.Contains(t, text, "89442")
		require.Contains(t, text, "第一产业")
		require.Contains(t, text, "城乡居民生活")
		require.Contains(t, text, "来源：国家能源局")
		require.True(t, gock.IsDone())
	})

	t.Run("json output", func(t *testing.T) {
		defer gock.Off()
		mockNEAFixtures(t)
		var out bytes.Buffer
		root := NewMacroCLI()
		root.SetOut(&out)
		root.SetArgs([]string{"cn", "electricity-consumption", "--begin", "202610", "--end", "202610", "--json", "--no-cache"})
		require.NoError(t, root.Execute())
		var res nea.ElectricityResult
		require.NoError(t, json.Unmarshal(out.Bytes(), &res))
		require.Len(t, res.Observations, 1)
		require.Equal(t, 8709.0, *res.Observations[0].Value)
		require.Equal(t, 1.6, *res.Observations[0].YoY)
		require.Equal(t, 89442.0, *res.Observations[0].YTDValue)
		require.Equal(t, 3.7, *res.Observations[0].YTDGrowth)
		require.Len(t, res.Observations[0].MonthlySectors, 4)
	})

	t.Run("standard json headline and sectors", func(t *testing.T) {
		defer gock.Off()
		mockNEAFixtures(t)
		var out bytes.Buffer
		root := NewMacroCLI()
		root.SetOut(&out)
		root.SetArgs([]string{"cn", "electricity-consumption", "--begin", "202610", "--end", "202610", "--standard-json", "--no-cache"})
		require.NoError(t, root.Execute())
		var dataset macrodata.Dataset
		require.NoError(t, json.Unmarshal(out.Bytes(), &dataset))
		require.Equal(t, "CN", dataset.Region)
		require.Len(t, dataset.Series, 4)
		require.Equal(t, "国家能源局", dataset.Series[0].Publisher)
		require.Equal(t, "kWh_100_million", dataset.Series[0].Unit)
		requirePublicationJSON(t, out.Bytes())

		mockNEAFixtures(t)
		out.Reset()
		root2 := NewMacroCLI()
		root2.SetOut(&out)
		root2.SetArgs([]string{"cn", "electricity-consumption", "--begin", "202610", "--end", "202610", "--sectors", "--standard-json", "--no-cache"})
		require.NoError(t, root2.Execute())
		var withSectors macrodata.Dataset
		require.NoError(t, json.Unmarshal(out.Bytes(), &withSectors))
		require.Len(t, withSectors.Series, 20)
	})

	t.Run("sectors empty state skips empty table", func(t *testing.T) {
		defer gock.Off()
		listHTML, err := os.ReadFile("../../provider/nea/testdata/list-ghs.htm")
		require.NoError(t, err)
		emptyJSON := `{"datasource":[{"showTitle":"无关公告","publishUrl":"../20261120/other/c.html","publishTime":"2026-11-20 10:00:00"}]}`
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/index.htm").Reply(200).BodyString(string(listHTML))
		gock.New("https://www.nea.gov.cn").Get("/sjzz/ghs/ds_99a01b29f9a24ab58f7d64b36489500e.json").Reply(200).BodyString(emptyJSON)
		gock.New("https://www.nea.gov.cn").Get("/xwfb/index.htm").Reply(200).BodyString(`<html><body><ul data="datasource:4f3484af7ea244e7ab18d094856c82a6" preview="ds_"></ul></body></html>`)
		gock.New("https://www.nea.gov.cn").Get("/xwfb/ds_4f3484af7ea244e7ab18d094856c82a6.json").Reply(200).BodyString(emptyJSON)

		var out bytes.Buffer
		root := NewMacroCLI()
		root.SetOut(&out)
		root.SetArgs([]string{"cn", "electricity-consumption", "--begin", "202601", "--end", "202601", "--sectors", "--no-cache"})
		require.NoError(t, root.Execute())
		text := out.String()
		require.Contains(t, text, "所选月份暂无分产业与城乡居民生活用电量数据")
		require.NotContains(t, text, "分项")
	})

	t.Run("rejects period before earliest", func(t *testing.T) {
		var out bytes.Buffer
		root := NewMacroCLI()
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs([]string{"cn", "electricity-consumption", "--begin", "201110", "--end", "201112", "--no-cache"})
		err := root.Execute()
		require.Error(t, err)
		require.ErrorContains(t, err, nea.EarliestMonth)
	})
}
