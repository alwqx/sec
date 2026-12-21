package main

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
)

// nativePrefix 是原生能力的本地接口前缀，和前端路由、/api 不冲突。
const nativePrefix = "/__sec_native/"

// nativeHeader 携带进程内随机生成的密钥，只写在注入页面的脚本里，不经过命令行或其他进程。
const nativeHeader = "X-Sec-Native"

// nativeActions 把前端调用名映射到 Go 实现，参数是前端传来的字符串（打开目录时为空）。
type nativeActions map[string]func(arg string) error

// withNative 在工作台 handler 前加一层原生能力接口：POST /__sec_native/<name>，
// 仅接受本机 Host 且密钥非空并匹配时才执行。
// macOS / Windows 用 webview_go 的 Bind 把函数挂到 window 上；Wails 加载外部 URL 时没有等价的绑定，
// 所以改用同源 fetch + 注入脚本，前端仍调用 window.secOpenDisclosure 等，不需要改动。
func withNative(secret string, actions nativeActions, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, nativePrefix)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if !localHost(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if secret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(nativeHeader)), []byte(secret)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		action, ok := actions[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		var arg string
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&arg); err != nil {
			http.Error(w, "参数无效", http.StatusBadRequest)
			return
		}
		if err := action(arg); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// localHost 判断请求的 Host 是不是本机地址（与 desktop/app 的防 DNS 重绑定校验一致）。
func localHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return host == "127.0.0.1" || host == "localhost"
}

// bridgeJS 生成注入页面的脚本：仅在页面位于本地 origin 时，把每个原生能力挂成 window.<global>，
// 返回 Promise，失败时带上后端的错误信息。globals 是 window 上的函数名到接口名的映射。
//
// 时序约束：Wails v3 的 WebviewWindowOptions.JS 在每次 WindowLoadFinished（WEBKIT_LOAD_FINISHED）后执行，
// 晚于首屏脚本执行（不同于 webview_go 的 Bind 在文档开始注入）。前端组件不要在首屏渲染期同步依赖
// window.secOpen*，应在用户交互事件或加载完成后读取。
func bridgeJS(origin, secret string, globals map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "(()=>{if(location.origin!==%q)return;const call=n=>a=>fetch(%q+n,{method:'POST',headers:{%q:%q,'Content-Type':'application/json'},body:JSON.stringify(a??'')}).then(async r=>{if(!r.ok)throw new Error((await r.text()).trim())});", origin, nativePrefix, nativeHeader, secret)
	for _, global := range slices.Sorted(maps.Keys(globals)) {
		fmt.Fprintf(&b, "window[%q]=call(%q);", global, globals[global])
	}
	b.WriteString("})()")
	return b.String()
}
