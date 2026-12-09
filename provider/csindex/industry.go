// Package csindex 读取中证指数官网（www.csindex.com.cn）的“行业分类查询”结果：
// 每只证券当前的中证行业分类（四级）和证监会行业分类（门类、大类）。官网只提供当前结果，没有历史。
package csindex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/alwqx/sec/utils"
)

const (
	DefaultBaseURL = "https://www.csindex.com.cn/csindex-home"
	searchPath     = "/indexInfo/security-industry-search"
	pageTimeout    = 90 * time.Second
	maxPages       = 20
	maxBody        = 64 << 20
)

// pageSize 是每页条数：2000 条约 10 秒，页太大时上游很慢，容易超时。测试时调小。
var pageSize = 2000

// Classification 是一只证券当前的行业分类，字段名沿用官网接口：cics 是中证行业，csrc 是证监会行业。
type Classification struct {
	SecurityCode string `json:"securityCode"`
	SecurityName string `json:"securityName"`
	Cics1stCode  string `json:"cics1stCode"`
	Cics1stName  string `json:"cics1stName"`
	Cics2ndCode  string `json:"cics2ndCode"`
	Cics2ndName  string `json:"cics2ndName"`
	Cics3rdCode  string `json:"cics3rdCode"`
	Cics3rdName  string `json:"cics3rdName"`
	Cics4thCode  string `json:"cics4thCode"`
	Cics4thName  string `json:"cics4thName"`
	Csrc1stCode  string `json:"csrc1stCode"`
	Csrc1stName  string `json:"csrc1stName"`
	Csrc2ndCode  string `json:"csrc2ndCode"`
	Csrc2ndName  string `json:"csrc2ndName"`
}

// IsAShare 判断是不是沪深北 A 股：6 位数字代码。官网结果里还有港股（如 0700.HK）。
func (c Classification) IsAShare() bool {
	if len(c.SecurityCode) != 6 {
		return false
	}
	for _, r := range c.SecurityCode {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

type searchResponse struct {
	Code    string           `json:"code"`
	Msg     string           `json:"msg"`
	Success bool             `json:"success"`
	Total   int              `json:"total"`
	Data    []Classification `json:"data"`
}

// Client 查询中证行业分类。零值不可用，用 NewClient 创建。
type Client struct {
	BaseURL string
	// Timeout 是单页请求的超时时间。
	Timeout time.Duration
}

func NewClient() *Client {
	return &Client{BaseURL: DefaultBaseURL, Timeout: pageTimeout}
}

func (c *Client) page(ctx context.Context, num int) (*searchResponse, error) {
	body, _ := json.Marshal(map[string]any{"searchInput": "", "pageNum": num, "pageSize": pageSize})
	headers := http.Header{"Content-Type": {"application/json"}}
	resp, err := utils.MakeRequest(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+searchPath, headers, bytes.NewReader(body), c.Timeout)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := utils.CheckStatus(resp); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	var out searchResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("解析中证行业分类失败: %w", err)
	}
	if !out.Success || out.Code != "200" {
		return nil, fmt.Errorf("中证指数官网返回错误：%s %s", out.Code, out.Msg)
	}
	return &out, nil
}

// All 分页取回全部证券的当前分类（含港股，调用方按 IsAShare 过滤）。条数和上游的总数对不上时报错，避免把不完整的结果当成全量。
func (c *Client) All(ctx context.Context) ([]Classification, error) {
	var out []Classification
	total := -1
	for num := 1; num <= maxPages; num++ {
		page, err := c.page(ctx, num)
		if err != nil {
			return nil, fmt.Errorf("获取中证行业分类第 %d 页失败: %w", num, err)
		}
		if total < 0 {
			total = page.Total
		}
		out = append(out, page.Data...)
		slog.DebugContext(ctx, "中证行业分类", "page", num, "rows", len(page.Data), "total", total)
		if len(page.Data) < pageSize || len(out) >= total {
			break
		}
	}
	if total <= 0 || len(out) != total {
		return nil, fmt.Errorf("中证行业分类不完整：取到 %d 条，上游共 %d 条", len(out), total)
	}
	return out, nil
}
