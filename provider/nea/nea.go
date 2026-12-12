// Package nea 采集国家能源局（National Energy Administration）全社会用电量月度发布稿。
package nea

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/alwqx/sec/utils"
	"golang.org/x/net/html/charset"
)

const defaultBaseURL = "https://www.nea.gov.cn"

// Client 缓存经语义校验的国家能源局原始页面与列表数据；空目录禁用缓存。
type Client struct {
	CacheDir string
	Refresh  bool
	baseURL  string
}

func NewClient(cacheDir string) *Client {
	return &Client{CacheDir: cacheDir, baseURL: defaultBaseURL}
}

type cachedPayload struct {
	Source      string    `json:"source"`
	FetchedAt   time.Time `json:"fetched_at"`
	ContentType string    `json:"content_type"`
	Body        []byte    `json:"body"`
}

func (c *Client) base() string {
	if c.baseURL != "" {
		return c.baseURL
	}
	return defaultBaseURL
}

func (c *Client) resolve(base, href string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(href)
	if err != nil {
		return "", err
	}
	u = b.ResolveReference(u)
	local, err := url.Parse(c.base())
	if err != nil {
		return "", err
	}
	if u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Host != "www.nea.gov.cn" && u.Host != local.Host) {
		return "", fmt.Errorf("非国家能源局官方链接: %s", href)
	}
	if u.Host == "www.nea.gov.cn" {
		u.Scheme = "https"
	}
	u.Fragment = ""
	return u.String(), nil
}

func decodeHTML(payload cachedPayload) (*goquery.Document, error) {
	r, err := charset.NewReader(bytes.NewReader(payload.Body), payload.ContentType)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(r)
}

func (c *Client) fetchRaw(ctx context.Context, base, address string, validate func(cachedPayload) error) (cachedPayload, error) {
	if err := ctx.Err(); err != nil {
		return cachedPayload{}, err
	}
	resolved, err := c.resolve(base, address)
	if err != nil {
		return cachedPayload{}, err
	}
	hash := sha256.Sum256([]byte(resolved))
	path := filepath.Join(c.CacheDir, hex.EncodeToString(hash[:])+".json")
	if c.CacheDir != "" && !c.Refresh {
		if raw, err := os.ReadFile(path); err == nil {
			var payload cachedPayload
			if json.Unmarshal(raw, &payload) == nil && payload.Source == resolved && time.Since(payload.FetchedAt) >= 0 && time.Since(payload.FetchedAt) < 6*time.Hour {
				if validate == nil || validate(payload) == nil {
					return payload, nil
				}
			}
		}
	}
	slog.DebugContext(ctx, "请求国家能源局数据", "url", resolved)
	headers := http.Header{}
	headers.Set("User-Agent", utils.UserAgent())
	resp, err := utils.MakeRequest(ctx, http.MethodGet, resolved, headers, nil, 30*time.Second)
	if err != nil {
		return cachedPayload{}, fmt.Errorf("请求国家能源局失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return cachedPayload{}, fmt.Errorf("国家能源局返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil {
		return cachedPayload{}, err
	}
	if len(raw) > 8<<20 {
		return cachedPayload{}, fmt.Errorf("国家能源局页面超过8MiB")
	}
	payload := cachedPayload{
		Source:      resolved,
		FetchedAt:   time.Now().UTC(),
		ContentType: resp.Header.Get("Content-Type"),
		Body:        raw,
	}
	if validate != nil {
		if err := validate(payload); err != nil {
			return cachedPayload{}, err
		}
	}
	if c.CacheDir != "" {
		if err := c.save(path, payload); err != nil {
			return cachedPayload{}, err
		}
	}
	return payload, nil
}

func (c *Client) getDoc(ctx context.Context, base, address string, validate func(*goquery.Document) error) (*goquery.Document, time.Time, error) {
	var parsed *goquery.Document
	payload, err := c.fetchRaw(ctx, base, address, func(p cachedPayload) error {
		doc, err := decodeHTML(p)
		if err != nil {
			return fmt.Errorf("解码国家能源局页面失败: %w", err)
		}
		if validate != nil {
			if err := validate(doc); err != nil {
				return err
			}
		}
		parsed = doc
		return nil
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	if parsed == nil {
		doc, err := decodeHTML(payload)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("解码国家能源局页面失败: %w", err)
		}
		parsed = doc
	}
	return parsed, payload.FetchedAt, nil
}

func (c *Client) save(path string, payload cachedPayload) error {
	if err := os.MkdirAll(c.CacheDir, 0755); err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(c.CacheDir, ".nea-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
