package edgar

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseForm144(t *testing.T) {
	f, err := ParseForm144(testdata(t, "form144.xml"))
	require.NoError(t, err)
	require.Equal(t, "144", f.SubmissionType)
	require.Equal(t, Form144Issuer{
		CIK: 1732409, Name: "GRAYSCALE BITCOIN CASH TRUST (BCH)", SECFileNumber: "000-56308", Phone: "212-668-1427",
		Address: Form144Address{Street1: "290 Harbor Drive", City: "Stamford", StateOrCountry: "CT", ZipCode: "06902"},
	}, f.Issuer)
	require.Equal(t, Form144Seller{Name: "DCG International Investments Ltd", RelationshipToIssuer: []string{"Affiliate", "10% Stockholder"}}, f.Seller)

	require.Equal(t, []Form144Security{{
		SecurityClassTitle: "Common",
		BrokerName:         "Canaccord Genuity Corp",
		BrokerAddress:      Form144Address{Street1: "609 Granville Street, Suite 2200", City: "Vancouver", StateOrCountry: "A1", ZipCode: "V7Y1H2"},
		UnitsToBeSold:      ptr(20200), AggregateMarketValue: ptr(41288.80), UnitsOutstanding: ptr(47123300),
		ApproxSaleDate: "2026-11-05", ExchangeName: "OTCQX",
	}}, f.SecuritiesInformation)

	require.Equal(t, []Form144Acquired{{
		SecurityClassTitle: "Common", AcquiredDate: "2024-04-20", NatureOfAcquisition: "Privately Negotiated Transaction",
		AcquiredFrom: "Purchased from Issuer", AmountAcquired: ptr(20200), PaymentDate: "2024-04-20", NatureOfPayment: "Cash",
	}}, f.SecuritiesToBeSold)

	require.False(t, f.NothingToReportInPast3Months)
	require.Len(t, f.SecuritiesSoldInPast3Months, 2)
	require.Equal(t, Form144PastSale{
		SellerName:         "DCG International Investments Ltd",
		SellerAddress:      Form144Address{Street1: "3 Mill Creek Road, Ste 14", City: "Pembroke", StateOrCountry: "D0", ZipCode: "HM 05"},
		SecurityClassTitle: "Common", SaleDate: "2026-08-05", AmountSold: ptr(20000), GrossProceeds: ptr(30992),
	}, f.SecuritiesSoldInPast3Months[0])
	require.Equal(t, "2026-11-04", f.SecuritiesSoldInPast3Months[1].SaleDate)
	require.Equal(t, ptr(42211.94), f.SecuritiesSoldInPast3Months[1].GrossProceeds)

	require.Equal(t, "Sales under a Rule 10b5-1 plan.", f.Remarks)
	require.Equal(t, "2026-11-05", f.NoticeDate)
	require.Equal(t, []string{"2026-08-01"}, f.PlanAdoptionDates)
	require.Equal(t, "DCG International Investments Ltd", f.Signature)
}

func TestParseForm144AmendmentAndEmptySections(t *testing.T) {
	body := string(testdata(t, "form144.xml"))
	body = strings.Replace(body, "<submissionType>144</submissionType>", "<submissionType>144/A</submissionType>", 1)
	// 没有卖出记录、没有计划采纳日、赠与取得、数值缺失。
	start := strings.Index(body, "<securitiesSoldInPast3Months>")
	end := strings.LastIndex(body, "</securitiesSoldInPast3Months>") + len("</securitiesSoldInPast3Months>")
	body = body[:start] + body[end:]
	body = strings.Replace(body, "<nothingToReportFlagOnSecuritiesSoldInPast3Months>N<", "<nothingToReportFlagOnSecuritiesSoldInPast3Months>Y<", 1)
	body = strings.Replace(body, "<planAdoptionDate>8/1/2026</planAdoptionDate>", "", 1)
	body = strings.Replace(body, "<isGiftTransaction>N<", "<isGiftTransaction>Y<", 1)
	body = strings.Replace(body, "<aggregateMarketValue>41288.80</aggregateMarketValue>", "<aggregateMarketValue></aggregateMarketValue>", 1)

	f, err := ParseForm144([]byte(body))
	require.NoError(t, err)
	require.Equal(t, "144/A", f.SubmissionType)
	require.True(t, f.NothingToReportInPast3Months)
	require.Empty(t, f.SecuritiesSoldInPast3Months)
	require.NotNil(t, f.SecuritiesSoldInPast3Months)
	require.Empty(t, f.PlanAdoptionDates)
	require.True(t, f.SecuritiesToBeSold[0].IsGift)
	require.Nil(t, f.SecuritiesInformation[0].AggregateMarketValue)
}

func TestParseForm144Errors(t *testing.T) {
	body := string(testdata(t, "form144.xml"))

	_, err := ParseForm144(testdata(t, "legacy_form4.htm"))
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	_, err = ParseForm144(testdata(t, "form4.xml"))
	require.ErrorIs(t, err, ErrUnsupportedFormat)

	_, err = ParseForm144([]byte(body[:len(body)/2]))
	require.ErrorIs(t, err, ErrDocument)
	require.NotErrorIs(t, err, ErrUnsupportedFormat)

	_, err = ParseForm144([]byte(strings.Replace(body, "<submissionType>144</submissionType>", "<submissionType>D</submissionType>", 1)))
	require.ErrorIs(t, err, ErrUnsupportedForm)

	_, err = ParseForm144([]byte(strings.Replace(body, "<grossProceeds>30992.0</grossProceeds>", "<grossProceeds>about 31k</grossProceeds>", 1)))
	require.ErrorIs(t, err, ErrDocument)
	require.Contains(t, err.Error(), "grossProceeds")
}
