package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/alwqx/sec/desktop/ui"
	"github.com/alwqx/sec/provider/sina"
)

// desktopServer 提供本地 HTTP 服务：/api/* JSON 接口 + 前端静态资源。
type desktopServer struct {
	token string
	dev   bool
	web   bool // 由 sec web 在浏览器中提供，而不是 Desktop 窗口
	// persistentToken 表示 token 跨重启不变（sec web），cookie 设置有效期。
	persistentToken bool
	launches        launchCodes
	workspace       workspaceStore
	downloadRoot    string
	asks            askConversations
	updates         selfUpdate
	telemetry       *telemetryRecorder // 为 nil 时不记录埋点（单元测试直接构造 desktopServer）
}

// Handler 返回装配好的路由。
func (s *desktopServer) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.Handle("GET /api/v1/version", s.withAuth(http.HandlerFunc(s.handleVersion)))
	mux.Handle("GET /api/v1/updates", s.withAuth(http.HandlerFunc(s.handleUpdates)))
	mux.Handle("POST /api/v1/updates/install", s.withAuth(http.HandlerFunc(s.handleUpdateInstall)))
	// API 路由：显式方法 + 路径，避免与 SPA 的 GET / 冲突。
	// dev 模式跳过鉴权并打开 CORS。
	mux.Handle("GET /api/v1/search", s.withAuth(s.withCORS(http.HandlerFunc(s.handleSearch))))
	mux.Handle("GET /api/v1/quote", s.withAuth(s.withCORS(http.HandlerFunc(s.handleQuote))))
	mux.Handle("GET /api/v1/quotes", s.withAuth(http.HandlerFunc(s.handleQuotes)))

	mux.Handle("GET /api/v1/metrics", s.withAuth(s.withCORS(http.HandlerFunc(s.handleMetrics))))
	mux.Handle("GET /api/v1/company", s.withAuth(s.withCORS(http.HandlerFunc(s.handleCompany))))
	mux.Handle("GET /api/v1/dividends", s.withAuth(s.withCORS(http.HandlerFunc(s.handleDividends))))

	mux.Handle("GET /api/v1/watchlist", s.withAuth(http.HandlerFunc(s.handleWatchlist)))
	mux.Handle("POST /api/v1/watchlist", s.withAuth(http.HandlerFunc(s.handleWatchlist)))
	mux.Handle("GET /api/v1/watchlist/checklist", s.withAuth(http.HandlerFunc(s.handleWatchlistChecklist)))
	mux.Handle("GET /api/v1/watchlist/lookthrough", s.withAuth(http.HandlerFunc(s.handleWatchlistLookThrough)))
	mux.Handle("GET /api/v1/workspace", s.withAuth(http.HandlerFunc(s.handleWorkspace)))
	mux.Handle("PUT /api/v1/workspace", s.withAuth(http.HandlerFunc(s.handleWorkspace)))
	mux.Handle("PUT /api/v1/workspace/sidebar", s.withAuth(http.HandlerFunc(s.handleSidebar)))
	mux.Handle("GET /api/v1/bond", s.withAuth(s.withCORS(http.HandlerFunc(s.handleBond))))
	mux.Handle("GET /api/v1/metal", s.withAuth(s.withCORS(http.HandlerFunc(s.handleMetal))))
	mux.Handle("GET /api/v1/fund/overview", s.withAuth(s.withCORS(http.HandlerFunc(s.handleFundOverview))))
	mux.Handle("GET /api/v1/hk/company", s.withAuth(s.withCORS(http.HandlerFunc(s.handleHKCompany))))
	mux.Handle("GET /api/v1/hk/dividends", s.withAuth(s.withCORS(http.HandlerFunc(s.handleHKDividends))))
	mux.Handle("GET /api/v1/hk/financials", s.withAuth(s.withCORS(http.HandlerFunc(s.handleHKFinancials))))
	mux.Handle("GET /api/v1/us/company", s.withAuth(s.withCORS(http.HandlerFunc(s.handleUSCompany))))
	mux.Handle("GET /api/v1/us/financials", s.withAuth(s.withCORS(http.HandlerFunc(s.handleUSFinancials))))
	mux.Handle("GET /api/v1/us/financials/charts", s.withAuth(s.withCORS(http.HandlerFunc(s.handleUSFinancialCharts))))
	mux.Handle("GET /api/v1/us/dividends", s.withAuth(s.withCORS(http.HandlerFunc(s.handleUSDividends))))
	mux.Handle("GET /api/v1/filings", s.withAuth(s.withCORS(http.HandlerFunc(s.handleFilings))))
	mux.Handle("GET /api/v1/filings/risks", s.withAuth(s.withCORS(http.HandlerFunc(s.handleFilingRisks))))
	mux.Handle("GET /api/v1/commodity", s.withAuth(s.withCORS(http.HandlerFunc(s.handleCommodities))))
	mux.Handle("GET /api/v1/commodity/history", s.withAuth(s.withCORS(http.HandlerFunc(s.handleCommodityHistory))))
	mux.Handle("GET /api/v1/macro/catalog", s.withAuth(http.HandlerFunc(s.handleMacroCatalog)))
	mux.Handle("GET /api/v1/macro/data", s.withAuth(http.HandlerFunc(s.handleMacroData)))
	mux.Handle("GET /api/v1/macro/compare", s.withAuth(http.HandlerFunc(s.handleMacroCompare)))
	mux.Handle("GET /api/v1/macro/cross-asset", s.withAuth(http.HandlerFunc(s.handleMacroCrossAsset)))
	mux.Handle("GET /api/v1/fx/options", s.withAuth(http.HandlerFunc(s.handleFXOptions)))
	mux.Handle("GET /api/v1/fx/data", s.withAuth(http.HandlerFunc(s.handleFXData)))
	mux.Handle("GET /api/v1/history", s.withAuth(http.HandlerFunc(s.handleHistory)))
	mux.Handle("GET /api/v1/strategy", s.withAuth(http.HandlerFunc(s.handleStrategy)))
	mux.Handle("GET /api/v1/simulate", s.withAuth(http.HandlerFunc(s.handleSimulate)))
	mux.Handle("GET /api/v1/valuation", s.withAuth(http.HandlerFunc(s.handleValuation)))
	mux.Handle("GET /api/v1/quality", s.withAuth(http.HandlerFunc(s.handleQuality)))
	mux.Handle("GET /api/v1/ipo/prospectuses", s.withAuth(http.HandlerFunc(s.handleProspectuses)))
	mux.Handle("POST /api/v1/ipo/prospectuses/download", s.withAuth(http.HandlerFunc(s.handleProspectusDownload)))
	mux.Handle("GET /api/v1/ipo/announcements", s.withAuth(http.HandlerFunc(s.handleIPOAnnouncements)))
	mux.Handle("GET /api/v1/ipo", s.withAuth(http.HandlerFunc(s.handleIPO)))
	mux.Handle("GET /api/v1/announcements", s.withAuth(http.HandlerFunc(s.handleAnnouncements)))
	mux.Handle("POST /api/v1/financials/export", s.withAuth(http.HandlerFunc(s.handleFinancialExport)))
	mux.Handle("POST /api/v1/financials/charts/download", s.withAuth(http.HandlerFunc(s.handleChartDownload)))
	mux.Handle("GET /api/v1/annual-reports", s.withAuth(http.HandlerFunc(s.handleAnnualReports)))
	mux.Handle("GET /api/v1/annual-reports/plan", s.withAuth(s.withCORS(http.HandlerFunc(s.handleAnnualReportPlan))))
	mux.Handle("POST /api/v1/annual-reports/download", s.withAuth(http.HandlerFunc(s.handleAnnualDownload)))
	mux.Handle("GET /api/v1/financials", s.withAuth(http.HandlerFunc(s.handleFinancials)))
	mux.Handle("GET /api/v1/financials/charts", s.withAuth(http.HandlerFunc(s.handleFinancialCharts)))
	mux.Handle("GET /api/v1/ai", s.withAuth(http.HandlerFunc(s.handleAISettings)))
	mux.Handle("POST /api/v1/ai/profiles", s.withAuth(http.HandlerFunc(s.handleAIAddProfile)))
	mux.Handle("PUT /api/v1/ai/profiles/{name}", s.withAuth(http.HandlerFunc(s.handleAIEditProfile)))
	mux.Handle("DELETE /api/v1/ai/profiles/{name}", s.withAuth(http.HandlerFunc(s.handleAIRemoveProfile)))
	mux.Handle("PUT /api/v1/ai/profiles/{name}/key", s.withAuth(http.HandlerFunc(s.handleAISetKey)))
	mux.Handle("DELETE /api/v1/ai/profiles/{name}/key", s.withAuth(http.HandlerFunc(s.handleAIUnsetKey)))
	mux.Handle("POST /api/v1/ai/profiles/{name}/test", s.withAuth(http.HandlerFunc(s.handleAITestProfile)))
	mux.Handle("POST /api/v1/ai/valuation", s.withAuth(http.HandlerFunc(s.handleAIValuation)))
	mux.Handle("POST /api/v1/ai/announcements/summary", s.withAuth(http.HandlerFunc(s.handleAIAnnouncement)))
	mux.Handle("POST /api/v1/ai/annual-reports/summary", s.withAuth(http.HandlerFunc(s.handleAIAnnualReportSummary)))
	mux.Handle("POST /api/v1/ai/filings/summary", s.withAuth(http.HandlerFunc(s.handleAIFiling)))
	mux.Handle("POST /api/v1/ai/filings/risks", s.withAuth(http.HandlerFunc(s.handleAIFilingRisks)))
	mux.Handle("POST /api/v1/ai/prospectus/ask", s.withAuth(http.HandlerFunc(s.handleAIProspectus)))
	mux.Handle("POST /api/v1/ai/ask", s.withAuth(http.HandlerFunc(s.handleAIAsk)))
	mux.Handle("PUT /api/v1/ai/default", s.withAuth(http.HandlerFunc(s.handleAIDefault)))
	mux.Handle("PUT /api/v1/ai/enabled", s.withAuth(http.HandlerFunc(s.handleAIEnabled)))
	mux.Handle("GET /api/v1/telemetry/settings", s.withAuth(http.HandlerFunc(s.handleTelemetrySettings)))
	mux.Handle("PUT /api/v1/telemetry/settings", s.withAuth(http.HandlerFunc(s.handleTelemetrySetEnabled)))
	mux.Handle("POST /api/v1/telemetry/reset-id", s.withAuth(http.HandlerFunc(s.handleTelemetryResetID)))
	mux.Handle("POST /api/v1/telemetry", s.withAuth(http.HandlerFunc(s.handleTelemetryEvent)))

	// 前端 SPA：先尝试真实文件，否则回退 index.html（支持前端路由）。
	mux.Handle("GET /", s.spa())

	// 兜底捕获 panic，避免单个 provider 异常拖垮整个桌面进程。
	return s.withRecover(s.withTelemetry(mux))
}

// publicHandler 是实际对外提供服务的 handler，比 Handler 多一层 Host 校验。
func (s *desktopServer) publicHandler() http.Handler {
	return s.withHost(s.Handler())
}

// withHost 只接受本机地址。否则网页可以用 DNS 重绑定把自己的域名解析到本机，拿到页面下发的 token cookie 后调用接口。
func (s *desktopServer) withHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localHost(r.Host) {
			writeError(w, http.StatusForbidden, "访问验证失败，请刷新页面或重新打开应用")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localHost 判断请求的 Host 是不是本机地址，可以带端口。
func localHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return host == "127.0.0.1" || host == "localhost"
}

// tokenCookie 返回鉴权 cookie 名。浏览器的 cookie 不区分端口，名字带上端口，
// 同时打开的多个 sec web（或本机其他服务）就不会互相覆盖 token。
func tokenCookie(r *http.Request) string {
	if _, port, err := net.SplitHostPort(r.Host); err == nil {
		return "sec_token_" + port
	}
	return "sec_token"
}

// withRecover 捕获 handler 中未预料的 panic，返回 500 JSON 而非空连接。
func (s *desktopServer) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				slog.Error("panic serving request", "path", r.URL.Path, "panic", p)
				writeError(w, http.StatusInternalServerError, "服务暂时不可用，请稍后重试")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// withAuth 校验 cookie token，防止本机其他程序跨站调用。
func (s *desktopServer) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.dev {
			next.ServeHTTP(w, r)
			return
		}
		if !s.authorized(r) {
			skipTelemetry(w)
			writeError(w, http.StatusForbidden, "访问验证失败，请刷新页面或重新打开应用")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// withCORS 仅在 dev 模式打开跨域，供 Vite dev server 直连。
func (s *desktopServer) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.dev {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// spa 返回前端静态资源 handler。首页和静态资源同样要求 token cookie，cookie 只经启动链接下发（见 launch.go）。
func (s *desktopServer) spa() http.Handler {
	fsys, err := ui.FS()
	if err != nil {
		// 不应发生：占位 dist 保证 ui/dist 始终存在。
		panic(err)
	}
	fileServer := http.FileServer(http.FS(fsys))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.launch(w, r) {
			return
		}
		if !s.dev && !s.authorized(r) {
			writeLaunchRequired(w)
			return
		}

		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := fs.Stat(fsys, p); err == nil && !f.IsDir() {
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		data, err := fs.ReadFile(fsys, "index.html")
		if err != nil {
			http.Error(w, "前端未构建：请先在 desktop/ui 执行 npm run build", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})
}

// handleSearch 搜索证券。
func (s *desktopServer) handleSearch(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "缺少 key 参数")
		return
	}
	results, err := sina.Search(r.Context(), key)
	if err != nil {
		if r.Context().Err() == nil {
			slog.ErrorContext(r.Context(), "搜索证券失败", "error", err)
			writeError(w, http.StatusBadGateway, "搜索失败，请稍后重试")
		}
		return
	}
	if results == nil {
		results = []*sina.BasicSecurity{}
	}
	writeJSON(w, map[string]any{"results": results})
}

// handleQuote 查询单只证券行情。
func (s *desktopServer) handleQuote(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeError(w, http.StatusBadRequest, "缺少 code 参数")
		return
	}
	q, err := sina.QuerySecQuote(r.Context(), code)
	if errors.Is(err, sina.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "query quote", "code", code, "error", err)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, newDesktopQuote(q))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write json", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// companyCode 只接受沪深北 A 股代码，避免将其他市场代码发送到 A 股页面。
var aShareCode = regexp.MustCompile(`^(SH|SZ|BJ)[0-9]{6}$`)

func companyCode(w http.ResponseWriter, r *http.Request) string {
	if code := companyExCode(w, r); code != "" {
		return code[2:]
	}
	return ""
}

// companyExCode 校验并返回带交易所的代码，如 SH600036；不合法时写入 400 并返回空字符串。
func companyExCode(w http.ResponseWriter, r *http.Request) string {
	code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
	if !aShareCode.MatchString(code) {
		writeError(w, http.StatusBadRequest, "此功能暂仅支持沪深北 A 股，请提供带交易所的六位代码")
		return ""
	}
	return code
}

func (s *desktopServer) handleCompany(w http.ResponseWriter, r *http.Request) {
	code := companyCode(w, r)
	if code == "" {
		return
	}
	corp, err := sina.QueryBasicCorp(r.Context(), code)
	if err != nil {
		slog.ErrorContext(r.Context(), "查询公司资料失败", "code", code, "error", err)
		writeError(w, http.StatusBadGateway, "公司资料获取失败，请稍后重试")
		return
	}
	if corp == nil || strings.TrimSpace(corp.Name) == "" {
		writeError(w, http.StatusNotFound, "暂无公司资料")
		return
	}
	writeJSON(w, map[string]any{
		"name": corp.Name, "en_name": corp.EnName, "history_name": corp.HistoryName,
		"listing_date": corp.Date, "listing_price": corp.Price, "website": corp.WebSite,
		"register_address": corp.RegisterAddress, "business_address": corp.BusinessAddress,
		"main_business": corp.MainBusiness,
	})
}

func (s *desktopServer) handleDividends(w http.ResponseWriter, r *http.Request) {
	code := companyCode(w, r)
	if code == "" {
		return
	}
	dividends, err := sina.QueryDividends(r.Context(), code)
	if err != nil {
		slog.ErrorContext(r.Context(), "查询分红失败", "code", code, "error", err)
		writeError(w, http.StatusBadGateway, "分红记录获取失败，请稍后重试")
		return
	}
	results := make([]map[string]any, 0, len(dividends))
	for _, d := range dividends {
		results = append(results, map[string]any{
			"public_date": d.PublicDate, "record_date": d.RecordDate, "dividend_date": d.DividendedDate,
			"shares": d.Shares, "add_shares": d.AddShares, "bonus": d.Bonus,
		})
	}
	writeJSON(w, map[string]any{"results": results})
}
