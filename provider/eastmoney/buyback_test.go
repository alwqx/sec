package eastmoney

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

func TestGetBuybacks(t *testing.T) {
	defer gock.Off()
	gock.New("https://datacenter-web.eastmoney.com").Get("/api/data/v1/get").MatchParam("reportName", "^RPTA_WEB_GETHGLIST_NEW$").
		MatchParam("filter", `\(SECUCODE="600519.SH"\)`).Reply(200).BodyString(`{"success":true,"code":0,"result":{"data":[
{"DIM_DATE":"2025-11-06 00:00:00","REPURSTARTDATE":"2025-11-28 00:00:00","REPURENDDATE":"2026-05-28 00:00:00","FINISHDATE":"2026-05-27 00:00:00","UPDATEDATE":"2026-05-28 00:00:00",
 "REPURPROGRESS":"006","REPURAMOUNT":2999933749.57,"REPURNUM":2188614,"REPURPRICECAP1":1499.74,"REPURPRICELOWER1":1252.63,"REPURAMOUNTLIMIT":3000000000,"REPUROBJECTIVE":"用于注销"},
{"DIM_DATE":"2026-12-01 00:00:00","REPURSTARTDATE":null,"REPURENDDATE":null,"FINISHDATE":null,"UPDATEDATE":"2026-12-01 00:00:00","REPURPROGRESS":"001","REPURAMOUNT":null,"REPURNUM":null,"REPUROBJECTIVE":null}]}}`)
	list, err := GetBuybacks(context.Background(), "SH600519")
	require.NoError(t, err)
	require.Len(t, list, 2)
	b := list[0]
	require.Equal(t, "2025-11-06", b.NoticeDate)
	require.Equal(t, "2026-05-27", b.FinishDate)
	require.InDelta(t, 2999933749.57, *b.Amount, 1e-6)
	require.InDelta(t, 2188614, *b.Shares, 1e-9)
	require.True(t, b.Executed())
	require.Equal(t, "完成实施", BuybackProgress(b.Progress))
	require.False(t, list[1].Executed())
	require.Nil(t, list[1].Amount)
	require.Equal(t, "", list[1].StartDate)
	require.Equal(t, "董事会预案", BuybackProgress("001"))
	require.Equal(t, "股东大会通过", BuybackProgress("002"))
	require.Equal(t, "股东大会否决", BuybackProgress("003"))
	require.Equal(t, "实施中", BuybackProgress("004"))
	require.Equal(t, "停止实施", BuybackProgress("005"))
	require.Equal(t, "完成实施", BuybackProgress("006"))
	require.Equal(t, "股东提议", BuybackProgress("007"))
	require.Equal(t, "董事会否决", BuybackProgress("008"))
	require.Equal(t, "进度代码 009", BuybackProgress("009"))

	amt := 100.0
	zero := 0.0
	require.True(t, (&Buyback{Progress: "004", Amount: &amt}).Executed())
	require.True(t, (&Buyback{Progress: "005", Amount: &amt}).Executed())
	require.False(t, (&Buyback{Progress: "005", Amount: &zero}).Executed())
	require.False(t, (&Buyback{Progress: "005"}).Executed())
	require.False(t, (&Buyback{Progress: "003", Amount: &amt}).Executed())
	require.False(t, (&Buyback{Progress: "007", Amount: &amt}).Executed())
	require.False(t, (&Buyback{Progress: "008", Amount: &amt}).Executed())

	_, err = GetBuybacks(context.Background(), "HK00700")
	require.ErrorIs(t, err, ErrUnsupportedCode)
}
