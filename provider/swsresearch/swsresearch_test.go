package swsresearch

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// testdata 里的两个文件由 xlwt 按官网文件的表头和列类型生成，内容是节选并改小的样本。
func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return data
}

func TestParseIndustries(t *testing.T) {
	items, err := ParseIndustries(readFixture(t, classCodeFile))
	require.NoError(t, err)
	require.Len(t, items, 14)
	require.Equal(t, Industry{Code: "110000", L1: "农林牧渔"}, items[0])
	require.Equal(t, 1, items[0].Level())
	require.Equal(t, "种植业", items[1].Name())
	require.Equal(t, 2, items[1].Level())
	require.Equal(t, "种子", items[2].Name())
	require.Equal(t, 3, items[2].Level())
}

func TestParseAssignments(t *testing.T) {
	items, err := ParseAssignments(readFixture(t, stockFile))
	require.NoError(t, err)
	require.Len(t, items, 11)
	require.Equal(t, "000001", items[0].Stock)
	require.Equal(t, "1991-04-03", items[0].Start.Format(time.DateOnly))
	require.Equal(t, "440101", items[0].Code)
	require.Equal(t, "2026-12-04", items[0].Updated.Format(time.DateOnly))
	require.Equal(t, "2021-07-30", items[2].Start.Format(time.DateOnly))
}

func TestParseRejectsWrongHeader(t *testing.T) {
	// 代码表和归属表互换：表头对不上时报错，而不是把数据解析错。
	_, err := ParseIndustries(readFixture(t, stockFile))
	require.ErrorContains(t, err, "表头变了")
	_, err = ParseAssignments(readFixture(t, classCodeFile))
	require.ErrorContains(t, err, "表头变了")
	_, err = ParseAssignments([]byte("<html>维护中</html>"))
	require.ErrorContains(t, err, "解析申万行业分类")
}

func TestClientDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NotEmpty(t, r.Header.Get("User-Agent"))
		switch r.URL.Path {
		case "/SwClass2021/" + classCodeFile:
			_, _ = w.Write(readFixture(t, classCodeFile))
		case "/SwClass2021/" + stockFile:
			_, _ = w.Write(readFixture(t, stockFile))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := &Client{BaseURL: server.URL + "/SwClass2021/", HTTP: server.Client()}
	industries, err := client.Industries(context.Background())
	require.NoError(t, err)
	require.Len(t, industries, 14)
	assignments, err := client.Assignments(context.Background())
	require.NoError(t, err)
	require.Len(t, assignments, 11)

	client.BaseURL = server.URL + "/missing"
	_, err = client.Industries(context.Background())
	require.ErrorContains(t, err, "HTTP 404")
}

func TestIntermediateEmbedded(t *testing.T) {
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(intermediatePEM))
	config := NewClient().HTTP.Transport.(*http.Transport).TLSClientConfig
	require.NotNil(t, config.RootCAs)
	require.False(t, config.InsecureSkipVerify)
}

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newCert(t *testing.T, template *x509.Certificate, parent *testCA) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signer, parentCert := key, template
	if parent != nil {
		signer, parentCert = parent.key, parent.cert
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parentCert, &key.PublicKey, signer)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return &testCA{cert, key}
}

// 和 www.swsresearch.com 一样只发送站点证书的 TLS 服务器：信任根证书加上内置的中间证书才能连上，
// 只信任根证书、主机名不符或者没有中间证书都失败。
func TestTransportCompletesChain(t *testing.T) {
	now := time.Now()
	ca := func(serial int64, name string) *x509.Certificate {
		return &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	}
	root := newCert(t, ca(1, "root"), nil)
	inter := newCert(t, ca(2, "inter"), root)
	leaf := newCert(t, &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, inter)

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leaf.cert.Raw}, PrivateKey: leaf.key}}}
	server.StartTLS()
	defer server.Close()
	url := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)

	roots := x509.NewCertPool()
	roots.AddCert(root.cert)
	interPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: inter.cert.Raw})
	get := func(transport *http.Transport, target string) error {
		resp, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Get(target)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}

	require.NoError(t, get(transport(roots, interPEM), url))
	require.Error(t, get(transport(roots, nil), url), "缺中间证书")
	require.Error(t, get(transport(x509.NewCertPool(), nil), url), "根证书不受信任")
	require.Error(t, get(transport(roots, interPEM), server.URL), "主机名不符：证书只有 localhost")
}

func TestLive(t *testing.T) {
	t.Skip("仅用于开发调试")
	client := NewClient()
	industries, err := client.Industries(context.Background())
	require.NoError(t, err)
	t.Log(len(industries))
	assignments, err := client.Assignments(context.Background())
	require.NoError(t, err)
	t.Log(len(assignments))
}
