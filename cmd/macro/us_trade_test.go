package macro

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/alwqx/sec/provider/fred"
	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestUSTradeCLI(t *testing.T) {
	defer gock.Off()
	for _, real := range []bool{false, true} {
		name, begin, end, ids := "us-trade-monthly.csv", "202608", "202609", "BOPTEXP,BOPTIMP,BOPGSTB,BOPGEXP,BOPGIMP,BOPGTB,BOPSEXP,BOPSIMP,BOPSTB"
		if real {
			name, begin, end, ids = "us-trade-quarterly.csv", "2026Q2", "2026Q3", "EXPGSC1,IMPGSC1,NETEXC,A253RX1Q020SBEA,A255RX1Q020SBEA,A646RX1Q020SBEA,B656RX1Q020SBEA"
		}
		raw, err := os.ReadFile("../../provider/fred/testdata/" + name)
		require.NoError(t, err)
		for _, component := range []string{"total", "goods", "services"} {
			for _, asJSON := range []bool{false, true} {
				gock.New("https://fred.stlouisfed.org").Get("/graph/fredgraph.csv").MatchParam("id", ids).MatchHeader("User-Agent", "curl").Reply(200).BodyString(string(raw))
				cmd := newUSTradeCommand(real)
				args := []string{"--begin", begin, "--end", end, "--component", component, "--no-cache", "--refresh"}
				if asJSON {
					args = append(args, "--json")
				}
				cmd.SetArgs(args)
				var out bytes.Buffer
				cmd.SetOut(&out)
				require.NoError(t, cmd.Execute())
				if asJSON {
					var got fred.TradeResult
					require.NoError(t, json.Unmarshal(out.Bytes(), &got))
					requirePublicationJSON(t, out.Bytes())
					require.Len(t, got.Observations, 2)
					require.Equal(t, component, got.Component)
					require.Nil(t, got.PublishedAt)
					require.Nil(t, got.RevisionID)
					require.Nil(t, got.Observations[1].Exports)
					require.NotNil(t, got.Observations[0].Exports)
					if real && component != "total" {
						require.Nil(t, got.Observations[0].Balance)
					} else {
						require.NotNil(t, got.Observations[0].Balance)
					}
				} else {
					for _, text := range []string{"出口", "进口", "余额较上期变化", "空值", "FRED", "—"} {
						require.Contains(t, out.String(), text)
					}
					if real {
						require.Contains(t, out.String(), "2017年链式美元")
						require.Contains(t, out.String(), "季调折年")
						require.Contains(t, out.String(), "2026Q2")
					} else {
						require.Contains(t, out.String(), "2026-08")
						require.Contains(t, out.String(), "不折年")
					}
				}
			}
		}
	}
	require.True(t, gock.IsDone())
}

func TestUSTradeDatesAndArguments(t *testing.T) {
	for _, real := range []bool{false, true} {
		badDates := []string{"2026Q0", "202601", "1946Q4", "2999Q1"}
		if !real {
			badDates = []string{"2026Q1", "202613", "199112", "299901"}
		}
		for _, date := range badDates {
			cmd := newUSTradeCommand(real)
			cmd.SetArgs([]string{"--end", date})
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			require.Error(t, cmd.Execute())
		}
		for _, args := range [][]string{{"--component", "other"}, {"extra"}} {
			cmd := newUSTradeCommand(real)
			cmd.SetArgs(args)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			require.Error(t, cmd.Execute())
		}
	}
}
