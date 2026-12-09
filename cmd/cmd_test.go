package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/alwqx/sec/classify"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestPrintSecs(t *testing.T) {
	// 1. empty
	printSecs(os.Stdout, nil)
	printSecs(os.Stdout, []*sina.BasicSecurity{})

	// 2. common
	secs := []*sina.BasicSecurity{
		{
			Name:   "龙芯中科",
			ExCode: "SH688047",
		},
		{
			Name:   "立讯精密",
			ExCode: "SZ002475",
		},
	}
	printSecs(os.Stdout, secs)
}

func TestPrintDividends(t *testing.T) {
	// 1. nil or empty
	printDividends(os.Stdout, nil)
	printDividends(os.Stdout, []sina.Dividend{})

	dids := []sina.Dividend{
		{
			PublicDate:     "2024-07-04",
			RecordDate:     "2024-07-10",
			DividendedDate: "2024-07-11",
			Shares:         12,
			AddShares:      2.45,
			Bonus:          2.3,
		},
		{
			PublicDate:     "2023-07-04",
			RecordDate:     "2023-07-10",
			DividendedDate: "2023-07-11",
			Shares:         22,
			AddShares:      3.05,
			Bonus:          0.3,
		},
	}
	printDividends(os.Stdout, dids)
}

func TestVersionHandler(t *testing.T) {
	// version.Version=
	versionHandler(nil, nil)
}

// A 股的 --json 带今天的申万行业；查询失败时是 null 加说明。
func TestInfoJSONSWIndustry(t *testing.T) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	a := &classify.Assignment{Scheme: classify.SW2021, Code: "270107", Levels: []classify.Industry{
		{Code: "270000", Name: "电子", Level: 1}, {Code: "270100", Name: "半导体", Level: 2, ParentCode: "270000"},
		{Code: "270107", Name: "集成电路封测", Level: 3, ParentCode: "270100"}}}
	require.NoError(t, printInfoJSON(cmd, "SH600584", &sina.CorpProfile{Name: "长电科技"}, &types.InfoOptions{ExCode: "SH600584"}, a, "", &classify.GICSMapping{Sector: classify.GICSInfoTech, From: classify.SW2021, SourceCode: "270000", SourceName: "电子"}))
	var data struct {
		SWIndustry *classify.Assignment  `json:"sw_industry"`
		Note       *string               `json:"sw_industry_note"`
		GICS       *classify.GICSMapping `json:"gics"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &data))
	require.Equal(t, "集成电路封测", data.SWIndustry.Level(3))
	require.Nil(t, data.Note)
	require.Equal(t, "45", data.GICS.Sector.Code)

	out.Reset()
	require.NoError(t, printInfoJSON(cmd, "SH600584", &sina.CorpProfile{Name: "长电科技"}, &types.InfoOptions{ExCode: "SH600584"}, nil, "申万行业查询失败：超时", nil))
	var raw map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &raw))
	require.Contains(t, raw, "sw_industry")
	require.Nil(t, raw["sw_industry"])
	require.Equal(t, "申万行业查询失败：超时", raw["sw_industry_note"])
	require.Contains(t, raw, "gics")
	require.Nil(t, raw["gics"])
}
