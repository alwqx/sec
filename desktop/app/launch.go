package app

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"sync"
)

// launchParam 是启动链接里一次性凭据的查询参数名。
const launchParam = "launch"

// launchCodes 是一次性启动凭据。打开首页本身不再下发 token：只有带着有效凭据的启动链接，
// 或已经有有效 token cookie 的浏览器才能进入，本机其他进程和账户访问端口拿不到 token。
// 凭据用一次就作废，即使出现在浏览器历史或系统进程参数里也不能再用。
type launchCodes struct {
	mu    sync.Mutex
	codes map[string]bool
}

// issue 生成一个新的一次性凭据。
func (l *launchCodes) issue() string {
	code := newToken()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.codes == nil {
		l.codes = make(map[string]bool)
	}
	l.codes[code] = true
	return code
}

// consume 校验并作废凭据。
func (l *launchCodes) consume(code string) bool {
	if code == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.codes[code] {
		return false
	}
	delete(l.codes, code)
	return true
}

// authorized 判断请求是否带着有效的 token cookie。
func (s *desktopServer) authorized(r *http.Request) bool {
	c, err := r.Cookie(tokenCookie(r))
	return err == nil && s.token != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) == 1
}

// setTokenCookie 下发 token。sec web 的 token 跨重启不变，cookie 保留 30 天，收藏的地址下次可以直接打开；
// Desktop 每次启动换 token，用会话 cookie。
// 经 HTTPS 访问时设 Secure。现在只在本机回环地址上提供 HTTP，这时不能设：Safari 和 macOS 的 WKWebView
// 在 http://localhost、127.0.0.1 上不接受 Secure cookie（Chrome、Firefox 例外），设了 Desktop 窗口和 Safari 就进不去。
func (s *desktopServer) setTokenCookie(w http.ResponseWriter, r *http.Request) {
	cookie := &http.Cookie{Name: tokenCookie(r), Value: s.token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
	if s.persistentToken {
		cookie.MaxAge = 30 * 24 * 60 * 60
	}
	http.SetCookie(w, cookie)
}

// launch 处理首页请求里的启动凭据：凭据有效时下发 cookie，然后去掉凭据重定向，地址栏和历史里不留可用的链接。
// 返回 true 表示已经写好响应。
func (s *desktopServer) launch(w http.ResponseWriter, r *http.Request) bool {
	query := r.URL.Query()
	if !query.Has(launchParam) {
		return false
	}
	if !s.launches.consume(query.Get(launchParam)) && !s.authorized(r) {
		writeLaunchRequired(w)
		return true
	}
	if !s.authorized(r) {
		s.setTokenCookie(w, r)
	}
	query.Del(launchParam)
	target := url.URL{Path: r.URL.Path, RawQuery: query.Encode()}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target.String(), http.StatusSeeOther)
	return true
}

// writeLaunchRequired 返回没有凭据时的提示页，不下发 token。
func writeLaunchRequired(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>SEC · 研究工作台</title></head>
<body style="font-family:system-ui,sans-serif;max-width:36em;margin:4em auto;line-height:1.6">
<h1>需要通过启动链接打开</h1>
<p>为防止本机其他程序或账户使用工作台，需要从启动链接进入。请重新运行 <code>sec web</code>，它会自动打开浏览器，并在终端打印一次性访问链接。</p>
<p>链接用过一次就失效；打开过的浏览器会记住登录 30 天，之后可以直接访问收藏的地址。</p>
</body></html>`))
}
