// Package swsresearch 下载并解析申万宏源研究官网公布的申万行业分类（2021 版）：
// 行业代码表 SwClassCode_2021.xls 和个股行业归属历史 StockClassifyUse_stock.xls。
package swsresearch

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/alwqx/sec/internal/xls"
	"github.com/alwqx/sec/utils"
)

const (
	DefaultBaseURL = "https://www.swsresearch.com/swindex/pdf/SwClass2021"
	classCodeFile  = "SwClassCode_2021.xls"
	stockFile      = "StockClassifyUse_stock.xls"
	// 两个文件分别约 70 KB、1.2 MB，上限留足余量，防止异常响应占满内存。
	maxFileSize = 32 << 20
	timeout     = 60 * time.Second
)

// intermediatePEM 是 www.swsresearch.com 证书的签发 CA（GeoTrust G2 TLS CN RSA4096 SHA256 2022 CA1，2032-12-14 到期，
// 由系统信任的 DigiCert Global Root G2 签发）。服务器握手时只发送站点证书、不发送中间证书，浏览器会按证书里的 AIA
// 地址自动补全，Go 不会，直接请求会报证书错误，所以这里内置。
//
//go:embed geotrust_g2_tls_cn_rsa4096_2022_ca1.pem
var intermediatePEM []byte

// Client 下载申万行业分类文件。零值不可用，用 NewClient 创建。
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// NewClient 返回使用官网地址和补全证书链的 HTTP 客户端。
func NewClient() *Client {
	system, err := x509.SystemCertPool()
	if err != nil {
		system = x509.NewCertPool()
	}
	return &Client{BaseURL: DefaultBaseURL, HTTP: &http.Client{Timeout: timeout, Transport: transport(system, intermediatePEM)}}
}

// transport 返回信任 roots 加内置中间证书的 Transport，只用于这个客户端。
//
// Go 的 tls.Config 不能额外提供中间证书，只能把它放进受信任的证书池。证书校验仍由标准库完成（有效期、用途、主机名），
// 不关闭任何检查；多信任的只有这一张本来就由系统根证书签发的 CA，接受的站点证书范围和补全证书链后基本一样。
func transport(roots *x509.CertPool, extraPEM []byte) *http.Transport {
	pool := roots.Clone()
	pool.AppendCertsFromPEM(extraPEM)
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
	return base
}

func (c *Client) download(ctx context.Context, name string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", utils.UserAgent())
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载申万行业分类 %s 失败: %w", name, err)
	}
	defer resp.Body.Close()
	if err := utils.CheckStatus(resp); err != nil {
		return nil, fmt.Errorf("下载申万行业分类 %s 失败: %w", name, err)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("下载申万行业分类 %s 失败: %w", name, err)
	}
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("申万行业分类 %s 超过 %d MB", name, maxFileSize>>20)
	}
	return data, nil
}

// Industry 是代码表的一行。一级行业只有 L1，二级行业有 L1、L2，三级行业三个都有。
type Industry struct {
	Code string
	L1   string
	L2   string
	L3   string
}

// Level 返回行业级别 1、2、3。
func (i Industry) Level() int {
	switch {
	case i.L3 != "":
		return 3
	case i.L2 != "":
		return 2
	}
	return 1
}

// Name 返回本级行业名称。
func (i Industry) Name() string {
	switch i.Level() {
	case 3:
		return i.L3
	case 2:
		return i.L2
	}
	return i.L1
}

// Assignment 是个股归属历史的一行：Stock 从 Start 起归入 Code，直到同一只股票的下一条记录。
type Assignment struct {
	Stock   string    // 6 位代码，不带交易所
	Start   time.Time // 计入日期
	Code    string    // 行业代码，2021-07-30 之前的记录是旧版代码
	Updated time.Time // 更新日期
}

// Industries 下载并解析行业代码表。
func (c *Client) Industries(ctx context.Context) ([]Industry, error) {
	data, err := c.download(ctx, classCodeFile)
	if err != nil {
		return nil, err
	}
	return ParseIndustries(data)
}

// Assignments 下载并解析个股行业归属历史。
func (c *Client) Assignments(ctx context.Context) ([]Assignment, error) {
	data, err := c.download(ctx, stockFile)
	if err != nil {
		return nil, err
	}
	return ParseAssignments(data)
}

func readTable(data []byte, file string, header []string) ([][]xls.Cell, error) {
	rows, err := xls.FirstSheet(data)
	if err != nil {
		return nil, fmt.Errorf("解析申万行业分类 %s 失败: %w", file, err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("申万行业分类 %s 是空表", file)
	}
	got := make([]string, 0, len(rows[0]))
	for _, cell := range rows[0] {
		got = append(got, strings.TrimSpace(cell.Text()))
	}
	if len(got) < len(header) || !slices.Equal(got[:len(header)], header) {
		return nil, fmt.Errorf("申万行业分类 %s 的表头变了：%v，期望 %v", file, got, header)
	}
	return rows[1:], nil
}

func cellText(row []xls.Cell, i int) string {
	if i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i].Text())
}

// ParseIndustries 解析 SwClassCode_2021.xls。
func ParseIndustries(data []byte) ([]Industry, error) {
	rows, err := readTable(data, classCodeFile, []string{"行业代码", "一级行业名称", "二级行业名称", "三级行业名称"})
	if err != nil {
		return nil, err
	}
	out := make([]Industry, 0, len(rows))
	for i, row := range rows {
		item := Industry{Code: cellText(row, 0), L1: cellText(row, 1), L2: cellText(row, 2), L3: cellText(row, 3)}
		if item.Code == "" && item.L1 == "" {
			continue
		}
		if len(item.Code) != 6 || item.L1 == "" || (item.L3 != "" && item.L2 == "") {
			return nil, fmt.Errorf("申万行业代码表第 %d 行格式不对：%+v", i+2, item)
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("申万行业代码表没有数据")
	}
	return out, nil
}

// ParseAssignments 解析 StockClassifyUse_stock.xls。日期列是 Excel 日期序列号。
func ParseAssignments(data []byte) ([]Assignment, error) {
	rows, err := readTable(data, stockFile, []string{"股票代码", "计入日期", "行业代码", "更新日期"})
	if err != nil {
		return nil, err
	}
	out := make([]Assignment, 0, len(rows))
	for i, row := range rows {
		stock, code := cellText(row, 0), cellText(row, 2)
		if stock == "" && code == "" {
			continue
		}
		if len(stock) != 6 || len(code) != 6 || len(row) < 2 || row[1].Kind != xls.Number {
			return nil, fmt.Errorf("申万个股行业归属第 %d 行格式不对：%s %s", i+2, stock, code)
		}
		item := Assignment{Stock: stock, Start: xls.DateFromSerial(row[1].Num), Code: code}
		if len(row) > 3 && row[3].Kind == xls.Number {
			item.Updated = xls.DateFromSerial(row[3].Num)
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("申万个股行业归属没有数据")
	}
	return out, nil
}
