# sec web

`sec web` 在本机起一个 HTTP 服务，用浏览器打开和 Desktop 一样的研究工作台：页面、菜单、接口和本地数据（自选、工作台偏好、AI 模型配置、下载目录）都和 Desktop 共用。适合没有 Desktop 安装包的 Linux（Desktop 在 Linux 上需自行编译，见 [Desktop 文档](desktop.md#linux)）、无图形界面的服务器，或者不想安装 Desktop 的时候。

```shell
sec web                 # 监听 127.0.0.1:8686 并打开默认浏览器
sec web -p 9000         # 换端口
sec web -p 0            # 随机空闲端口
sec web --open=false    # 只启动服务，不打开浏览器（地址打印在终端）
```

启动后自动打开浏览器，终端另外打印一条一次性访问链接（在其他浏览器里首次打开用）。打开过的浏览器记住登录 30 天，之后直接访问收藏的 `http://127.0.0.1:8686/` 即可，重启 `sec web` 也不受影响。按 Ctrl+C 退出；退出后页面上的请求会失败，重新执行 `sec web` 后刷新页面即可。

## 实现

Desktop 的后端（HTTP JSON API、前端静态资源、鉴权）在 `desktop/app`，前端构建产物由 `desktop/ui` 包内嵌。Desktop 用系统 WebView 打开它，`sec web`（`cmd/web`）用浏览器打开它，两边是同一份代码，功能自然一致。

和 Desktop 的差别：

| | Desktop | sec web |
| --- | --- | --- |
| 窗口 | 系统 WebView | 默认浏览器 |
| 端口 | 每次随机 | 默认 8686，固定端口便于收藏 |
| 打开原文、Release 链接 | Go 绑定交给系统浏览器 | 浏览器新标签页 |
| 「打开下载目录」按钮 | 有 | 没有，页面显示保存的完整路径 |
| 检查更新 | 给出 Desktop 安装包 | 不给安装包，提示用 `sec upgrade` 升级后重新执行 `sec web` |

使用统计（默认开启，可在设置页或用 `sec config telemetry off` 关闭）与 Desktop 相同，事件的 `surface` 为 `web`；收到 Ctrl+C 等退出信号优雅停机后，最多等待 1.5 秒上报。详见 [telemetry.md](telemetry.md)。

后端用 `GET /api/v1/version` 的 `mode` 字段（`desktop` 或 `web`）告诉前端当前形态。

## 安全

本机的其他进程和其他账户（多用户 Linux）也能连上 `127.0.0.1` 的端口，所以访问首页本身拿不到任何凭据：

- **启动链接**：`sec web` 每次启动生成一次性凭据，启动链接形如 `http://127.0.0.1:8686/?launch=<凭据>`。凭据有效时服务端下发 token cookie，然后重定向去掉参数；凭据用一次就作废，即使留在浏览器历史里也不能再用。没有凭据也没有有效 cookie 时，首页、静态资源和接口都返回 403，只显示一段说明。
- **不经进程参数传递**：打开浏览器时，启动链接写进 `~/.sec/web/open.html`（0600）这个跳转页，浏览器打开的是这个文件，凭据不出现在 `xdg-open`、`open` 等子进程的命令行里，其他账户从进程列表读不到。终端打印的链接用另一个凭据，互不影响。Ubuntu 默认的 snap 版 Firefox、Chromium 不能读取 `~/.sec` 这类隐藏目录，打开启动页会失败，这时复制终端打印的链接到浏览器即可。
- **token**：存在 `~/.sec/web/token`（0600，目录 0700），跨重启不变，cookie 因此能保留 30 天（HttpOnly、SameSite=Strict）。删除这个文件即可让所有浏览器的登录失效，下次启动生成新的。Windows 上文件权限由用户目录的 ACL 保护。
- cookie 名是 `sec_token_<端口>`：浏览器的 cookie 不区分端口，带上端口后，同时运行的多个 `sec web` 或本机其他服务不会互相覆盖 token。
- cookie 不设 `Secure`：服务只在本机回环地址上提供 HTTP，设了浏览器就不再发送 cookie。
- 只监听 `127.0.0.1`，不能从其他机器访问；没有提供监听其他地址的选项，因为工作台能读写本机文件（下载目录、自选、AI 模型配置）。所有请求校验 `Host` 是 `127.0.0.1` 或 `localhost`，防止 DNS 重绑定；写入类接口另外校验同源。

Desktop 用同一套机制：窗口在进程内打开启动链接，token 每次启动随机生成，用会话 cookie。

## 构建

前端产物在编译时内嵌进 `sec`。GitHub Release 的 CLI 二进制在编译前先构建前端。自己编译时：

```shell
npm ci --prefix desktop/ui && npm run build --prefix desktop/ui
go build -o sec .
```

没有构建前端（例如 `go install`）的二进制只内嵌占位文件，`sec web` 会直接报错并说明怎样获取带界面的版本，不会起一个打不开的服务。内嵌前端让 CLI 二进制大约增加 3.6 MB。
