package edgar

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

const secHost = "https://www.sec.gov"

// testdata 读取 testdata 下的样本文件。
func testdata(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return body
}

func TestStripXSL(t *testing.T) {
	for raw, want := range map[string]string{
		secHost + docFolder + "xslF345X06/form4.xml":             secHost + docFolder + "form4.xml",
		secHost + docFolder + "xsl144X01/primary_doc.xml":        secHost + docFolder + "primary_doc.xml",
		secHost + docFolder + "form4.xml":                        secHost + docFolder + "form4.xml",
		secHost + docFolder + "xslF345X06/form4.htm":             secHost + docFolder + "xslF345X06/form4.htm",
		secHost + docFolder + "other/form4.xml":                  secHost + docFolder + "other/form4.xml",
		secHost + "/Archives/edgar/data/320193/xslF345X06/a.xml": secHost + "/Archives/edgar/data/320193/xslF345X06/a.xml",
		secHost + docFolder + "xslF345X06/DOC4.XML":              secHost + docFolder + "DOC4.XML",
		secHost + docFolder + "XSLF345X06/form4.Xml":             secHost + docFolder + "form4.Xml",
	} {
		require.Equal(t, want, stripXSL(raw), raw)
	}
}

func TestCheckXML(t *testing.T) {
	require.NoError(t, checkXML(testdata(t, "form4.xml")))
	require.NoError(t, checkXML([]byte("\xef\xbb\xbf  <ownershipDocument/>")))
	for name, body := range map[string][]byte{
		"html":    testdata(t, "legacy_form4.htm"),
		"html2":   []byte("<!-- rendered -->\n<HTML><body>Form 4</body></HTML>"),
		"sgml":    []byte("<SEC-DOCUMENT>0000320193-01-500001.txt : 20010102\n<SEC-HEADER>"),
		"doc":     []byte("<DOCUMENT>\n<TYPE>4\n<TEXT>"),
		"text":    []byte("FORM 4 paper filing"),
		"empty":   []byte("  \n"),
		"bomhtml": []byte("\xef\xbb\xbf<!DOCTYPE HTML><html></html>"),
	} {
		err := checkXML(body)
		require.ErrorIs(t, err, ErrUnsupportedFormat, name)
		require.ErrorIs(t, err, ErrDocument, name)
	}
}

func TestIsoDate(t *testing.T) {
	for in, want := range map[string]string{
		"11/05/2026":       "2026-11-05",
		"8/1/2026":         "2026-08-01",
		" 2026-11-03 ":     "2026-11-03",
		"2025-12-20-05:00": "2025-12-20",
		"":                 "",
		"soon":             "soon",
	} {
		require.Equal(t, want, isoDate(in), in)
	}
}

func TestParseNumber(t *testing.T) {
	for in, want := range map[string]float64{"1,000": 1000, "$ 185.50": 185.5, " $1,234.5 ": 1234.5, "0": 0, "-2.5": -2.5} {
		v, err := parseNumber(in, "x")
		require.NoError(t, err, in)
		require.Equal(t, want, *v, in)
	}
	for _, in := range []string{"", "  ", "$"} {
		v, err := parseNumber(in, "x")
		require.NoError(t, err, in)
		require.Nil(t, v, in)
	}
	for _, in := range []string{"NaN", "Inf", "+Inf", "-Infinity", "N/A"} {
		_, err := parseNumber(in, "x")
		require.ErrorIs(t, err, ErrDocument, in)
	}
}

func TestParseFlag(t *testing.T) {
	for _, s := range []string{"1", "true", "TRUE", " True ", "Y", "yes"} {
		v, err := parseFlag(s)
		require.NoError(t, err, s)
		require.True(t, v, s)
	}
	for _, s := range []string{"0", "false", "FALSE", " false\n", "N", "no", ""} {
		v, err := parseFlag(s)
		require.NoError(t, err, s)
		require.False(t, v, s)
	}
	_, err := parseFlag("maybe")
	require.Error(t, err)
}

// TestFilingXMLStripsXSL 验证 XSL 渲染路径去掉样式目录后一次请求直达原始 XML，并遵守 AppName / DisableDiskCache 约定。
func TestFilingXMLStripsXSL(t *testing.T) {
	defer gock.Off()
	home := isolateHome(t)
	c := &Client{Email: "me@example.org", AppName: "opensec/1.0", DisableDiskCache: true}

	gock.New(secHost).Get(docFolder+"form4.xml").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).BodyString(string(testdata(t, "form4.xml")))
	f, err := c.Ownership(context.Background(), secHost+docFolder+"xslF345X06/form4.xml")
	require.NoError(t, err)
	require.Equal(t, secHost+docFolder+"form4.xml", f.URL)
	require.Equal(t, "4", f.DocumentType)

	gock.New(secHost).Get(docFolder+"primary_doc.xml").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).BodyString(string(testdata(t, "form144.xml")))
	f144, err := c.Form144(context.Background(), secHost+docFolder+"xsl144X01/primary_doc.xml")
	require.NoError(t, err)
	require.Equal(t, secHost+docFolder+"primary_doc.xml", f144.URL)
	require.Equal(t, "144", f144.SubmissionType)

	// submissions 里常见大写扩展名，同样去掉样式目录直达原始 XML。
	gock.New(secHost).Get(docFolder+"DOC4.XML").
		MatchHeader("User-Agent", `^opensec/1\.0 me@example\.org$`).
		Reply(200).BodyString(string(testdata(t, "form4.xml")))
	f, err = c.Ownership(context.Background(), secHost+docFolder+"xslF345X06/DOC4.XML")
	require.NoError(t, err)
	require.Equal(t, secHost+docFolder+"DOC4.XML", f.URL)

	require.True(t, gock.IsDone())
	_, err = os.Stat(filepath.Join(home, ".sec"))
	require.ErrorIs(t, err, os.ErrNotExist, "DisableDiskCache 下不应触碰 ~/.sec")
}

// TestFilingXMLIndexFallback 验证目录页和非 XML 链接通过申报目录找到原始 XML，两次请求之间遵守全局限速。
func TestFilingXMLIndexFallback(t *testing.T) {
	defer gock.Off()
	setMinInterval(t, 110*time.Millisecond)
	c := &Client{Email: "me@example.org", DisableDiskCache: true}

	index := filingIndex("4",
		[2]string{docFolder + "xslF345X06/wk-form4_1.xml", "4"},
		[2]string{docFolder + "wk-form4_1.xml", "4"},
		[2]string{docFolder + "ex24.txt", "EX-24"},
	)
	gock.New(secHost).Get(docIndex).Reply(200).BodyString(index)
	gock.New(secHost).Get(docFolder + "wk-form4_1.xml").Reply(200).BodyString(string(testdata(t, "form4a.xml")))
	start := time.Now()
	f, err := c.Ownership(context.Background(), secHost+docIndex)
	require.NoError(t, err)
	require.GreaterOrEqual(t, time.Since(start), minInterval-10*time.Millisecond, "两次请求之间应等待全局限速间隔")
	require.Equal(t, secHost+docFolder+"wk-form4_1.xml", f.URL)
	require.Equal(t, "4/A", f.DocumentType)
	require.True(t, gock.IsDone())

	// 链接里的 XML 不存在（HTTP 404）时退回目录页；Form 144 目录。
	gock.New(secHost).Get(docFolder + "missing.xml").Reply(404)
	gock.New(secHost).Get(docIndex).Reply(200).BodyString(filingIndex("144",
		[2]string{docFolder + "xsl144X01/primary_doc.xml", "144"},
		[2]string{docFolder + "primary_doc.xml", "144"},
	))
	gock.New(secHost).Get(docFolder + "primary_doc.xml").Reply(200).BodyString(string(testdata(t, "form144.xml")))
	f144, err := c.Form144(context.Background(), secHost+docFolder+"missing.xml")
	require.NoError(t, err)
	require.Equal(t, secHost+docFolder+"primary_doc.xml", f144.URL)
	require.True(t, gock.IsDone())
}

func TestFilingXMLErrors(t *testing.T) {
	defer gock.Off()
	c := &Client{Email: "me@example.org", DisableDiskCache: true}
	ctx := context.Background()

	// 不是 SEC 申报目录下的链接，不发请求。
	for _, raw := range []string{"https://evil.test" + docFolder + "form4.xml", "http://www.sec.gov" + docFolder + "form4.xml", secHost + "/Archives/edgar/data/320193/form4.xml"} {
		_, err := c.Ownership(ctx, raw)
		require.ErrorIs(t, err, ErrDocument, raw)
	}

	// 旧版申报：目录页里只有 HTML 主文件，没有原始 XML。
	gock.New(secHost).Get(docIndex).Reply(200).BodyString(filingIndex("4", [2]string{docFolder + "form4.htm", "4"}))
	_, err := c.Ownership(ctx, secHost+docFolder+"form4.htm")
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	require.ErrorIs(t, err, ErrDocument)
	require.True(t, gock.IsDone())

	// 链接直接指向的 XML 实际返回 HTML。
	gock.New(secHost).Get(docFolder + "form4.xml").Reply(200).BodyString(string(testdata(t, "legacy_form4.htm")))
	_, err = c.Ownership(ctx, secHost+docFolder+"form4.xml")
	require.ErrorIs(t, err, ErrUnsupportedFormat)

	// 类型不对：用 Ownership 读 8-K，用 Form144 读 Form 4。
	gock.New(secHost).Get(docIndex).Reply(200).BodyString(filingIndex("8-K", [2]string{docFolder + "a.htm", "8-K"}))
	_, err = c.Ownership(ctx, secHost+docIndex)
	require.ErrorIs(t, err, ErrUnsupportedForm)
	require.EqualError(t, err, "这份申报是 8-K，不是 3、4 或 5")
	gock.New(secHost).Get(docFolder + "form4.xml").Reply(200).BodyString(string(testdata(t, "form4.xml")))
	_, err = c.Form144(ctx, secHost+docFolder+"form4.xml")
	require.ErrorIs(t, err, ErrUnsupportedFormat)

	// 目录页下载失败。
	gock.New(secHost).Get(docIndex).Reply(500)
	_, err = c.Form144(ctx, secHost+docIndex)
	require.ErrorIs(t, err, ErrDownload)

	// 目录页超过上限。
	gock.New(secHost).Get(docIndex).Reply(200).SetHeader("Content-Length", "20971521").BodyString("<html/>")
	_, err = c.Ownership(ctx, secHost+docIndex)
	require.ErrorIs(t, err, ErrDocument)
	require.NotErrorIs(t, err, ErrDownload)

	// 文件超过上限。
	gock.New(secHost).Get(docFolder+"big.xml").Reply(200).SetHeader("Content-Length", "20971521").BodyString("<x/>")
	_, err = c.Ownership(ctx, secHost+docFolder+"big.xml")
	require.ErrorIs(t, err, ErrDocument)
	require.NotErrorIs(t, err, ErrDownload)
	require.True(t, gock.IsDone())
}
