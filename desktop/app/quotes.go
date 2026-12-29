package app

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/quoteservice"
)

const (
	// 自选上限是 500，旧列表可能超过上限，这里留出余量。
	maxQuoteCodes = 1000
)

// 与自选列表的代码规则一致：美股是 $AMD，基金等也可以保存。
var quoteCodePattern = regexp.MustCompile(`^[A-Z0-9$._-]{1,40}$`)

// desktopQuote 是行情接口的输出，字段和 sina.SecurityQuote 相同（volume 是成交金额，turnover 是成交数量），
// 只是基金净值没有成交时 volume、turnover 为 null，前端显示 —，不显示成 0。外层同名字段覆盖内嵌结构的字段。
type desktopQuote struct {
	*sina.SecurityQuote
	Volume   *float64 `json:"volume"`
	TurnOver *int64   `json:"turnover"`
}

func newDesktopQuote(q *sina.SecurityQuote) desktopQuote {
	shares, amount := q.Trade()
	return desktopQuote{SecurityQuote: q, Volume: amount, TurnOver: shares}
}

// handleQuotes 批量查询行情。不可用的证券列入 missing，不影响其他证券。
func (s *desktopServer) handleQuotes(w http.ResponseWriter, r *http.Request) {
	codes := []string{}
	for _, code := range strings.Split(r.URL.Query().Get("codes"), ",") {
		code = strings.ToUpper(strings.TrimSpace(code))
		if code == "" {
			continue
		}
		if !quoteCodePattern.MatchString(code) {
			writeError(w, http.StatusBadRequest, "证券代码格式无效")
			return
		}
		codes = append(codes, code)
	}
	if len(codes) == 0 || len(codes) > maxQuoteCodes {
		writeError(w, http.StatusBadRequest, "codes 须包含 1 至 1000 个证券代码")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	found, failed := quoteservice.Batch(ctx, codes)
	if r.Context().Err() != nil {
		return
	}
	results := make([]desktopQuote, 0, len(codes))
	missing := []string{}
	for _, code := range codes {
		if item := found[code]; item != nil {
			results = append(results, newDesktopQuote(item))
		} else {
			missing = append(missing, code)
		}
	}
	if len(results) == 0 && failed {
		writeError(w, http.StatusBadGateway, "行情获取失败，请稍后重试")
		return
	}
	writeJSON(w, map[string]any{"results": results, "missing": missing})
}
