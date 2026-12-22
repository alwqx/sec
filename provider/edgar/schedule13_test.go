package edgar

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const schedule13Host = "https://www.sec.gov"

// readSchedule13Fixture 读取 testdata 下的 SCHEDULE 13D / 13G 样本（取自 EDGAR 真实申报）。
func readSchedule13Fixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return body
}

func TestDescribeSchedule13(t *testing.T) {
	for form, want := range map[string]string{
		"SC 13D":         "大股东持股（主动）",
		"SCHEDULE 13D":   "大股东持股（主动）",
		"SCHEDULE 13D/A": "大股东持股（主动）（修订）",
		"SC 13G":         "大股东持股（被动）",
		"SCHEDULE 13G":   "大股东持股（被动）",
		"SCHEDULE 13G/A": "大股东持股（被动）（修订）",
	} {
		require.Equal(t, want, Describe(form, ""), form)
	}
	require.Equal(t, Describe("SC 13G/A", ""), Describe("SCHEDULE 13G/A", ""))
}

func TestFormAliases(t *testing.T) {
	require.Equal(t, []string{"SC 13D", "SCHEDULE 13D"}, FormAliases("sc 13d"))
	require.Equal(t, []string{"SCHEDULE 13G", "SC 13G"}, FormAliases("Schedule 13G"))
	require.Equal(t, []string{"SC 13D/A", "SCHEDULE 13D/A"}, FormAliases("SC 13D/A"))
	require.Equal(t, []string{"10-K"}, FormAliases("10-k"))
}

func TestFilingQueryMatchSchedule13(t *testing.T) {
	all := []string{"SC 13D", "SC 13D/A", "SCHEDULE 13D", "SCHEDULE 13D/A", "SC 13G", "SC 13G/A", "SCHEDULE 13G", "SCHEDULE 13G/A", "10-K"}
	cases := []struct {
		forms []string
		want  []string
	}{
		{[]string{"SC 13D"}, []string{"SC 13D", "SC 13D/A", "SCHEDULE 13D", "SCHEDULE 13D/A"}},
		{[]string{"schedule 13d"}, []string{"SC 13D", "SC 13D/A", "SCHEDULE 13D", "SCHEDULE 13D/A"}},
		{[]string{"SCHEDULE 13G"}, []string{"SC 13G", "SC 13G/A", "SCHEDULE 13G", "SCHEDULE 13G/A"}},
		{[]string{"SC 13D/A"}, []string{"SC 13D/A", "SCHEDULE 13D/A"}},
		{[]string{"SCHEDULE 13G/A", "10-K"}, []string{"SC 13G/A", "SCHEDULE 13G/A", "10-K"}},
	}
	for _, tc := range cases {
		q := FilingQuery{Forms: tc.forms}
		got := []string{}
		for _, form := range all {
			if q.match(form, "2025-01-01") {
				got = append(got, form)
			}
		}
		require.Equal(t, tc.want, got, tc.forms)
	}
}

// 全文检索同时查新旧类型名；请求里有基础类型时不带 /A，只要修订版时展开为修订版别名。
func TestSearchFilingsSchedule13Aliases(t *testing.T) {
	cases := []struct {
		forms []string
		param string
	}{
		{[]string{"SC 13D"}, "SC 13D,SCHEDULE 13D"},
		{[]string{"SC 13D", "SC 13D/A", "SCHEDULE 13D"}, "SC 13D,SCHEDULE 13D"},
		{[]string{"SCHEDULE 13G"}, "SCHEDULE 13G,SC 13G"},
		{[]string{"SC 13D/A"}, "SC 13D/A,SCHEDULE 13D/A"},
		{[]string{"SC 13D/A", "SCHEDULE 13D"}, "SCHEDULE 13D,SC 13D"},
		{[]string{"SC 13G", "SCHEDULE 13D/A"}, "SC 13G,SCHEDULE 13G,SCHEDULE 13D/A,SC 13D/A"},
	}
	for _, tc := range cases {
		t.Run(tc.param, func(t *testing.T) {
			defer gock.Off()
			gock.New("https://efts.sec.gov").Get("/LATEST/search-index").MatchParam("forms", "^"+tc.param+"$").
				Reply(200).BodyString(`{"hits":{"total":{"value":3,"relation":"eq"},"hits":[
{"_id":"0001398344-25-011237:primary_doc.xml","_source":{"adsh":"0001398344-25-011237","form":"SCHEDULE 13D","file_date":"2025-06-04"}},
{"_id":"0001398344-25-000001:primary_doc.xml","_source":{"adsh":"0001398344-25-000001","form":"SCHEDULE 13D/A","file_date":"2025-03-04"}},
{"_id":"0000950123-24-000002:d1.htm","_source":{"adsh":"0000950123-24-000002","form":"SC 13D/A","file_date":"2024-03-04"}},
{"_id":"0000950123-23-000003:d2.htm","_source":{"adsh":"0000950123-23-000003","form":"SC 13D","file_date":"2023-03-04"}}]}}`)
			result, err := client(t).SearchFilings(context.Background(), 1389545, FilingQuery{Forms: tc.forms})
			require.NoError(t, err)
			require.True(t, gock.IsDone())
			q := FilingQuery{Forms: tc.forms}
			for _, f := range result.Filings {
				require.True(t, q.match(f.Form, f.FilingDate), f.Form)
			}
		})
	}

	defer gock.Off()
	gock.New("https://efts.sec.gov").Get("/LATEST/search-index").MatchParam("forms", "^SC 13D,SCHEDULE 13D$").
		Reply(200).BodyString(`{"hits":{"total":{"value":2,"relation":"eq"},"hits":[
{"_id":"0001398344-25-011237:primary_doc.xml","_source":{"adsh":"0001398344-25-011237","form":"SCHEDULE 13D","file_date":"2025-06-04"}},
{"_id":"0000950123-24-000002:d1.htm","_source":{"adsh":"0000950123-24-000002","form":"SC 13D/A","file_date":"2024-03-04"}}]}}`)
	result, err := client(t).SearchFilings(context.Background(), 1389545, FilingQuery{Forms: []string{"sc 13d"}})
	require.NoError(t, err)
	require.Len(t, result.Filings, 2)
	require.Equal(t, "大股东持股（主动）", result.Filings[0].Description)
	require.Equal(t, "https://www.sec.gov/Archives/edgar/data/1389545/000139834425011237/primary_doc.xml", result.Filings[0].URL)
	require.Equal(t, "大股东持股（主动）（修订）", result.Filings[1].Description)

	// 只要修订版时过滤掉基础类型。
	gock.New("https://efts.sec.gov").Get("/LATEST/search-index").MatchParam("forms", "^SC 13D/A,SCHEDULE 13D/A$").
		Reply(200).BodyString(`{"hits":{"total":{"value":2,"relation":"eq"},"hits":[
{"_id":"0001398344-25-011237:primary_doc.xml","_source":{"adsh":"0001398344-25-011237","form":"SCHEDULE 13D","file_date":"2025-06-04"}},
{"_id":"0001398344-25-000001:primary_doc.xml","_source":{"adsh":"0001398344-25-000001","form":"SCHEDULE 13D/A","file_date":"2025-03-04"}}]}}`)
	result, err = client(t).SearchFilings(context.Background(), 1389545, FilingQuery{Forms: []string{"SC 13D/A"}})
	require.NoError(t, err)
	require.Len(t, result.Filings, 1)
	require.Equal(t, "SCHEDULE 13D/A", result.Filings[0].Form)
}

func TestParseSchedule13D(t *testing.T) {
	f, err := ParseSchedule13(readSchedule13Fixture(t, "schedule13d.xml"))
	require.NoError(t, err)
	require.Equal(t, FormSchedule13D, f.Form)
	require.False(t, f.IsAmendment)
	require.Zero(t, f.AmendmentNo)
	require.Equal(t, "Common Stock, par value $0.01 per share", f.SecurityTitle)
	require.Equal(t, []string{"66987P409"}, f.CUSIP)
	require.Equal(t, "2025-06-03", f.DateOfEvent)
	require.Equal(t, Schedule13Issuer{CIK: 1389545, Name: "Novabay Pharmaceuticals, Inc.", Address: "2000 POWELL STREET, SUITE 1150, Emeryville, CA 94608"}, f.Issuer)

	require.Len(t, f.ReportingPersons, 4)
	p := f.ReportingPersons[0]
	require.Equal(t, "Poplar Point Capital Management LLC", p.Name)
	require.Equal(t, 1588273, p.CIK)
	require.Equal(t, "DE", p.CitizenshipOrOrganization)
	require.Equal(t, []string{"IA"}, p.TypeOfReportingPerson)
	require.Equal(t, []string{"WC"}, p.FundType)
	require.False(t, p.LegalProceedings)
	require.Zero(t, p.SoleVotingPower)
	require.Equal(t, 1020300.0, p.SharedVotingPower)
	require.Zero(t, p.SoleDispositivePower)
	require.Equal(t, 1020300.0, p.SharedDispositivePower)
	require.Equal(t, 1020300.0, p.AggregateAmountOwned)
	require.Equal(t, 17.54, p.PercentOfClass)
	require.False(t, p.AggregateExcludesShares)
	require.Equal(t, "Jad Fakhry", f.ReportingPersons[3].Name)
	require.Equal(t, "X1", f.ReportingPersons[3].CitizenshipOrOrganization)
	require.Equal(t, []string{"IN"}, f.ReportingPersons[3].TypeOfReportingPerson)

	require.Len(t, f.Items, 7)
	for i, item := range f.Items {
		require.Equal(t, i+1, item.Number)
		require.NotEmpty(t, item.Text, item.Number)
	}
	require.Contains(t, f.FundsSource, "working capital of PPCM")
	require.Contains(t, f.PurposeOfTransaction, "The purpose of the acquisition of the Common Stock is for investment")
	require.Contains(t, f.PurposeOfTransaction, "\n\nAt this time", "保留段落")
	require.Empty(t, f.Certification)
	item1 := f.Item(1)
	require.Equal(t, Schedule13Field{Name: "issuerPrincipalAddress", Text: "2000 POWELL STREET, SUITE 1150, Emeryville, CA, 94608"}, item1.Fields[2])
	item5 := f.Item(5)
	require.Equal(t, []string{"percentageOfClassSecurities", "numberOfShares", "transactionDesc", "listOfShareholders", "date5PercentOwnership"}, fieldNames(item5))
	require.Contains(t, item5.Text, "4/4/2025 - Purchased 4,538 shares")
	require.Contains(t, f.Item(6).Text, "no contracts, arrangements")
	require.Nil(t, f.Item(8))

	require.Len(t, f.Signatures, 4)
	require.Equal(t, Schedule13Signature{ReportingPerson: "Jad Fakhry", Signature: "/s/ Jad Fakry", Title: "Jad Fakhry", Date: "2025-06-04"}, f.Signatures[3])
}

func TestParseSchedule13G(t *testing.T) {
	f, err := ParseSchedule13(readSchedule13Fixture(t, "schedule13g.xml"))
	require.NoError(t, err)
	require.Equal(t, FormSchedule13G, f.Form)
	require.False(t, f.IsAmendment)
	require.Equal(t, "2025-05-29", f.DateOfEvent)
	require.Equal(t, []string{"26145B304"}, f.CUSIP)
	require.Equal(t, Schedule13Issuer{CIK: 1847986, Name: "Dragonfly Energy Holdings Corp.", Address: "12915 Old Virginia Road, Reno, NV 89521"}, f.Issuer)
	require.Equal(t, []string{"Rule 13d-1(c)"}, f.Rules)

	require.Len(t, f.ReportingPersons, 5)
	p := f.ReportingPersons[3]
	require.Equal(t, "Kerry Propper", p.Name)
	require.Zero(t, p.CIK)
	require.Equal(t, "b", p.MemberOfGroup)
	require.Equal(t, []string{"HC", "IN"}, p.TypeOfReportingPerson)
	require.Equal(t, 12223.0, p.SoleVotingPower)
	require.Equal(t, 1158160.0, p.SharedVotingPower)
	require.Equal(t, 12223.0, p.SoleDispositivePower)
	require.Equal(t, 1158160.0, p.SharedDispositivePower)
	require.Equal(t, 1170383.0, p.AggregateAmountOwned)
	require.Equal(t, 9.9, p.PercentOfClass)
	require.Equal(t, "Please see note in Item 4(a).", p.Comments)
	require.Equal(t, []string{"IA", "OO"}, f.ReportingPersons[2].TypeOfReportingPerson)

	require.Len(t, f.Items, 10)
	require.True(t, f.Item(3).NotApplicable)
	require.Empty(t, f.Item(3).Fields)
	item4 := f.Item(4)
	require.False(t, item4.NotApplicable)
	require.Equal(t, []string{"amountBeneficiallyOwned", "classPercent", "solePowerOrDirectToVote", "sharedPowerOrDirectToVote", "solePowerOrDirectToDispose", "sharedPowerOrDirectToDispose"}, fieldNames(item4))
	require.Contains(t, item4.Text, "Kerry Propper - 1,170,383*")
	require.Equal(t, []Schedule13Field{{Name: "classOwnership5PercentOrLess", Text: "N"}}, f.Item(5).Fields)
	require.False(t, f.Item(10).NotApplicable)
	require.Contains(t, f.Certification, "not acquired and are not held for the purpose of or with the effect of changing or influencing the control")
	require.Empty(t, f.FundsSource)
	require.Len(t, f.Signatures, 5)
	require.Equal(t, "2025-06-05", f.Signatures[0].Date)
}

func TestParseSchedule13GAmendment(t *testing.T) {
	f, err := ParseSchedule13(readSchedule13Fixture(t, "schedule13g_a.xml"))
	require.NoError(t, err)
	require.Equal(t, FormSchedule13G, f.Form)
	require.True(t, f.IsAmendment)
	require.Equal(t, 2, f.AmendmentNo)
	require.Equal(t, "0002042926-25-000010", f.PreviousAccession)
	require.Equal(t, "Ordinary Shares, without par value", f.SecurityTitle)
	require.Equal(t, []string{"Q9379E105"}, f.CUSIP)
	require.Equal(t, "SUITE 7.02, 124 WALKER STREET, NORTH SYDNEY NSW, C3 2060", f.Issuer.Address, "重复的 street2 只保留一次")
	require.Len(t, f.ReportingPersons, 1)
	p := f.ReportingPersons[0]
	require.Equal(t, "Corley Thomas John", p.Name)
	require.Equal(t, 4534953.0, p.SoleVotingPower)
	require.Zero(t, p.SharedVotingPower)
	require.Equal(t, 4534953.0, p.AggregateAmountOwned)
	require.Equal(t, 15.1, p.PercentOfClass)
	require.Contains(t, p.Comments, "\n\nPercentage of class is based on 29,973,504")
	require.Equal(t, "4534953", f.Item(4).Fields[0].Text)
}

// 兼容 13D 的多个 CUSIP、MM/DD/YYYY 以外的日期、百分号、没有申报类型时按结构判断，以及无效数值。
func TestParseSchedule13Variants(t *testing.T) {
	f, err := ParseSchedule13([]byte(`<?xml version="1.0"?><edgarSubmission xmlns="http://www.sec.gov/edgar/schedule13D">
<headerData><submissionType>schedule 13d/a</submissionType></headerData>
<formData><coverPageHeader><amendmentNo>3</amendmentNo><dateOfEvent>2025-01-02</dateOfEvent>
<issuerInfo><issuerCIK>0000000123</issuerCIK><issuerCUSIP>111111111, 222222222</issuerCUSIP><issuerCUSIP>111111111</issuerCUSIP><issuerName> X Corp </issuerName></issuerInfo></coverPageHeader>
<reportingPersons><reportingPersonInfo><reportingPersonNoCIK>Y</reportingPersonNoCIK><reportingPersonName>Jane</reportingPersonName>
<memberOfGroup>A</memberOfGroup><fundType>PF</fundType><fundType>OO</fundType><legalProceedings>Y</legalProceedings>
<aggregateAmountOwned>1,000</aggregateAmountOwned><isAggregateExcludeShares>Y</isAggregateExcludeShares><percentOfClass>5.1%</percentOfClass>
<typeOfReportingPerson>IN</typeOfReportingPerson></reportingPersonInfo></reportingPersons></formData></edgarSubmission>`))
	require.NoError(t, err)
	require.Equal(t, FormSchedule13D, f.Form)
	require.True(t, f.IsAmendment)
	require.Equal(t, 3, f.AmendmentNo)
	require.Equal(t, "2025-01-02", f.DateOfEvent)
	require.Equal(t, []string{"111111111", "222222222"}, f.CUSIP)
	require.Equal(t, Schedule13Issuer{CIK: 123, Name: "X Corp"}, f.Issuer)
	require.Empty(t, f.Items)
	p := f.ReportingPersons[0]
	require.Zero(t, p.CIK)
	require.Equal(t, "a", p.MemberOfGroup)
	require.Equal(t, []string{"PF", "OO"}, p.FundType)
	require.True(t, p.LegalProceedings)
	require.True(t, p.AggregateExcludesShares)
	require.Equal(t, 1000.0, p.AggregateAmountOwned)
	require.Equal(t, 5.1, p.PercentOfClass)

	f, err = ParseSchedule13([]byte(`<edgarSubmission><formData><coverPageHeaderReportingPersonDetails><reportingPersonName>A</reportingPersonName></coverPageHeaderReportingPersonDetails></formData></edgarSubmission>`))
	require.NoError(t, err)
	require.Equal(t, FormSchedule13G, f.Form)

	_, err = ParseSchedule13([]byte(`<edgarSubmission><headerData><submissionType>SCHEDULE 13G</submissionType></headerData><formData>
<coverPageHeaderReportingPersonDetails><classPercent>abc</classPercent></coverPageHeaderReportingPersonDetails></formData></edgarSubmission>`))
	require.ErrorIs(t, err, ErrDocument)
	require.NotErrorIs(t, err, ErrUnsupportedFormat)

	_, err = ParseSchedule13([]byte(`<edgarSubmission><formData><items><item3><notApplicableFlag>maybe</notApplicableFlag></item3></items></formData></edgarSubmission>`))
	require.ErrorIs(t, err, ErrDocument)

	_, err = ParseSchedule13([]byte(`<edgarSubmission><headerData><submissionType>SCHEDULE 13D</submissionType></headerData><formData><coverPageHeader><amendmentNo>-1</amendmentNo></coverPageHeader></formData></edgarSubmission>`))
	require.ErrorIs(t, err, ErrDocument)

	// 同一申报人由多名代表签署时保留全部签名。
	f, err = ParseSchedule13([]byte(`<edgarSubmission><headerData><submissionType>SCHEDULE 13D</submissionType></headerData><formData>
<signatureInfo><signaturePerson><signatureReportingPerson>Fund LP</signatureReportingPerson>
<signatureDetails><signature>/s/ A</signature><title>Manager</title><date>06/04/2025</date></signatureDetails>
<signatureDetails><signature>/s/ B</signature><title>Director</title><date>06/05/2025</date></signatureDetails>
</signaturePerson></signatureInfo></formData></edgarSubmission>`))
	require.NoError(t, err)
	require.Equal(t, []Schedule13Signature{
		{ReportingPerson: "Fund LP", Signature: "/s/ A", Title: "Manager", Date: "2025-06-04"},
		{ReportingPerson: "Fund LP", Signature: "/s/ B", Title: "Director", Date: "2025-06-05"},
	}, f.Signatures)

	_, err = ParseSchedule13([]byte(`<edgarSubmission><headerData><submissionType>SCHEDULE 13D</submissionType>`))
	require.ErrorIs(t, err, ErrDocument)
}

func TestParseSchedule13Unsupported(t *testing.T) {
	// 旧版 HTML / 纯文本 SC 13D。
	for name, body := range map[string][]byte{
		"html": readSchedule13Fixture(t, "legacy_sc13d.htm"),
		"sgml": []byte("<SEC-DOCUMENT>0000950123-23-000003.txt : 20230304\n<TYPE>SC 13D\n"),
		"text": []byte("SECURITIES AND EXCHANGE COMMISSION\nSCHEDULE 13D\n"),
	} {
		_, err := ParseSchedule13(body)
		require.ErrorIs(t, err, ErrUnsupportedFormat, name)
		require.ErrorIs(t, err, ErrDocument, name)
	}
	// 其他 XML：根元素不对是 ErrUnsupportedFormat，其他类型的 edgarSubmission 是 ErrUnsupportedForm。
	_, err := ParseSchedule13([]byte(`<?xml version="1.0"?><ownershipDocument><documentType>4</documentType></ownershipDocument>`))
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	_, err = ParseSchedule13([]byte(`<edgarSubmission><headerData><submissionType>144</submissionType></headerData></edgarSubmission>`))
	require.ErrorIs(t, err, ErrUnsupportedForm)
	require.NotErrorIs(t, err, ErrUnsupportedFormat)
	_, err = ParseSchedule13([]byte(`<edgarSubmission><headerData/></edgarSubmission>`))
	require.ErrorIs(t, err, ErrUnsupportedFormat)
}

// XSL 渲染路径去掉样式目录直接请求原始 XML；遵守 AppName 与 DisableDiskCache，不触碰 ~/.sec。
func TestSchedule13StripsXSL(t *testing.T) {
	defer gock.Off()
	home := isolateHome(t)
	c := &Client{Email: "me@example.org", AppName: "opensec/2.0", DisableDiskCache: true}
	folder := "/Archives/edgar/data/1389545/000139834425011237/"
	gock.New(schedule13Host).Get(folder+"primary_doc.xml").MatchHeader("User-Agent", `^opensec/2\.0 me@example\.org$`).
		Reply(200).BodyString(string(readSchedule13Fixture(t, "schedule13d.xml")))
	f, err := c.Schedule13(context.Background(), schedule13Host+folder+"xslSCHEDULE_13D_X01/primary_doc.xml")
	require.NoError(t, err)
	require.Equal(t, FormSchedule13D, f.Form)
	require.Len(t, f.ReportingPersons, 4)
	require.True(t, gock.IsDone())

	gock.New(schedule13Host).Get(folder + "primary_doc.xml").Reply(200).BodyString(string(readSchedule13Fixture(t, "schedule13g_a.xml")))
	f, err = c.Schedule13(context.Background(), schedule13Host+folder+"xslSCHEDULE_13G_X01/primary_doc.xml")
	require.NoError(t, err)
	require.Equal(t, FormSchedule13G, f.Form)
	require.True(t, f.IsAmendment)
	require.True(t, gock.IsDone())

	_, err = os.Stat(filepath.Join(home, ".sec"))
	require.True(t, os.IsNotExist(err), "DisableDiskCache 时不应创建 ~/.sec")
}

// 目录页或其他文件链接：读取申报目录，按表格类型找原始 XML。
func TestSchedule13IndexFallback(t *testing.T) {
	defer gock.Off()
	c := client(t)
	gock.New(schedule13Host).Get(docIndex).Reply(200).BodyString(filingIndex("SCHEDULE 13G/A",
		[2]string{docFolder + "xslSCHEDULE_13G_X01/primary_doc.xml", "SCHEDULE 13G/A"},
		[2]string{docFolder + "primary_doc.xml", "SCHEDULE 13G/A"},
		[2]string{docFolder + "ex99.htm", "EX-99"}))
	gock.New(schedule13Host).Get(docFolder + "primary_doc.xml").Reply(200).BodyString(string(readSchedule13Fixture(t, "schedule13g_a.xml")))
	f, err := c.Schedule13(context.Background(), schedule13Host+docIndex)
	require.NoError(t, err)
	require.Equal(t, 2, f.AmendmentNo)
	require.True(t, gock.IsDone())

	// 链接里的 XML 不存在（手写地址）时回退到目录页。
	gock.New(schedule13Host).Get(docFolder + "missing.xml").Reply(404)
	gock.New(schedule13Host).Get(docIndex).Reply(200).BodyString(filingIndex("SCHEDULE 13D",
		[2]string{docFolder + "primary_doc.xml", "SCHEDULE 13D"}))
	gock.New(schedule13Host).Get(docFolder + "primary_doc.xml").Reply(200).BodyString(string(readSchedule13Fixture(t, "schedule13d.xml")))
	f, err = c.Schedule13(context.Background(), schedule13Host+docFolder+"missing.xml")
	require.NoError(t, err)
	require.Equal(t, FormSchedule13D, f.Form)
	require.True(t, gock.IsDone())
}

func TestSchedule13Errors(t *testing.T) {
	defer gock.Off()
	c := client(t)
	ctx := context.Background()

	_, err := c.Schedule13(ctx, "https://evil.test"+docFolder+"primary_doc.xml")
	require.ErrorIs(t, err, ErrDocument)

	// 2024-12-18 前的旧版 SC 13D：目录里只有 HTML 主文件。
	gock.New(schedule13Host).Get(docIndex).Reply(200).BodyString(filingIndex("SC 13D", [2]string{docFolder + "d2.htm", "SC 13D"}))
	_, err = c.Schedule13(ctx, schedule13Host+docFolder+"d2.htm")
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	require.True(t, gock.IsDone())

	// 旧版 SC 13G/A 纯文本申报。
	gock.New(schedule13Host).Get(docIndex).Reply(200).BodyString(filingIndex("SC 13G/A", [2]string{docFolder + "0000320193-26-000024.txt", "SC 13G/A"}))
	_, err = c.Schedule13(ctx, schedule13Host+docIndex)
	require.ErrorIs(t, err, ErrUnsupportedFormat)

	// .xml 链接返回的却是 HTML。
	gock.New(schedule13Host).Get(docFolder + "primary_doc.xml").Reply(200).BodyString(string(readSchedule13Fixture(t, "legacy_sc13d.htm")))
	_, err = c.Schedule13(ctx, schedule13Host+docFolder+"primary_doc.xml")
	require.ErrorIs(t, err, ErrUnsupportedFormat)

	// 类型不对：用 Schedule13 读 8-K。
	gock.New(schedule13Host).Get(docIndex).Reply(200).BodyString(filingIndex("8-K", [2]string{docFolder + "a.htm", "8-K"}))
	_, err = c.Schedule13(ctx, schedule13Host+docIndex)
	require.ErrorIs(t, err, ErrUnsupportedForm)
	require.NotErrorIs(t, err, ErrUnsupportedFormat)

	// 超过大小上限。
	gock.New(schedule13Host).Get(docFolder + "big.xml").Reply(200).BodyString("<x>" + string(make([]byte, MaxDocumentBytes)) + "</x>")
	_, err = c.Schedule13(ctx, schedule13Host+docFolder+"big.xml")
	require.ErrorIs(t, err, ErrDocument)
	require.True(t, gock.IsDone())
}

func fieldNames(item *Schedule13Item) []string {
	names := []string{}
	for _, f := range item.Fields {
		names = append(names, f.Name)
	}
	return names
}
