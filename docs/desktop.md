# sec Desktop 设计文档

## 背景与目标

CLI 版 `sec` 已基本完善。本文档记录桌面版（Desktop）的设计，目标是为 `sec` 提供图形化界面，用可视化的方式查询证券行情。实现参考 [Ollama Desktop](https://github.com/ollama/ollama/tree/main/app) 的架构。

## 调研结论：Ollama Desktop 架构

Ollama 桌面版**不是 Electron**，而是「纯 Go 外壳 + 系统 WebView + React 前端」：

| 层       | 实现                                                                                                                                                                |
| -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 桌面外壳 | Go 二进制，内嵌系统 WebView（macOS `WKWebView` / Windows `WebView2`），基于 vendored 的 `webview/webview_go`（CGO 胶水），构建标签 `//go:build windows \|\| darwin` |
| 后端     | 同一进程内起本地 HTTP server（`127.0.0.1`，生产随机端口 / dev 固定 `3001`），暴露 REST JSON API                                                                     |
| 前端     | React + TypeScript + Vite + Tailwind + TanStack，构建产物 `//go:embed` 打进二进制；dev 模式从 Vite dev server（5173）热加载                                         |
| 通信     | 前端 `fetch` 调本地 API；server 校验 cookie token 防止本机其他程序访问                                                                                              |
| 持久化   | SQLite（`mattn/go-sqlite3`）+ schema 迁移                                                                                                                           |
| 构建     | `go generate ./...` 内 `npm run build` 构建前端                                                                                                                     |

关键结论：**前端是纯静态文件，运行时不依赖 Node**；数据全部由 Go 的 provider 层抓取后经 JSON API 吐出。

## 技术选型

- **外壳**：Go + 系统 WebView。本实现直接依赖上游 `github.com/webview/webview_go` module（自包含、MIT、与 Ollama vendored 的 fork 同源、API 一致），不 vendor 源码。若后续 macOS 兼容性出问题，可改 vendor Ollama 维护的 fork。
- **后端**：本地 HTTP JSON API，直接复用 `provider/` 层（其函数已返回类型化 struct，天然可 JSON 序列化，无需复用 `cmd/` 里面向终端的 table 渲染）。
- **前端**：React + TypeScript + Vite；MVP 用手写 CSS，不引入 Tailwind，降低构建复杂度。
- **持久化**：工作台首版采用 JSON 原子替换，两端自选共用 `~/.sec/watchlist.json`，桌面偏好保存在 `~/.sec/desktop/workspace.json`；后续需要多组合与历史查询时再迁移 SQLite。
- **平台**：macOS（Apple Silicon）与 Windows（amd64）用 webview_go，提供安装包；Linux（amd64／arm64）用 Wails v3，在独立模块 `desktop/linux` 中构建，Release 提供 `.tar.gz`（见「Linux（Wails v3）」）。

## 财报导出与年度报告

个股「财报」页分为「财务报表」「图表分析」与「定期报告」。

「图表分析」用东方财富 F10 的完整财务报表（约 200 个科目，比数据中心的汇总表多出研发费用、银行收入构成等），可切换最近 10 个年度或 12 个单季（单季时利润表和现金流量表是该季度的值，资产负债表是季末值）：

- 利润构成桑基图：一般企业从营业总收入经毛利、营业利润、净利润流到归母净利润；银行、证券和保险从各项收入汇成营业收入再往下。利润为负或某一步支出超过收入时无法用流量表示，只显示瀑布图。
- 利润瀑布图和现金瀑布图：逐项展示从收入到归母净利润、从期初现金到期末现金的变化，亏损也能画。
- 趋势：收入与利润、利润率、费用率（金融企业为成本收入比）、资产负债率、资产构成（一般企业和银行）、三类现金流、经营现金流 ÷ 净利润，附数据表。

每一步都和报表里的合计科目对齐：没有单列或占收入不到 0.5% 的科目合成“其他”，营业外收支、所得税和少数股东损益再小也单列。公司类型按东方财富行业判断。保险公司的保险服务费用等主要支出上游没有拆分，合在“其他营业支出”里。F10 接口短时间请求过多会断开连接，后端限制并发并重试一次，任一张报表失败都整体报错。

「利润构成」「从收入到归母净利润」「现金变动」和「趋势」区块的标题栏有「下载」「分享」按钮（A 股和美股都有）。前端在屏幕外按固定宽度重新渲染图表（单期图 1040px，趋势总览每张子图 600px 两列排列），把计算后的样式写进 SVG，再用 Canvas 按 @2x 合成 PNG 图卡：页眉是证券简称、代码、图表标题和报告期，页脚是 SEC 标识、`github.com/alwqx/sec`、数据来源和免责声明；颜色取当前主题，不随窗口宽度和悬停状态变化。下载由 `POST /api/v1/financials/charts/download` 保存到下载目录，文件名由后端按代码、图表和报告期生成，如 `SH600519_利润构成_2025.png`、`AAPL_趋势总览_2017-2026.png`。分享先弹出预览，可编辑按规则生成的文案（按 X 的规则中文计 2、英文计 1，上限 280）；点击「复制图片并打开 X 发帖」时把图片写入剪贴板，并在系统浏览器打开预填文案的 `x.com/intent/post`（Desktop 经 `secOpenShare` 绑定，只接受这个地址和 `text`、`hashtags` 参数），在发帖框粘贴图片即可。当前环境不能写图片剪贴板时，图片改存到下载目录（Desktop 同时打开下载目录），拖入发帖框即可。

财务报表可按当前报表类型和报告期重新查询，导出 CSV 或 JSON，最多 50 期，保留全部原始字段和数值单位（不按页面的亿元缩放）。CSV 使用 UTF-8 BOM，JSON 包含证券信息、报告日期及原始字段。

定期报告支持年报、半年报、一季报和三季报，按报告年度查询，例如 2025 年度报告通常在 2026 年披露；年报支持 1990 年至上一年度、其余类型支持至本年度的起止年份筛选、分页查询及 PDF 原文下载；起止相同可查单年度。支持单份下载、本页全选与多选顺序下载，展示当前文件、总份数、成功／失败数量与失败原因。翻页清空选择，下载期间禁止翻页和刷新；重新查询或离开栏目取消未完成任务，已保存文件保留，排除摘要、英文、更正与修订版本。文件保存至设置中配置的下载目录（默认 `~/Downloads`，支持绝对路径或 `~/` 开头），成功后显示完整路径，可打开下载目录。同名文件自动追加编号，下载失败或取消清理临时文件。PDF 仅允许巨潮资讯 HTTPS 原文地址，最大 128 MB。

## 架构

```
┌───────────────────────────────────┐
│         桌面进程 (Go)              │
│  ┌──────────────────────────────┐ │
│  │  WebView（系统，WKWebView）    │ │ ← 加载 http://127.0.0.1:<port>/
│  │  React SPA                   │ │
│  └──────────────┬───────────────┘ │
│                 │ fetch /api/*     │
│  ┌──────────────▼───────────────┐ │
│  │  本地 HTTP Server             │ │ ← token cookie 鉴权
│  │   GET /api/v1/search          │ │
│  │   GET /api/v1/quote           │ │
│  │   GET /  （SPA 静态资源）      │ │
│  └──────────────┬───────────────┘ │
│                 │                 │
│  ┌──────────────▼───────────────┐ │
│  │  provider/（复用）            │ │ ← sina.Search / sina.QuerySecQuote
│  └──────────────────────────────┘ │
└───────────────────────────────────┘
```

## 目录结构

```
desktop/
  doc.go          # package main 文档；无构建标签
  main.go         # 入口：监听端口 → app.New 启动 server → 创建 WebView → Run（windows||darwin）
  main_other.go   # 非 Windows/macOS 占位入口，保证 Linux CI 下 go test ./... 覆盖 desktop 包
  linux/          # Linux 入口，独立 Go 模块（Wails v3），见「Linux（Wails v3）」
  platform_windows.go / platform_darwin.go  # 启动前检查 WebView 运行时（Windows 检查 WebView2，macOS 直接通过）
  webview2.go     # WebView2 运行时版本判断（无构建标签，Linux CI 可测）
  build-windows.sh  # 生成 Windows 图标、版本信息与清单资源并编译 sec-desktop.exe
  winres/winres.json  # Windows 资源定义（go-winres）
  app/            # 工作台后端（package app，无构建标签）：HTTP API + SPA 静态服务 + token 鉴权 + CORS，Desktop 与 sec web 共用
    app.go        # 对外入口：New、Handler、OpenDisclosure 等
    server.go     # 路由、Host 校验、鉴权
    *_test.go     # API handler 单测，gock mock 上游
  ui/             # React 前端源码（Vite）
    embed.go      # package ui：//go:embed dist，Desktop 与 sec web 共用
    dist/         # 构建产物（index.html、assets/ gitignore；placeholder.txt 占位入库，保证 go:embed 始终成功）
```

桌面版是独立二进制：`go build ./desktop`。CLI 的 `sec web` 用同一个 `desktop/app` 在浏览器中提供工作台，见 [sec web](web.md)。

## API 设计

| 方法 | 路径                          | 说明                                                                      |
| ---- | ----------------------------- | ------------------------------------------------------------------------- |
| GET  | `/api/v1/search?key=<关键字>` | 搜索证券，返回 `{"results":[{name,code,ex_code,security_type,exchange}]}`（`security_type` 为 `stock`、`fund` 或 `index`） |
| GET  | `/api/v1/quote?code=<exCode>` | 查询单只证券行情，返回 `SecurityQuote`；基金净值没有成交，`volume`、`turnover` 为 `null` |

错误统一返回 `{"error": "<msg>"}` + 对应状态码。

## 鉴权

- 启动时用 `crypto/rand` 生成随机 token 和一次性启动凭据，WebView 在进程内打开 `/?launch=<凭据>`；凭据有效时 server 通过 `Set-Cookie: sec_token_<端口>=...; HttpOnly; SameSite=Strict` 下发 token 并重定向去掉参数，凭据随即作废。没有凭据也没有有效 cookie 时首页和静态资源返回 403，本机其他程序访问端口拿不到 token。cookie 名带端口：浏览器的 cookie 不区分端口，同时运行的多个 `sec web` 或本机其他服务不会互相覆盖。`sec web` 的做法相同，见 [sec web](web.md#安全)。
- `/api/*` 校验 cookie 与 token 一致，否则返回 403，防止本机其他程序（如网页）跨站调用。
- 左侧菜单的隐藏状态用 `PUT /api/v1/workspace/sidebar` 单独保存，后端读改写，开着多个标签页时不会用旧副本覆盖其他设置。
- 所有请求校验 `Host` 必须是 `127.0.0.1` 或 `localhost`，否则返回 403，页面也不下发 cookie，防止 DNS 重绑定。dev 模式也校验。
- 页面内容渲染出错时只影响所在区域，显示提示和重试按钮，侧栏和其他页面不受影响；侧栏等应用外壳出错时显示整个应用的提示和重试按钮。
- dev 模式跳过鉴权并打开 CORS，便于前端连 Vite dev server。

## 研究工作台

### 布局与视觉规范

Web（`sec web`）与 Desktop 的统一视觉、色板 Token、排版与组件规范见 [SEC 设计准则 v1.0（Quiet Terminal）](design-system.md)，所有新页面与组件改造均以该文档为准。

SEC 品牌（方案 A 纯矢量 Logo `28×28` + `SEC` 字标）及侧栏收起/展开按钮位于 `208px` 宽的全高侧栏顶部（`56px` 品牌区），点击收起后保留 `60px` 图标栏（悬浮或键盘聚焦图标时通过自绘浮层提示功能名称），左侧导航按业务心智固定分为 **3 组 + 底部固定**：**核心研究**（自选、研究、AI 问答，自选展示数量角标）、**披露与发行**（IPO、公告中心）、**宏观与大类资产**（宏观、汇率、贵金属、大宗商品），以及底部独立分割线固定的**设置**；激活项采用柔和底面 + 左侧 `3px` 研蓝指示条 + 图标高亮。右侧 `56px` 紧凑页头左侧展示页面图标、标题及研究页证券面包屑，右侧保留 `PageActions` 槽位与精简上下文跳转操作，内容区独立滚动。宏观、汇率、IPO、贵金属、大宗商品与美债的刷新操作通过 `PageActions` 显示在统一页头，状态仍由各业务组件管理。保留系统标题栏，不绘制模拟窗口按钮。

研究页采用无缝分栏设计（取消外层多余留白与双重嵌套卡片边框）：左侧 `256px` 证券浏览器使用 `--bg-sidebar` + 右侧 `1px` 分割线衔接右侧研究画布，列表项紧凑展示名称/代码/市场与右对齐价格/涨跌幅，选中项带左侧 `3px` 研蓝竖条。个股头部展示名称、等宽代码徽章与市场标签，右侧整合「向 AI 提问此股」（一键切至 AI 问答并带入当前证券）与自选星标按钮。行情栏采用横向行情主带（左 `36px` 主价与涨跌胶囊 + 右 `4×2` 指标网格）、5 格公司估值指标条与 K 线卡片（分段周期/快捷区间、复权选择、均线图例开关、柔和底面 OHLC 读数条、虚线网格与最新价标签）；质量与估值行业对比表内置分位进度条；自选页组合看透盈余采用双栏币种摘要桶与 5 列核心 KPI 网格，表格严格执行文本左对齐与数值右对齐 + `tabular-nums`。AI 问答展示证券上下文问题卡片、确定性工具调用步骤区、绿色数字核对通过提示条与吸底输入区。窗口宽度不超过 1000px 时研究页改为上下排列，不超过 680px 时侧栏切换为紧凑横排可滚动导航（激活指示条自动切至底部）；切换页面回到内容顶部。财报长表格限制局部滚动高度，固定表头与第一列，保留横向查看。

深色采用「墨曜 Obsidian」（默认），浅色采用「宣纸 Alabaster」，均通过完整 CSS Design Tokens 一一映射；主品牌色「研蓝 Cobalt」仅用于交互焦点、选中态与主操作，红涨绿跌仅用于行情与 K 线方向，告警（`--warning`）、错误（`--danger`）与自选星标（`--star`）各自独立，不再混用。建立 4 级按钮体系（Primary / Secondary / Ghost / Watch 与 IconButton），次要按钮悬停采用中性 `--bg-hover` 而非浅蓝染色；统一微控件/涨跌胶囊 `6px`、按钮与输入框 `8px`、卡片与表格容器 `12px`、标签胶囊 `999px` 圆角及 `4px` 网格间距，数值采用 `tabular-nums` 与等宽代码字体栈。保留已有深色／浅色／跟随系统偏好；全局规范滚动条、`:focus-visible` 焦点环与 `prefers-reduced-motion: reduce`。

公告范围、类别和标题查询放在同一内容面板；贵金属、美债按最新摘要、历史查询、图表和明细排列。设置按行情与外观、下载及关于与更新分组。

### 页面与导航

- 「研究」证券列表上方提供证券搜索，支持名称、代码与拼音；搜索保留当前研究证券，查询结果显示在列表中，其他页面不显示证券搜索框。
- 导航图标使用 `lucide-react` 静态导入的 SVG：自选 Star、研究 ChartCandlestick、模拟投资 PiggyBank、AI 问答 MessageSquareText、IPO FilePlusCorner、公告中心 Newspaper、宏观 Landmark、汇率 ArrowLeftRight、贵金属 Coins、大宗商品 Factory、设置 Settings。统一 18px（窄屏 16px）、1.75px 描边，使用 currentColor 跟随主题和选中状态（选中态切换至 `--accent`）；保留文字标签，装饰图标不进入无障碍名称。
- 左侧全局导航：按「核心研究（自选、研究、模拟投资、AI 问答）」「披露与发行（IPO、公告中心）」「宏观与大类资产（宏观、汇率、贵金属、大宗商品）」3 组排列，底部固定「设置」；「自选」在读取完成且存在自选时展示数量角标。侧栏顶部 `SEC` 右侧的按钮（PanelLeftClose / PanelLeftOpen 图标）可将左侧导航在 `208px` 完整模式与 `60px` 图标栏模式之间切换：收起后不再整栏隐藏，而是保留全部页面图标（组间以细分割线区分，顶部居中保留展开按钮），鼠标悬停或键盘聚焦各图标或切换按钮时通过自绘提示立即展示功能名称（自选图标同步附带自选数量）或“点击隐藏菜单”/“点击展开菜单”（不用 `title`，系统 WebView 不一定显示原生提示）。状态仍存在工作区设置（`workspace.json` 的 `sidebar_hidden`，旧文件没有这一项时按展开处理），点击时立即切换、在后台保存，下次打开保持；不用 `localStorage`，因为 Desktop 每次启动监听的端口不同，浏览器存储按端口隔离。设置页保存时保留当前的菜单状态。窄窗口（≤680px）的横排导航收起时同样切换为紧凑图标条，并在按钮下方展示悬浮提示。
- 模拟投资：和 `sec simulate` 相同的持有模拟（口径见 [simulate.md](simulate.md)），目前只支持沪深 A 股个股。表单填代码（`SH600036` 或六位数字，从研究页进入时预填当前 A 股）、买入日、股数和／或投入现金、可选成交价与成交时点（收盘／开盘）、结束日（留空为最新交易日）、分红再投入、税制（税前、A 股差别化红利税、固定税率 %），费率（佣金、最低佣金、印花税、滑点，单位 %）折叠在「费率」里。结果依次是汇总卡片（总投入、期末资产、总收益、年化、最大回撤、累计分红、期初→期末股数、等比复权对照）、收益拆分表、总资产面积图（叠加累计分红线和等比复权对照线，悬停或方向键看每日资产、持股、现金和收盘）、年度明细和事件流水；数据核对提示（如疑似配股的除权）单独用警示条列出。本地能判断的参数错误不发请求；后端 400 直接显示原因，上游失败（502）可以重新模拟。
- 自选：打开 Desktop 时的默认页面，整页显示全部自选证券的行情表（最新、涨跌、开高低收、昨收、成交额、行情时间），勾选后可只看选中的几只，「刷新自选」重新读取共享列表和行情；点证券名到研究页打开这只，研究页左侧切回「我的自选」。没有自选时提示到研究页搜索。
- 研究：左侧切换「我的自选 / 搜索结果」，自选列表显示最新价和涨跌幅，用来在证券之间切换；右侧围绕选中证券展示「概览 / 行情 / 财报 / 分红 / 公告 / 技术分析 / 估值」，默认打开「概览」，从 IPO 进入时也打开「概览」。行情刷新失败时保留上一次结果并在自选页和列表中提示；单只证券不可用时标记该行，不影响其他证券。上一次请求未返回时跳过这一轮刷新。切换全局页面保留当前证券与个股栏目。
- 行情：实时行情、可选择日期范围与复权方式的日 K 线蜡烛图（开高低收）、成交量副图与所选交易日的成交额。「行情」栏目按偏好轮询行情，自选页和研究页的自选列表可见时也按同一间隔轮询，其他页面不轮询；历史走势默认近 3 个月、不复权，支持近 1／3／6 个月、近 1 年及自定义日期（1990 年至上海今日，单次最多 5 年），支持不复权／等比前复权／前复权／后复权（等比前复权见[复权口径](adjust.md)，港股 ETF、港股指数等没有复权因子时返回 404 并提示切换，不显示重新加载按钮）；查询后显示已生效条件，复权不改变实时行情报价。K 线可叠加 MA5／10／20／60 和 BOLL(20,2)：指标由后端按所选复权方式计算（共用 `indicator` 包），并多取查询起点之前的数据，所以区间第一天也有完整窗口；上市时间不足的日期为空值，线段断开。指标随行情一次取回，切换时不重新请求。历史走势进入「行情」或提交条件时加载。切换证券与页面取消旧请求。
- 基金：新浪搜索返回的基金代码是 `OF` 加 6 位，行情规则见[行情文档](quote.md#基金)。场内 ETF、LOF 显示交易所行情；场外基金在「行情」里显示单位净值、上一日净值和净值日期，自选页和证券列表的净值保留 4 位小数、场内基金 3 位，时间列显示「净值」；货币基金没有净值，显示「行情不可用」。基金的历史走势暂不支持，「行情」里不显示走势图。
- 估值：沪深北 A 股和美股，展示 PE、PB、PS 的历史走势和分位（A 股 2018 年以来，美股最近 10 年，美股由 SEC XBRL 和不复权日线计算、没有同行业对比）、同行业对比、股息率和分红、PEG、ROE、格雷厄姆数、规则汇总和可调参数的 DCF，口径见[估值文档](valuation.md#七sec-valuation-口径)，计算在 `valuation` 包，CLI 与 Desktop 共用。
- 历史行情备用数据：东方财富日线请求失败时，沪深不复权行情（走势图和技术分析）改用新浪日线，页面会提示，成交额显示“—”。新浪只有最近 1023 根不复权 K 线（日线约 4 年），覆盖不了请求区间时提示缩短区间；预热数据尽力而为，区间开头的指标可能受影响；美股不复权日线改用新浪美股日线（从上市起全部历史，不复权，拆股当天价格会跳变，只有日线）；复权和港股行情没有备用来源。新浪搜索把美股都标成纳斯达克，东方财富按纳斯达克（105）查不到时依次改用纽交所（106）和 NYSE American（107）。
- K 线周期：走势图和技术分析都可以切换日线、周线、月线，单次最长分别是 5、20、40 年。周线和月线的日期是该周期最后一个交易日，当前周期还没结束时是未走完的数据。
- 技术分析：沪深证券、港股与美股，可选双均线、MACD、RSI、布林带，参数可调，默认近 1 年、前复权（避免除权缺口产生假信号），可选等比前复权、不复权、后复权（`sec strategy` 默认使用不复权价格，加 `--backtest` 时使用等比前复权）。图上标出买卖信号，下方列出信号明细。算法和信号规则在 `indicator` 包，CLI 与 Desktop 共用。后端多取查询起点之前的数据做预热（至少一年，长周期按周期放大），预热数据和预热期的信号不返回；新上市证券没有足够历史时，EMA 和 RSI 的值仍受起点影响。信号由规则机械生成，信号表未计入成本，不构成投资建议。
- 回测：沪深 A 股选日线和等比前复权、前复权或后复权时，在信号下方按信号回测，规则和 `sec strategy --backtest` 相同（共用 `backtest` 包，预热长度也和 CLI 一致）；CLI 用等比前复权，Desktop 选等比前复权时价格一致，选前复权或后复权时除权较多的股票结果会有差异。可调初始资金、佣金、最低佣金、印花税和滑点，显示策略和买入持有的总收益、年化收益、最大回撤、期末资产，资产曲线（底部标出持仓区间）、成交明细和没有成交的信号。港股、美股、指数和基金、周线月线、不复权时说明不能回测的原因；复权价格出现非正数时也会说明；回测参数有误时只在回测区块提示，指标和信号照常显示。
- 概览、财报、分红、个股公告：沪深北 A 股都支持；美股的概览、财报、分红和公告见下方「美股」；港股的概览见下方「港股概览」；港股个股公告来自巨潮资讯，支持标题搜索、原文和 AI 摘要，没有公告类别和增减持筛选，人民币柜台（如 HK80700）和 ETF 不在巨潮港股列表里，提示没有公告信息；港股分红见下方「港股分红」；港股财报见下方「港股财报」；财报支持资产负债表、利润表、现金流量表与报告期筛选，金额单位亿元，并有桑基图、瀑布图和趋势图。历史走势图和技术分析支持沪深证券、港股和美股（美股价格单位美元，回测只支持 A 股个股）；美股的公告标签页是 SEC 申报，估值栏目含股息率，分红栏目是 SEC XBRL 年报的按财年分红表。
- IPO：分为「新股上市」「发行公告日期」与「招股说明书」三个栏目。「发行公告日期」按公告日期列出巨潮的 IPO 相关公告，可按公告日期起止筛选（可只填一边）并进入个股研究；公告日期不是申购日或上市日，不能当作申购日历。「新股上市」用表格展示东方财富上市信息，支持上市日期起止筛选（可只填一边、包含边界）、重置、筛选后分页和进入个股研究；查询或重置回到第一页，刷新与翻页使用已提交条件。有日期条件时排除日期待定记录，先过滤完整源列表再分页，计数为筛选后总数；无条件时保留原源分页及日期待定记录。CLI 与 Desktop 共用 `eastmoney.ListIPOFiltered`，不完整源响应返回错误，避免显示不完整的筛选结果；合并原有上市排期与新股列表，避免同一数据重复展示。「招股说明书」栏目，支持六位沪深北证券代码（可带 SH/SZ/BJ 前缀）、可选公告起止日期及分页；新股列表可点击「招股书」带入代码。复用 CLI 的首次公开发行及上市分类，包含招股说明书、招股意向书和发行公告，仅展示有效 PDF。招股说明书、招股意向书全文（`askable`，摘要、附录、提示性公告不算）的行有 AI 问答框，和 `sec ipo ask` 一致，见 [AI 文档](ai.md#已实现招股书问答)。支持原文查看、本页全选、单份／多选顺序下载，显示进度和各文件失败信息；取消保留已完成文件，重新查询或离开栏目取消未完成请求。下载复用设置目录、同名编号、临时文件清理及巨潮 HTTPS PDF 校验（每份最大 128 MB）。
- 公告中心：巨潮资讯最新披露 / 当前 A 股证券，可按标题关键字与公告类别（全部／年报／中报／一季报／三季报，选中证券时另有增减持公告）组合查询并分页，切换类别回到第一页并保留已提交关键字；同样适用于个股公告栏目。仅展示有效公告；标题按纯文本呈现，原文链接只允许巨潮资讯域名。A 股年度报告全文行自动标记 `annual_year`，将整篇公告「摘要」替换为「管理层讨论摘要」（只摘要提取出的管理层讨论与分析章节，附 PDF 物理页码与数字核对）并增加无需 AI 的「经营计划对照」（确定性比对上一年年报经营计划与当年财报实际结果），详见 [A 股年报摘要与经营计划对照](annual-report.md)。桌面通过 Go 绑定在系统浏览器打开原文；开发浏览器直接打开新标签，并提供复制链接。
- 设置：行情刷新间隔 5/15/30/60 秒，深色、浅色和跟随系统外观。「AI 模型」管理和 CLI 共用的模型配置：新增、编辑、删除、设为默认、启用和关闭，显示厂商、模型、地址、思考设置、Key 来源和末 4 位；表单可以关闭思考（支持的厂商见 [AI/LLM 接入设计](ai.md)）；保存和清除加密的 Key（只提交不返回）；启用前说明哪些数据会发给外部厂商，见 [AI/LLM 接入设计](ai.md)。窄窗口将导航横排、证券列表与详情上下排列；个股栏目支持方向键、Home、End 切换。

### 贵金属

「贵金属」复用 CLI `metal` 的 `provider/metal`，提供上海黄金交易所 Au99.99 黄金和 Ag99.99 白银，页面顶部切换品种，默认 Au99.99。最新摘要展示截至上海时区今日的最近可用日行情，包含交易日期、收盘、开盘、最高、最低、昨收、涨跌额与涨跌幅，单位随品种（黄金元/克，白银元/千克）；它是日行情而非盘中报价，休市时保留最近交易日。

上海黄金交易所的访问频率限制很低，短时间内请求十几次就会被拦截约 10 分钟。Desktop 后端把每个品种的全量日行情缓存 10 分钟，切换品种、修改区间都复用缓存；点「刷新行情」时绕过缓存重新请求。被拦截时提示"访问过于频繁，请稍后再试"。

历史区间默认从上海时区今日向前 30 天，提供近 1 个月 / 3 个月 / 1 年快捷区间与自定义起止日期；以日 K 线蜡烛图和最新在前的明细表呈现；蜡烛实体表示开盘至收盘、影线表示最高至最低，按收盘相对开盘红涨绿跌、平盘灰色，支持悬停/点击查看开高低收与方向键选择交易日，长区间横向滚动且左侧价格轴保持固定可见，明细每页 30 条。单次接口请求复用上游全量日行情，同时返回最新记录与过滤后的历史，避免为最新、历史重复抓取。修改历史范围不会把顶部最新行情替换成区间末日，首个历史交易日的昨收也保留区间外基准。

页面提供手动刷新、请求取消、失败重试、日期错误提示与空数据状态；不按股票行情间隔轮询。没有有效昨收时，昨收、涨跌额和涨跌幅返回 `null` 并显示「—」，不将缺失值解释为零涨跌。黄金与个股历史共用 `CandlestickChart`，均支持固定价格轴、悬停/点击与键盘选择，以及长区间横向滚动；证券历史保持不复权，沪深证券价格及成交额单位为元、港股为港元；成交量按 provider 归一化结果以股/份显示（沪深已从手转换，不再重复乘 100），成交量副图与价格图共享横轴、固定纵轴和交易日选择。黄金数据源不提供量额，因此黄金页只绘制价格 K 线。

### 大宗商品

「大宗商品」复用 CLI `commodity` 的新浪期货与现货数据（`provider/sina/futures.go`）。上方表格列出 11 个品种的最新行情：国内主力连续合约原油、铜、铁矿石、螺纹钢、豆粕、沪金，国际 WTI 原油、布伦特原油、COMEX 铜、COMEX 黄金以及伦敦现货金，包含最新价、涨跌（期货相对昨日结算价，伦敦现货金为现货、相对昨日收盘价）、开盘、最高、最低、昨结算（现货为昨收）、单位和行情时间，红涨绿跌；点「刷新行情」重新请求。个别品种没有行情时照常显示其余品种，并在表格下方列出未取到的品种。点击品种名在下方查看它的日 K 线和日行情明细，默认原油、近 3 个月，提供近 3 个月 / 1 年 / 3 年快捷区间和自定义日期，明细每页 30 条；国内品种显示结算价，涨跌相对前一日结算价，前一日没有结算价时相对收盘价并标 *；国际品种的日行情没有结算价，涨跌相对前一日收盘价，外盘期货和上方表格略有差别。页面说明主力连续合约换月时价格会跳空。后端把每个品种的全部日行情缓存 10 分钟（WTI 从 1996 年起），切换品种和区间时不重复下载。

### 美股公司与财报

美股（代码以 `$` 开头）的「概览」标签页复用 `usstock` 包：上方是新浪行情和估值（价格、涨跌幅、市盈率和每股收益 TTM、总市值、总股本、52 周区间），下方是 SEC EDGAR 公司资料（名称、CIK、交易所、行业和 SIC、注册地、申报人类别、财年截止日、地址、电话、曾用名）；任一部分失败时照常显示另一部分并说明原因。

「财报」标签页分「财务报表」和「图表分析」。财务报表复用 CLI `financials` 的 SEC XBRL 整理（`provider/edgar/facts.go`），可切换利润表、资产负债表、现金流量表和年度、季度，报告期为列、从新到旧（年度最多 10 期，季度最多 12 期），金额单位亿元（公司的列报币种，非美元时在数据来源后注明），负数标绿，推算值标 `*` 并有说明。XBRL 数据按公司缓存 10 分钟，最多保留 20 家公司，写入时清理过期条目并淘汰最早写入的公司；缓存命中时切换报表和年度、季度无需重新下载。首次年报之前也可读取已披露的 10-Q 季报；按国际会计准则（IFRS）申报或已从 US GAAP 切换为 IFRS 的公司用 IFRS 科目显示年度报表，数据来源后注明 IFRS；这些公司只提交 20-F 年报，切换到季度时给出说明。图表分析和 A 股共用前端组件，数据由 `financials.FromSEC` 用同一份 XBRL 数据整理成和 A 股相同的格式（`source` 为 `sec`，`currency_name` 是列报币种）：利润构成桑基图和瀑布图按营业收入 →（营业成本）毛利 →（研发、销售及管理费用）营业利润 → 税前利润 →（所得税）归母净利润拆解，没有的合计跳过；有净利息收入、没有营业成本和毛利的公司按银行处理，营业收入先拆成净利息收入和非利息收入，再扣信用损失准备和营业费用到税前利润。SEC 数据只有归母净利润，税后到归母净利润之间的少数股东损益、终止经营等合为一项。现金瀑布图从上期末资产负债表的现金经三类现金流到本期末现金，受限现金、汇率变动等差额合为一项；资产构成拆成现金及等价物、其他流动资产和非流动资产（银行只拆出现金）。趋势图有收入与归母净利润、毛利率和净利率、销售及管理费用率和研发费用率、资产负债率（没有负债合计时用总资产减股东权益）、资产构成、三类现金流和经营现金流 ÷ 归母净利润；年度最近 10 个财年、单季最近 12 个季度，按财年标注（比如 FY2026Q1）。

- 质量：沪深北 A 股和美国本土美股近 10 年的 ROE 与杠杆、利润率、现金含量、资本支出、有息负债、1 元留存检验、股本变化与回购和行业内质量分位，接口 `GET /api/v1/quality`，口径见[质量面板](quality.md)，计算在 `quality` 包，CLI 与 Desktop 共用；港股显示暂不支持。

美股的「估值」栏目见[估值文档](valuation.md#美股)，股息率在估值栏目里。

「分红」标签页和 CLI `sec info -d` 相同，复用 `usstock.LoadDividends`（XBRL 数据和财报、估值栏目共用缓存）：按财年从新到旧列出每股宣告股息和同比、支付股息、归母净利润、分红率和回购，金额单位亿元（公司的列报币种），口径和拆股调整见[命令文档](commands.md)。SEC 数据没有除权除息日、登记日和派息日；从不分红也不回购的公司显示"可能不分红"；新浪日线读不到时注明每股股息没有按拆股调整。

### 港股概览

港股（代码 `HK` 加 5 位数字）的「概览」标签页调用 `GET /api/v1/hk/company?code=HK00700`，复用 CLI `info` 的 `hkstock.Load`：上方是价格、市盈率 TTM、市净率、总市值和流通市值（按交易币种标注，人民币柜台如 HK80700 是人民币），下方是证券简称、所属行业、上市日期、发行价、网址、办公和注册地址、主营业务，最后是公司简介。

公司资料、市盈率和市净率来自东方财富（港股 F10 和行情，已把人民币等报表货币换算成港元），价格和市值来自新浪行情。代码不存在时返回 404，新浪行情失败时返回 502；东方财富的公司资料、发行价和估值分别报告，一项失败或没有数据时照常返回其他内容，`notes` 说明是「获取失败，请稍后重试」还是「东方财富没有这只证券的…」，显示在页面上。新浪类型不是 `EQTY` 的交易所买卖基金、房地产投资信托、权证（如盈富基金、领展房产基金）不是公司，只显示价格并说明原因；前端只对 `security_type` 为 `stock` 的港股代码显示这个栏目。


### 港股财报

港股的「财报」标签页调用 `GET /api/v1/hk/financials?code=HK00700&statement=income&period=annual`，和 CLI 的 `sec financials HK00700` 相同，来自东方财富港股 F10 的原币报表（`eastmoney.GetHKFinancials`）。上方写明公司类型、列报币种、会计准则和财年截止日；可切换利润表、资产负债表、现金流量表和「年报」（最多 10 期）、「全部报告期」（最多 12 期），报告期为列、从新到旧，按财年标注（如 FY2027 中报），金额单位亿（列报币种），负数标绿。利润表和现金流量表最前面一列是 TTM，计算方式写在说明里，缺上年同期时退回最近年报并注明；TTM 就是表里的一期年报时不重复列出。现金流量表按利润表反推的期末汇率从人民币换回原币，反推不出来的期列名标（人民币）。没有图表分析。

### 港股分红

港股的「分红」标签页调用 `GET /api/v1/hk/dividends?code=HK00700`，和 CLI 的 `sec info HK00700 -d` 相同，来自东方财富港股 F10 的分红派息（`eastmoney.GetHKDividends`），按公告日期从新到旧列出已宣派的分配：公告日期、所属财年（非 12 月财年按财年结束的年份）、类型（年度、中期、季度、特别分配）、每股派息（公司宣派的币种，可选以股代息时注明）、折合港币、除净日和派息日。未派发的期间不列出。每股金额由方案文字解析；东方财富按汇率折算的港币金额标 ≈；早年部分外币派息没有港币金额，显示「—」；实物分派（如腾讯分派美团股份）、送股、红利认股权证等非现金分配没有金额，显示方案原文。没有记录（如港股 ETF）时显示空状态。
### 基金概览

基金（`security_type` 为 `fund`、代码 `OF` 加 6 位）的「概览」标签页调用 `GET /api/v1/fund/overview?code=OF005827`，复用 CLI `info` 的 `fund.Load`：上方是单位净值、累计净值、日涨幅、净值日期和净资产（货币基金是万份收益和七日年化），中间是近 1 周到成立来的阶段收益率，下方是全称、类型、风险等级、管理人、托管人、基金经理、成立日期、费率、业绩比较基准和跟踪标的，最后是投资目标。没有这只基金时返回 404，两个数据源都失败时 502，一个失败时照常返回并在页面说明，见[基础信息文档](basic.md#基金)。

### 美股 SEC 申报

美股（代码以 `$` 开头）的「公告」标签页显示 SEC EDGAR 官方申报，复用 CLI `filings` 的 `provider/edgar`：公司名称、CIK、交易所、行业和财年截止日，按「主要申报 / 年报和季报 / 重大事项 / 内部人交易 / 全部」筛选，每页 20 条，显示申报日、类型、报告期和中文说明（8-K 附事项），可在系统浏览器打开原文或复制链接；打开原文只允许 `https://www.sec.gov/Archives/edgar/data/` 下的申报文件，路径须已规范化、不含 `..`。按公司和类别缓存 5 分钟，翻页不重新下载；按类型筛选时最多再读 10 页历史申报凑够 100 条，还不够时用 EDGAR 全文检索按类型补全，全文检索最多 20 页，凑够所需条数即停止；达到上限仍不足或检索失败（包括超时）时保留已有结果，页面提示结果可能不全。共享配置无效时用默认邮箱，不影响工作台。美股的按财年分红见上方「美股公司与财报」，股息率见估值栏目。访问 SEC 使用设置 → 数据源中的联系邮箱。

### 公司核心指标

「行情」与「概览」栏目均展示行业、市盈率 PE（TTM）、市净率 PB、总市值和流通市值。目前沿用「概览」栏目的沪深北 A 股个股范围；指数、基金、港股和美股不请求该指标接口。

`GET /api/v1/metrics?code=SH600036` 只请求新浪行情与扩展行情，不依赖公司资料 HTML。通过 `provider/sina.QueryCoreMetrics` 加载，与 CLI `info` 共用计算函数：PB = 当前价 / 每股净资产，PE（TTM）沿用 CLI 的股本及利润字段口径，A 股总/流通市值 = 当前价 × 总/流通股本 × 10000。返回行业、倍数、市值（人民币元）及行情快照日期/时间；界面将市值格式化为万元、亿元、万亿元。亏损或缺少利润数据时 PE 显示「—」，无法计算、零占位及非有限数值也显示「—」，不误报为 0 倍或 0 元；可计算的负 PB 保留。

「行情」中核心指标每次请求完成后等待 60 秒刷新，可手动刷新；「概览」按进入时加载并提供手动刷新。核心指标、公司资料和实时行情分别加载、分别重试，一项失败不会阻塞其他内容。自动刷新失败保留并标明上次成功快照；切换证券或页面时取消请求。指标快照时间与实时行情刷新周期分别标注。

### 宏观

「宏观」覆盖 `sec macro` 的全部 67 个指标。页面先切换中国／美国，再按 11 个主题分类选择指标；指标清单在 `macroservice/catalog.go`，`--help` 分组和页面菜单共用，测试保证它与实际命令一致。

Desktop 不为每个指标单独取数：`macroservice.Export` 返回与命令 `--standard-json` 相同的统一格式，所有指标共用缓存、校验和统一格式。全部指标以及目录、对比、跨资产与 AI 数据源都直接调用服务层（`macroservice`），CLI 命令（`cmd/macro`）只负责解析参数和渲染，`desktop/app` 不再依赖 `cmd/macro`。`region`、`command`、选项取值和日期格式必须符合清单，否则返回 400，不会把任意参数传给服务层。覆盖范围（如早于指标起点、晚于最新可查询期）等参数错误同样返回 400；上游失败返回 502。错误信息直接显示给用户。缓存写入都是临时文件加重命名，并发查询不会写坏文件。

```text
GET /api/v1/macro/catalog
GET /api/v1/macro/data?region=cn&command=cpi&begin=202601&end=202609
```

`begin`、`end` 使用命令的格式（YYYYMM、YYYYQ1、YYYYMMDD），留空时使用命令的默认窗口。`refresh=true` 重新采集，没有缓存的命令忽略。响应是统一导出格式，去掉了体积较大的 `original`。

序列数量差别很大（`cn trade` 有 36 条，`us debt` 有 75 条，选项可能再改变序列），所以页面不做透视表，而是：

- 序列列表显示最新值、单位、所属期及官方／计算口径，超过 8 条时可筛选。查询窗口内没有观测的序列不列出。
- 选中序列后显示走势和逐期明细。缺失值显示 `—` 和原因（如“官方未公布”“1月免报”），不补值；图表保留断点。重新查询时保留选中序列和筛选文字。
- 事件型指标（国债拍卖、存款准备金率，以及同一日期有多条记录的序列）只显示明细和事件范围或 CUSIP，不绘制走势，同一最新日期有多条记录时最新值显示“多个事件”。
- 月份用文本框输入（WKWebView 不支持 `type="month"`），提交前校验格式。七天逆回购中标利率历史截至 2024-07-19，快捷区间从这个日期往前推算。

「中美对照」与「跨资产」是指标菜单旁的两个视图，分别复用 `macroservice.Compare` 与 `macroservice.CrossAsset`（与 `sec macro compare`、`sec macro cross-asset` 共用同一份后端逻辑）：

```text
GET /api/v1/macro/cross-asset?asset=stock:600519&asset=fx:USD/CNY&macro=us/effr&begin=20260101&end=20260301
```

`asset`、`macro` 可重复，第一个资产是锚。页面显示最近 120 行对齐结果（非当日的资产值注明实际所属日），每条宏观序列最近 12 期的公布日、可得时刻依据和相对锚市场的时点（盘前／盘中／收盘后／非交易日及生效日），公布日未知的显示排除原因；对齐和生效日都由后端计算。口径见[跨资产文档](cross-asset.md)。

`us treasury` 仍使用下面的美债页面。`us target-rate` 的默认窗口经常没有调整事件，首次打开从 20081216 查询。

依赖 `original` 的内容不展示，例如 `macro us gdp --vintages` 的修订档案和目标区间的当前有效值。序列名称来自 `definition` 和口径，部分美国序列（如 `us debt`）的名称保留英文原文。

### 汇率

「汇率」覆盖 `sec fx` 的 6 个命令，每个命令一个栏目。`fxservice.Export` 直接调用汇率服务层（`fxservice.Rates`、`Cross`、`Spread`，与 `sec fx` 命令共用），不再在进程内运行命令；返回与命令 `--json` 相同的结果，保留来源、价格类型和时间口径。详细口径见[汇率文档](forex.md)。

```text
GET /api/v1/fx/options
GET /api/v1/fx/data?command=fixing&begin=20260101&end=20260131
```

`command` 可选 `quote`、`fixing`、`reference`、`history`、`cross`、`spread`；其余参数是 `source`、`pair`、`at`、`max_skew`、`max_age`、`refresh`。与所选命令和来源无关的参数不会传给命令，例如新浪交叉汇率不带日期。取值或日期格式无效返回 400，覆盖范围和上游失败等命令错误返回 502。

页面按数据形态展示：

- 最新行情和新浪交叉汇率是报价：逐行显示数值和观测时间，交叉汇率另外显示公式和原始输入。
- 中间价、参考汇率、历史日线和 FRED、CFETS 交叉汇率是日度序列：切换货币对后显示走势和明细，交叉汇率的明细带每天的公式输入。
- 价差显示绝对价差、点差、相对价差和隐含 CNH/CNY，以及原始输入。

报价过期或时间差超限时不计算，页面显示 `—` 和原因。休市时报价常常超过 24 小时，这时放宽报价年龄上限也不会有结果。

### 美债收益率

位于「宏观 → 美国 → 利率与收益率」。

「美债收益率」复用 CLI `bond` / `bond-history` 的美国财政部年度 XML 数据，展示 1/3/6 个月、1/2/3/5/7/10/20/30 年共 11 个期限。最新交易日独立于历史查询区间；日期使用 `America/New_York` 时区，日收益率单位为百分比，10 年期日变动为 bp（1 bp = 0.01 个百分点）。红绿仅表示收益率上升/下降，不表示债券价格涨跌。

页面提供最新期限明细、可切换日期的收益率曲线、可切换期限的历史折线与每页 30 条明细。收益率曲线横轴按期限等距排列，历史横轴按交易日顺序排列；选择历史期限后，修改日期范围仍保留该期限。默认最近 30 天，支持近 1 个月 / 3 个月 / 1 年快捷区间与自定义日期；允许 1990 年至美东今日，单次历史范围最多 5 年，避免一次抓取过多年度数据。提供手动刷新、请求取消、失败重试与空区间状态，不进行盘中轮询。

`GET /api/v1/bond?begin=2026-01-01&end=2026-01-31` 返回 `tenors`、`latest`、`results` 及实际起止日期。接口只抓取历史区间、前值缓冲和最新行情所需年份的并集，每年一次；补读开始日期之前 35 天所在年份，保留跨年首日的日变动基准。任一年查询失败返回 502，不将不完整历史显示为查询成功；不连续年份之间也不会计算虚假的日变动。

provider 在保持原有数值字段的同时，通过 `MissingTenors` 记录上游省略、空值或 `m:null` 的期限，桌面以 `null` /「—」呈现并在折线中断开；真实 0% 仍是有效数值。没有有效前一交易日基准时，前值与 bp 变动也显示「—」。

### 自选与设置持久化

自选通过「加入自选 / 已加入自选」按钮增删，CLI 与 Desktop 共享 `watchlist` 包和 `~/.sec/watchlist.json`。共享记录包含代码、带市场前缀标识、名称、证券类型、交易所、添加时间，以及可选的投资逻辑（`thesis`）、备注（`note`）、能力圈标签（`tags`）和检查清单（`checklist`）；按标准标识去重，最多新增到 500 只。Desktop「自选」页支持按能力圈标签筛选，并可对任意自选证券展开「逻辑与清单」面板编辑买入理由、备注、标签和四类（企业 / 管理 / 财务 / 市场）检查清单。表格的「持仓股数」列可直接编辑（留空保存即清空，回到只观察；指数不能填写），写入共享记录的 `shares`，与 `sec watch position` 双向同步；至少有一只持仓时，页面顶部显示「组合看透盈余」摘要（`GET /api/v1/watchlist/lookthrough`，可切换最近年报 / 近四季度）：按币种分别显示持仓市值、应占净利润、所有者收益、应占分红与留存、净利润覆盖率、组合 PE、盈利收益率、所有者收益率和分红比例，展开「口径说明」可看报告期分布、未覆盖持仓的原因和免责声明，没有持仓时不显示。金额和比率都由后端 `lookthrough` 包计算，前端只展示，口径见[自选](watch.md)；清单由用户自行勾选，后台调用 `/api/v1/watchlist/checklist?code=...&quality=1` 在支持沪深北 A 股和美国本土美股的条目下附上 `sec quality` 年报事实数值（港股、外国公司显示“暂不支持”）。旧数据超过上限时不截断，仍允许删除。跨进程操作使用 `gofrs/flock` 文件锁，读改写在同一锁内完成，局部字段更新互不覆盖，以同目录临时文件、同步写入和原子替换发布。锁文件保留，进程退出由操作系统释放锁。

首次访问共享存储时合并旧 CLI 数组与 Desktop 自选，原文件生成同目录 `*.pre-shared-*.bak` 备份；版本化共享文档作为一次性迁移标记，随后删除 workspace 的旧 watchlist 字段。中断重试不会把已删除证券重新导入。迁移不依赖网络；旧 CLI 缺少类型时按代码补齐常见基金和指数类型，其余默认股票，重复记录优先保留 Desktop 的完整证券信息及 CLI 原有添加时间。损坏文件返回错误并保留原文。旧版 CLI 不能读取新格式，两端应同步使用新版。

设置仍保存到 `~/.sec/desktop/workspace.json`，仅持久化 settings；SEC 联系邮箱例外，保存在和 CLI 共用的 `~/.sec/config.json`（`config` 包，文件锁加原子写入），工作台接口返回时合并进 settings，保存时留空表示不修改，不写入 workspace.json。保存设置即使携带过期 watchlist 快照也不会改写共享自选；增删使用独立接口，只提交对应证券。首次保存设置前先完成旧列表迁移，设置文件与迁移使用同一工作台文件锁。Desktop 打开「自选」或「研究」、重新获得窗口焦点或点击「刷新自选」时同步列表，后台响应不会覆盖本窗口正在进行的增删。当前研究证券、筛选条件与菜单仅在本次运行中保留。

### AI 估值解读

个股「估值」页顶部可点击「解读」，支持 A 股和美股，复用 CLI 的 `llm.ValuationExplainer`。旁边的模型配置默认选中 `default`，可临时切换，离开页面即恢复，不修改共享配置。未配置或未启用 AI 时按钮置灰，提示到设置页「AI 模型」添加或启用；可点「刷新模型配置」读取 CLI 刚改的配置。

解读使用已应用的 DCF 参数；后端重新查询估值，结果显示本次数据截止日期。点击前说明所选配置的厂商或本机属性。生成时可取消，切换证券、模型、已应用参数或离开估值页时取消并清除旧结果；失败后可再次点击。结果包含实际模型、配置、缓存状态和生成时间、数字及建议用语核对、截断提示和免责声明。模型文字按纯文本展示，不执行其中的 HTML。

解读逐段显示，生成中的正文标明为尚未核对的草稿，完成后替换为带核对结果的完整解读；连接中断时保留草稿并提示重试，草稿不写入缓存。取消操作会终止模型请求。

接口为 `POST /api/v1/ai/valuation`，前端通过 `Accept: text/event-stream` 请求 SSE，未指定时仍返回完整 JSON。输入、事件及状态码见 [AI/LLM 设计](ai.md#估值解读)，提示词、精简数据格式、缓存和数字核对与 CLI 共用。

### AI 问答（对话面板）

左侧导航「AI 问答」：模型调用 sec 的只读工具（搜索、行情、K 线摘要、财务、估值、公告和申报、宏观）回答问题，和 `sec ask` 共用 `llm.Asker`、工具和提示词。同一对话里可以追问：后端带上最近 5 轮的问答和调用过的工具（不发送工具结果），历史按对话 id 保存在 Desktop 服务端的内存里，页面只提交 id，不提交历史回答或工具结果；「新对话」换一个 id 重新开始。对话只保存在内存，切到别的页面保留（面板第一次打开后一直挂载，只是隐藏），关闭窗口即清空。没打开过时不读取模型配置。

- 研究页选中的证券默认作为上下文带入（`code`，如 `SH600036`），输入框上方可以取消勾选；换了证券时重新默认带入。
- 模型配置下拉框、刷新和隐私说明和摘要列表一致，默认 `default`，临时切换不修改共享配置；未配置、未启用或配置无效时输入框置灰并给出原因。
- 一次回答一个问题：Enter 发送，Shift+Enter 换行，输入法组字时的 Enter 不发送；回答中可以取消，取消会终止模型请求和正在执行的工具调用。
- 回答时每个工具调用完成后显示一行（轮次、工具、参数、截止日期或失败原因、耗时，和 `sec ask` 在终端显示的一致），完成后显示回答、各工具的数据截止日期、数字及建议用语核对、说明（如用到的数据截止日期不同）和免责声明。模型文字按纯文本展示。
- 追问的回答上方显示「带上前 N 轮问答」；这一轮没有调用工具、前几轮查到过数据时，说明写回答里的数据来自前面几轮的查询。失败、取消或没送到页面的回答不计入对话；取消后可以马上追问。
- 切到别的页面时对话面板只是隐藏；再次打开时重新读取模型配置（设置页可能改过），并回到最新的问答。

接口为 `POST /api/v1/ai/ask`，前端用 `Accept: text/event-stream`：`status` 是进度，`step` 是一次工具调用（`llm.ToolStep`），`done` 是完整回答（`llm.Answer`），`error` 是失败终态；不带这个头时返回 JSON 的 `llm.Answer`。

### AI 模型连接测试

设置页「AI 模型」的每个配置都有「测试连接」按钮，AI 功能关闭时也可以用。测试和 `sec config ai test` 共用 `llm.ProbeProfile`：先请求固定回复 OK，再请求调用 ping 工具，不含查询或自选股数据，不执行工具，不修改配置。结果显示连接耗时、实际模型、回复与 token 用量、工具调用能力和失败建议，Key 只显示来源和末 4 位。每个请求最长等待 2 分钟，可点「取消测试」；离开设置页也会取消，修改配置或刷新时清除旧结果。

`POST /api/v1/ai/profiles/{name}/test` 读取磁盘最新配置，返回和 `sec config ai test --json` 相同的 `llm.ProbeResult`。连接或工具测试失败也返回 200，检查 `ok`、`error`、`hint`、`tools`（`supported`、`not_called`、`error`、`unknown`）；不存在的配置返回 404，无效的 `ai` 段或配置 JSON 返回 409。接口使用与其他 AI 设置接口相同的鉴权和同源检查。

### 版本与更新

设置页「关于 SEC Desktop」展示链接器注入的版本、构建时间、提交号及当前平台；未注入版本时显示开发构建，其他缺失字段显示未知。仅点击「检查更新」时查询 GitHub 最新正式 Release，CLI 与 Desktop 共用 `release.FetchLatest`。版本按语义版本比较，区分可更新、已是最新、当前版本更高及无法比较；查询失败时保留直接访问 Release 的入口。

macOS 按当前进程架构匹配 `sec-<tag>-desktop-darwin-<arch>.dmg`，Windows amd64 匹配 `sec-<tag>-desktop-windows-amd64.zip`，Linux amd64／arm64 匹配 `sec-<tag>-desktop-linux-<arch>.tar.gz`（Linux 只给下载链接，不自动更新），不将 CLI 压缩包（如 `sec-<tag>-windows-amd64.zip`）作为安装包。无匹配文件时提示用户前往 Release 查看。原生应用通过绑定在系统浏览器打开官方发布页面或安装包链接，开发浏览器使用新标签；链接仅允许 `https://github.com/alwqx/sec/releases/` 下的发布与下载路径。

#### 自动更新

macOS 与 Windows 的 Desktop 窗口在检查到新版本且有匹配安装包时显示「自动更新到 vX」（`/api/v1/updates` 返回 `auto_update: true`）。点击后后端重新查询最新 Release，只升不降：开发版本、无法比较或不低于最新版本时拒绝（409），与不带 `--force` 的 `sec upgrade` 一致。安装包经 `release.DownloadAsset` 下载到临时目录，只接受官方 `releases/download/` 链接，按 GitHub 提供的 sha256 校验，没有校验值或不一致时拒绝安装。

- **macOS**：可执行文件须位于 `*.app/Contents/MacOS/` 下；从系统隔离位置（App Translocation）运行时提示先拖到「应用程序」。下载前先在安装目录试建临时目录确认可写：直接从 DMG 运行时镜像只读，同样提示拖到「应用程序」；外接磁盘等 `/Volumes/` 下的可写位置照常更新。挂载 DMG（只读、不显示），用 `ditto` 把 `sec.app` 复制到当前 `.app` 所在目录，`codesign --verify --deep --strict` 校验后，把当前 `.app` 改名为 `.sec-desktop-old-*.app`，再把新 `.app` 改名到原位置。
- **Windows**：下载前同样确认 exe 所在目录可写；从 ZIP 取出根目录的 `sec-desktop.exe` 写到 `sec-desktop.exe.new`，把运行中的 exe 改名为 `sec-desktop.exe.old`，再把新文件改名到原位置。

替换都在同一目录内改名完成，失败时回滚，当前程序保持可用；目录不可写时提示手动下载安装包。安装完成后显示「立即重启」：窗口绑定 `secRestartForUpdate` 启动新版本并关闭当前窗口（macOS 由 shell 等待旧进程退出后 `open` 新 `.app`，Windows 直接启动新 exe，都带 `-wait-pid <旧 PID>`，新进程等旧进程退出再打开窗口；子进程用新会话（macOS `Setsid`）或独立进程组（Windows `CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS`）脱离当前应用）。启动时 `CleanupUpdateLeftovers` 删除上次更新留下的旧版本；安装中途的文件（`.sec-desktop-new-*`、`sec-desktop.exe.new`）只在带 `-wait-pid` 的更新后启动时清理，避免更新进行中另开的窗口删掉它们。同一进程内只安装一次，安装后再次请求直接返回待重启的版本。`sec web` 不提供自动更新，仍提示使用 `sec upgrade`。

**已知限制（来源校验）**：sha256 校验值与下载链接来自同一个 GitHub Release API 响应，能发现传输损坏，但不能防御 Release 本身被篡改（如发布账号或 GitHub 被攻破）。macOS 包只有 ad-hoc 签名，`codesign --verify` 只确认包内容与签名一致，不校验签名者；Windows 包没有 Authenticode 签名，不做签名校验。今后 macOS 改用 Developer ID 签名、Windows 加 Authenticode 签名后，应在替换前额外校验签名者（macOS 用 `codesign --verify -R` 指定 Team ID 的要求，或比对当前应用的 designated requirement）。Go 下载的文件不带隔离属性（quarantine），新版本首次启动不会被 Gatekeeper 拦截。

### 使用统计

设置页「使用统计与性能改进」面板与 `sec config telemetry` 共用 `~/.sec/telemetry/state.json`，默认开启（Opt-out），可随时在设置页关闭（立即持久化并停止记录），记录页面浏览、首屏耗时、接口耗时（只记路由模板）与错误边界名称。环境变量 `DO_NOT_TRACK`、`SEC_TELEMETRY=0`、`CI=true` 强制关闭时开关置灰并说明原因。窗口关闭和自动更新重启前最多等待 1.5 秒上报。采集范围、接口与红线见 [telemetry.md](telemetry.md)。

### 新增 API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET／PUT | `/api/v1/telemetry/settings` | 使用统计开关状态（不含本地路径）／开启或关闭，详见 [telemetry.md](telemetry.md) |
| POST | `/api/v1/telemetry/reset-id` | 重置随机安装标识 |
| POST | `/api/v1/telemetry` | 前端白名单埋点事件（`page_view`／`ui_action`／`ui_error`），同源校验，非法事件 400 |
| GET | `/api/v1/version` | 当前版本、构建时间、提交号、平台与官方 Release 地址，无外部网络请求 |
| GET | `/api/v1/updates` | 手动查询最新正式版本、比较状态及匹配当前平台的 Desktop 安装包，`auto_update` 表示能否应用内自动更新，`pending_restart` 为已安装待重启的版本；GitHub 错误返回 502 |
| POST | `/api/v1/updates/install` | Desktop（macOS／Windows）下载、校验并安装最新正式版本，返回 `version` 与 `restart_required`；Web 版或不支持的平台 400，正在安装、开发版本或已是最新 409，无匹配安装包 404，下载或校验失败 502 |
| GET | `/api/v1/watchlist` | 读取 CLI／Desktop 共享自选（含投资逻辑、备注、标签与清单勾选摘要），返回 results |
| POST | `/api/v1/watchlist` | JSON `action=add` 与 `security`、`action=remove` 与 `code`，或 `action=update` 与 `code` 及局部修改字段（`thesis`/`note`/`tags`/`add_tags`/`remove_tags`/`checklist`/`check`/`shares`/`clear_shares`；`shares` 须为不超过 1e12 的正数，指数不能设置，与 `clear_shares` 同时指定返回 400）；按文件锁内最新列表执行读改写，要求鉴权与同源 |
| GET | `/api/v1/watchlist/checklist` | 不传 `code` 返回内置四类检查清单模板；传 `code` 返回该自选证券的检查清单视图，`quality=1` 时附带 `sec quality` 事实参考指标（港股、美股外国公司标注暂不支持） |
| GET | `/api/v1/watchlist/lookthrough` | 已填持仓股数自选的看透盈余，结构与 `sec watch earnings --json` 相同；`period=annual|ttm`（默认 annual）、可选 `currency=CNY|USD|HKD`、`tag`；参数无效返回 400，没有持仓时返回空报告且不访问上游；每只持仓取数最多 45 秒（给整次请求留 8 秒），超时的持仓只在该行写原因，整次请求 60 秒超时返回 504，有美股持仓但读不了共享配置返回 500 |
| GET | `/api/v1/workspace` | 本地自选与设置；无文件时返回默认值 |
| PUT | `/api/v1/workspace` | 仅保存 settings 并返回最新共享自选与设置，不应用请求中的 watchlist 快照；要求 JSON、有效参数及生产同源请求 |
| GET | `/api/v1/metrics?code=SH600036` | 沪深北 A 股行业、PE（TTM）、PB、总市值、流通市值与快照时间；未知数值为 null |
| GET | `/api/v1/company?code=SH600036` | 公司资料 |
| GET | `/api/v1/dividends?code=SH600036` | 分红记录，按每 10 股展示税前派息/送转 |
| POST | `/api/v1/financials/export` | JSON 参数 code/report/period/format，format 为 csv/json；返回本地文件路径及大小 |
| POST | `/api/v1/financials/charts/download` | 查询参数 code（A 股或美股）、chart（sankey/income_waterfall/cash_waterfall/trends）、period；请求体是 `image/png` 原始字节（最大 8 MB，宽高不超过 8192）；返回本地文件路径及大小 |
| GET | `/api/v1/annual-reports?code=SH600036&start_year=2022&end_year=2025&page=1` | 按报告年度范围查询正文，兼容 year 单年度参数；范围参数必须成对提供，type 为 annual（默认）/halfyear/q1/q3 |
| POST | `/api/v1/annual-reports/download` | JSON 参数 code/year（字符串）/url/type（默认 annual）；下载定期报告 PDF 并返回本地文件路径及大小 |
| GET | `/api/v1/financials/charts?code=SH600036&freq=annual` | 财报图表数据；freq 为 annual（最近 10 个年度）或 quarter（最近 12 个单季） |
| GET | `/api/v1/financials?code=SH600036&report=balance&period=annual` | 财报；report 为 balance/income/cashflow，period 可省略或 annual/halfyear/q1/q3 |
| GET | `/api/v1/strategy?code=SH600036&kind=macd&begin=2026-01-01&end=2026-10-30&fq=qfq` | 技术指标序列和信号；`kind` 为 ma、macd、rsi、boll，参数 fast、slow、signal、period、overbought、oversold、k 可选；回测参数 cash、commission、min_commission、stamp_tax、slippage 可选（费率以 % 为单位），结果在 `backtest`，不能回测时原因在 `backtest_note` |
| GET | `/api/v1/simulate?code=SH600036&date=2015-06-01&shares=1000` | 模拟投资（持有模拟），返回和 `sec simulate --json` 相同的 `{ex_code, name, currency, result}`。`code` 为沪深六位代码（建议带 SH/SZ；只有数字时取新浪搜索第一个结果补交易所，和 CLI 一样，`000001` 可能匹配到上证指数），`date` 必填，`end`、`shares`、`cash`、`price`、`at`（close／open）、`reinvest`（true／false）、`tax`（none／cn／小数税率）、`commission`、`min_commission`、`stamp_tax`、`slippage`（费率以 % 为单位，滑点默认 0）可选。参数、区间或现金不足等错误返回 400 和中文原因，取数失败返回 502，超时返回 504；结果按全部参数缓存 10 分钟（最多 32 份，`end` 留空即最新交易日的结果也最多缓存 10 分钟），相同参数的并发请求只模拟一次 |
| GET | `/api/v1/quotes?codes=SH600036,HK00700` | 批量行情，最多 1000 只，后端每 100 只分批查询；不可用的代码列在 `missing`；字段同 `/api/v1/quote`，基金净值的 `volume`、`turnover` 为 `null` |
| GET | `/api/v1/announcements?code=SH600036&type=insider` | 当前证券标题含增持或减持的公告：两个关键字各查最多 10 页，按标题严格过滤、去重并倒序；不是结构化交易记录，结果被截断时 `truncated` 为 true |
| GET | `/api/v1/ipo/announcements?since=2026-10-01&until=2026-10-31` | 按公告日期查询 IPO 相关公告，只填一端时补齐另一端 |
| GET | `/api/v1/fx/options` | 交叉汇率各来源支持的货币对 |
| GET | `/api/v1/fx/data?command=fixing` | 汇率命令的 JSON 结果，详见「汇率」 |
| GET | `/api/v1/macro/catalog` | 宏观主题分类和指标清单 |
| GET | `/api/v1/macro/data?region=cn&command=cpi` | 单个宏观指标的统一格式数据，详见「宏观」 |
| GET | `/api/v1/bond?begin=2026-01-01&end=2026-01-31` | 美国国债最新各期限收益率与区间历史；起止日期 YYYY-MM-DD，默认美东今日向前 30 天，单次最多 5 年 |
| GET | `/api/v1/metal?inst=Au99.99&begin=2026-01-01&end=2026-01-31` | 贵金属最新日行情与区间历史，同时返回品种列表 `instruments`；`inst` 为 Au99.99 或 Ag99.99，也可用简写 `au999`、`ag999`，省略时为 Au99.99；日期格式 YYYY-MM-DD，省略 end 时默认上海时区今日，省略 begin 时默认 end 向前 30 天；`refresh=1` 绕过 10 分钟缓存 |
| GET | `/api/v1/commodity` | 8 个大宗商品的最新行情（`results`），字段同 `sec commodity --json`；个别品种失败时其余照常返回，原因在 `failed`，全部失败时 502 |
| GET | `/api/v1/commodity/history?id=cu&begin=2026-01-01&end=2026-01-31` | 一个品种的日行情：`commodity`（品种信息）和 `results`；日期参数同贵金属 |
| GET | `/api/v1/history?code=SH600036&begin=2024-01-01&end=2024-12-31&fq=qfq` | 沪深/港股/美股历史开高低收与量额（date/open/close/high/low/volume/turnover），美股代码如 `$AAPL`；日期为 YYYY-MM-DD，默认近 3 个月，fq 为 bfq/ratio/qfq/hfq（默认 bfq，ratio 没有复权因子时返回 404），单次最多 5 年 |
| GET | `/api/v1/ipo/prospectuses?code=300750&begin=2018-01-01&end=2018-12-31&page=1` | 招股及 IPO 相关有效 PDF，日期可省略，返回 code/name/results/page/has_more |
| POST | `/api/v1/ipo/prospectuses/download` | JSON 参数 code/url，保存单份 PDF 并返回本地路径；多选由前端逐份调用 |
| GET | `/api/v1/ipo?page=1&since=2024-01-01&until=2024-12-31` | 每页 30 条新股，since/until 为可选上市日期边界（YYYY-MM-DD），返回筛选后的 total 与 has_more |
| GET | `/api/v1/announcements?page=1&code=SH600036&key=年度报告&type=annual` | code 可省略以查询最新披露，也可以是港股代码如 `HK00700`，支持分页与标题关键字；type 可省略查询全部，或为 annual/halfyear/q1/q3，对应巨潮公告分类；A 股年度报告全文项附 `annual_year`；港股公告没有类别，带 type（包括 insider）返回 400 |
| GET | `/api/v1/annual-reports/plan?code=SH600519&year=2024` | A 股年报经营计划与财报实际结果确定性对照（`annualreport.PlanReport`）：指定 `year` 查单年（可选传当前行 PDF `url`），或用 `years`（默认 3，1–10）查近 N 年；无效代码格式返回 400，港股、美股、指数、基金、可转债及 B 股返回 422，未找到该证券或未找到任何年报全文返回 404，上游失败返回 502，超过 2 分钟 504 |
| POST | `/api/v1/ai/annual-reports/summary` | A 股年报「管理层讨论与分析」章节 AI 摘要（`llm.AnnualReportSummary`）：只接收巨潮 PDF `url` 和可选 `profile`，与 `sec annual-report --summary` 共用缓存；无效链接或未知请求字段 400，模型配置不可用 409，章节无法提取 422，上游或模型失败 502，超过 10 分钟 504 |
| GET | `/api/v1/filings?code=$AAPL&type=periodic&page=1` | 美股 SEC 申报：`company`、`ticker`、`total`、`has_more`、`results`；type 为 periodic（10-K/10-Q/20-F/40-F）、current（8-K/6-K）、insider（Form 3/4/5/144）、all，留空为主要申报；`truncated` 为 true 表示更早的申报没有读取；SEC 没有这家公司时 404 |
| GET | `/api/v1/filings/risks?url=<10-K 链接>` | 对比一份 10-K 和上一年 10-K 的风险因素小标题（`edgar.RiskChanges`）：`current`、`previous`、`added`、`removed`、`revised`、`kept`、`notes`，不含正文，不调用模型；不是 10-K、识别不出小标题或没有上一年的 10-K 时 422 |
| POST | `/api/v1/ai/prospectus/ask` | 招股书问答（`llm.ProspectusAnswer`）：只接收巨潮 PDF `url`、`question` 和可选 `profile`，和 `sec ipo ask` 共用缓存；无效链接或问题（为空、超过 200 字、没有可以查找的词）400，模型配置不可用 409，招股书里没有和问题相关的页 422，PDF 读取失败或模型失败 502，超过 10 分钟 504 |
| POST | `/api/v1/ai/ask` | 对话面板的一次问答（`llm.Answer`）：只接收 `question`、可选的 `code`（证券上下文）、`profile` 和 `conversation`（对话 id，8—64 位字母、数字和 `-`；带上时追问，后端带上这个对话保存的最近 5 轮），和 `sec ask` 共用 `llm.Asker`；`Accept: text/event-stream` 时逐条发送 `step`，最后 `done` 或 `error`。问题为空、超过 500 字或 `code` 超过 32 字、带换行时、对话 id 不合法时 400，模型配置不可用或同一对话上一个问题还在回答时 409，模型失败 502（还没调用工具就被拒绝时提示可能不支持工具调用），超过 10 分钟 504 |
| POST | `/api/v1/ai/filings/risks` | 用模型解读风险因素变化（`llm.RiskExplanation`）：只接收 `url` 和可选 `profile`，和 `sec filings --risks --explain` 共用缓存；无效链接 400，模型配置不可用 409，申报内容的问题 422，SEC 下载失败 502，超过 10 分钟 504 |
| GET | `/api/v1/fund/overview?code=OF005827` | 基金概况（`fund.Info`）：净值或货币基金收益、阶段收益率、基金档案和 `notes`；没有这只基金时 404，两个数据源都失败时 502 |
| GET | `/api/v1/hk/company?code=HK00700` | 港股公司概况：公司资料、价格、市盈率、市净率和市值，`currency` 是交易币种，`equity` 为 false 时是基金、信托、权证等，`notes` 是东方财富失败或没有数据的说明；代码不存在时 404，新浪行情失败时 502 |
| GET | `/api/v1/us/company?code=$AAPL` | 美股公司资料：`info`（`company` 为 SEC EDGAR 公司信息，`quote` 为新浪行情和估值，失败的一方为 null）和 `notes`（失败原因）；两方都失败时 502 |
| GET | `/api/v1/hk/financials?code=HK00700&statement=income&period=annual` | 港股财报的一张报表：`name`、`org_type`、`fiscal_year_end`、`currency`、`currency_name`、`standard` 和 `report`（`eastmoney.HKReport`：`lines`、`periods`、利润表和现金流量表的 `ttm`）；statement 为 income、balance、cashflow，period 为 annual（年报最多 10 期）或 all（全部报告期最多 12 期）；没有报表时 404 |
| GET | `/api/v1/hk/dividends?code=HK00700` | 港股已宣派分配（`eastmoney.HKDividend`）：`results` 按公告日期从新到旧，字段 `notice_date`、`fiscal_year`、`type`、`plan`（方案原文）、`currency`、`amount`、`hkd_amount`、`hkd_estimated`（东方财富按汇率折算）、`scrip`（可选以股代息）、`ex_date`、`pay_date`、`book_close`；非现金分配的金额为 `null`；没有记录时是空数组 |
| GET | `/api/v1/us/dividends?code=$AAPL` | 美股按财年的分红表（`usstock.Dividends`）：`ticker`、`name`、`cik`、`currency`、`currency_name`、`splits`（识别出的拆股）、`splits_unchecked`（日线没读到、没有按拆股调整）和 `years`（`fiscal_year`、`end`、`per_share`、`growth`、`paid`、`net_income`、`payout`、`buyback`，从新到旧）；SEC 没有这家公司时 404 |
| GET | `/api/v1/us/financials/charts?code=$AAPL&freq=annual` | 美股财报的图表数据，格式和 `/api/v1/financials/charts` 相同（`financials.Analysis`），另有 `source`（`sec`）、`currency_name` 和每期的 `label`（财年标注）；freq 为 annual、quarter 或 halfyear（只用于在 6-K 里提交中报的 IFRS 公司，半年度另有 `half_year`；Desktop 图表页面暂时只有年度、季度切换，半年度只在财务报表里切换）；SEC 没有这家公司或没有利润表时 404，US GAAP 公司或没有完整中报的 IFRS 公司查半年度也是 404 |
| GET | `/api/v1/us/financials?code=$AAPL&statement=income&period=annual` | 美股财报的一张报表：`ticker`、`name`、`cik`、`report`（`standard` 会计准则 US GAAP 或 IFRS，`currency`、`currency_name` 列报币种，`lines` 行定义，`periods` 报告期的 `values` 和推算行 `derived`）；statement 为 income、balance、cashflow，period 为 annual、quarter 或 halfyear；IFRS 公司没有季度报表，季度返回空的报告期；halfyear 返回 6-K 中报整理的 H1、H2（报表的 `half_year` 为 true），没有完整中报的公司和 US GAAP 公司返回空的报告期；SEC 没有这家公司或没有 XBRL 数据时 404 |

美股 SEC 接口（公司资料、财报、财报图表、分红、SEC 申报）共用 `desktop/app/us.go` 的 `serveUS`（公司资料和行情都失败时用自己的 502 提示）；估值接口同时支持 A 股和美股，超时（美股 40 秒）和错误映射（无数据 404、外国公司 422）不同，不用它。`serveUS` 先校验 `$` 代码（400），再设 30 秒超时、用共享配置的联系邮箱访问 SEC，错误统一映射为 400（其他参数无效，说明参数名）、404（SEC 没有这家公司或没有 XBRL 数据，或数据不足以整理并说明原因）、502（上游失败，日志带请求路径）。新增接口统一沿用 token cookie 鉴权。上游失败返回 502；公司资料为空返回 404；参数无效返回 400；列表为空返回 `{"results":[]}`（附带各接口其他元数据）。写入设置额外限制请求体大小、内容类型、同源与有效证券/偏好字段。

## 前端

React 18 + TypeScript + Vite 5，手写 CSS。`desktop/ui/src/components/` 按研究栏目与全局页面拆分，`hooks/useResource.ts` 统一处理数据加载、错误重试与取消。Vite `server.proxy` 将 `/api` 代理到开发模式 Go server（`127.0.0.1:3001`），不依赖浏览器跨域直连。

## 构建与开发

```bash
# 前端（开发热更新 / 生产构建）
cd desktop/ui && npm install && npm run dev        # 开发
cd desktop/ui && npm run build                     # 生产（生成 dist/）
cd desktop/ui && npm test                          # 前端单元测试（需要 Node 24）

# 桌面端
go run ./desktop -dev                        # 联调：WebView 加载 http://localhost:5173，server 固定 3001
go build -o sec-desktop ./desktop            # 正式构建（需先 npm run build 生成 dist）

# macOS：封装带图标的应用（在仓库根目录执行）
bash desktop/package-macos.sh sec-desktop /tmp/sec.app 0.3.14
open /tmp/sec.app

# Windows：带图标、版本信息和清单编译（Git Bash，在仓库根目录执行；需要 MinGW-w64 gcc）
bash desktop/build-windows.sh sec-desktop.exe 0.3.14
./sec-desktop.exe
```

Windows 版的资源由 `desktop/build-windows.sh` 调用 [go-winres](https://github.com/tc-hib/go-winres)（v0.3.3）按 `desktop/winres/winres.json` 生成 `desktop/rsrc_windows_amd64.syso`，`go build` 自动链接，构建后删除、不入库：

- 图标：同一张 `sec-logo.png` 缩放出 256/64/48/32/16 像素，资源 ID 为 32512（`IDI_APPLICATION`）。资源管理器、任务栏和 webview 窗口（它按这个 ID 加载窗口图标）显示同一个图标。
- 版本信息：资源只接受最多四段数字，`v0.4.10`、`v0.4.10-3-gabc` 都写成 `0.4.10`，提交号等无法解析的写成 `0.0.0`；完整版本仍由 ldflags 注入 `version` 包。
- 清单：Per-Monitor V2 高 DPI、长路径、Common Controls v6，最低 Windows 10。
- 以 `-H windowsgui` 链接，双击启动不弹出控制台窗口；因此 `--debug` 的日志在 Windows 上看不到，调试时用 `go run ./desktop -debug` 从终端启动。

Windows 用系统的 Microsoft Edge WebView2 运行时渲染界面。运行时缺失或过旧时 webview_go 只会打开空白窗口，所以 `ensureWebViewRuntime` 在启动前按 webview_go 内置加载器的规则读取注册表（`HKLM`／`HKCU` 下 `SOFTWARE\Microsoft\EdgeUpdate\ClientState\{F3017226-…}` 的 `EBWebView`，版本第三段不小于 1150）；不满足时弹窗说明，点「确定」打开微软官方下载页，然后退出。Windows 11 和已更新的 Windows 10 自带运行时。

webview_go 创建窗口时总会先按名字 `LoadLibraryW("WebView2Loader.dll")`，找不到才用内置的加载器实现，这一行为无法通过编译宏关闭。发布包只有 exe，不带这个 DLL，所以启动前先把当前目录移出 DLL 搜索路径（`SetDllDirectory("")`），并在 exe 所在目录（常是「下载」目录）发现 `WebView2Loader.dll` 时拒绝启动、提示把程序移到单独目录，防止加载被放在旁边的恶意 DLL。没有收紧系统目录的搜索，避免影响 WebView2 运行时自身的 DLL 加载。

webview_go 把 WebView2 的用户数据放在 `%APPDATA%\sec-desktop.exe\`（按可执行文件名命名）；`~/.sec/` 下的配置、自选与缓存与 macOS 相同，Windows 上即 `%USERPROFILE%\.sec\`。

应用图标纯矢量源稿为 `desktop/assets/sec-logo.svg`（方案 A · 棱镜双梁 S），衍生生成 `desktop/assets/sec-logo.png`（1024×1024 RGBA，供 Windows `go-winres` 生成 `.ico`）与 macOS 多尺寸图标 `desktop/assets/sec.icns`（16–1024 像素，含 Retina），生成说明见 `desktop/assets/sec-logo.md`。打包脚本将 `sec.icns` 放入 `Contents/Resources/`，由 `Info.plist` 的 `CFBundleIconFile` 引用，供 Finder、Dock 和应用切换器显示。直接运行 `go run ./desktop` 或裸二进制不会使用 bundle 图标；本地查看图标请启动打包后的 `.app`。

### Linux（Wails v3）

webview_go 在 Linux 上只支持已被新发行版淘汰的 `webkit2gtk-4.0` 且上游停更，所以 Linux 窗口改用 [Wails v3](https://v3.wails.io/)（GTK4 + WebKitGTK 6.0），macOS / Windows 不变。入口 `desktop/linux/main.go` 和 `desktop/main.go` 一样：在 `127.0.0.1` 随机端口启动 `desktop/app`，窗口在进程内打开启动链接。

- **独立模块**：`desktop/linux` 有自己的 `go.mod`，用 `replace github.com/alwqx/sec => ../..` 引用本仓库代码（含已构建的前端）。Wails 的依赖不进入主模块，主模块的 `go vet/test ./...`、govulncheck 和 CI 不受影响。
- **原生能力**：Wails 加载外部 URL 时没有 webview_go 那样的 `Bind`。入口在工作台 handler 前加 `POST /__sec_native/<name>`，通过 `JS` 选项向页面注入 `window.secOpenDisclosure`、`secOpenShare`、`secOpenRelease`、`secOpenDownloadFolder`，用同源 `fetch` 调用；请求必须带进程内随机生成的 `X-Sec-Native` 密钥，前端无需改动。Linux 暂不提供自动更新，不注入 `secRestartForUpdate`。
- **打开链接与目录**：`desktop/app` 在 Linux 上用 `xdg-open`。

```bash
cd desktop/ui && npm ci && npm run build && cd ../..
cd desktop/linux
# 不需要 cgo 和 GTK 开发包（purego 在运行时加载系统库）
CGO_ENABLED=0 go build -tags purego -o sec-desktop .
# 或用 cgo：需要 libgtk-4-dev、libwebkitgtk-6.0-dev
go build -o sec-desktop .
```

运行需要 GTK4 与 WebKitGTK 6.0（Debian/Ubuntu 包名 `libgtk-4-1`、`libwebkitgtk-6.0-4`），即 Ubuntu 24.04+、Debian 13+ 或较新的 Fedora / Arch；Ubuntu 22.04 不支持。单元测试：`cd desktop/linux && CGO_ENABLED=0 go test -tags purego .`（已接入 `Sec CI`）。deb／AppImage 安装包与 `.desktop` 启动项留待后续。

发布：`.github/workflows/release.yml` 的 `build-linux-desktop` job 在 `ubuntu-24.04` 上构建前端，用 `CGO_ENABLED=0 -tags purego` 编译 amd64 与 arm64（arm64 交叉编译），ldflags 注入版本、构建时间、提交号与统计端点并校验，再打包成只含 `sec-desktop` 的 `sec-<SEC_VERSION>-desktop-linux-<arch>.tar.gz` 上传到 Release。安装：解压后运行 `./sec-desktop`，需先安装上述运行库（如 `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4`）。

### 发布（macOS）

`.github/workflows/release.yml` 的 `build-macos-desktop` job 在 `macos-latest`（Apple Silicon，arm64）上：构建前端 → `go build ./desktop` → 组装 `sec.app`（元数据见 `desktop/Info.plist`）→ 对完整应用执行 ad-hoc 签名与严格校验 → `hdiutil` 打包成 `sec-<SEC_VERSION>-desktop-darwin-arm64.dmg`（例如 `sec-v0.3.14-desktop-darwin-arm64.dmg`）→ 校验并挂载镜像验证内部应用签名 → 上传到 Release。文件名中的版本复用构建元数据 `SEC_VERSION`（由 `git describe --tags --always` 生成），与二进制版本保持一致，打包、校验与上传使用同一文件名。所有资源和元数据必须在签名前写入，避免裸二进制的链接器签名与应用包不匹配。

ad-hoc 签名只保证签名完整性，不提供开发者身份，也不等同于 Apple 公证。当前安装包没有 Developer ID 签名与公证，下载后仍可能被 Gatekeeper 拦截；确认来源可信后，可按系统提示在「系统设置 → 隐私与安全性」中选择「仍要打开」。不能保证所有 macOS 版本均允许手动放行。面向普通用户免拦截分发需要 Developer ID Application 证书签名并完成 Apple 公证。

若旧版提示「已损坏」，可先诊断签名：

```bash
codesign --verify --deep --strict --verbose=2 /Applications/sec.app
spctl --assess --type execute --verbose=4 /Applications/sec.app
```

第一条失败说明签名完整性有问题，应更换重新构建的安装包；第一条通过而第二条拒绝，则需要继续检查 Gatekeeper 的信任与公证信息。

### 发布（Windows）

`.github/workflows/release.yml` 的 `build-windows-desktop` job 在 `windows-2025`（amd64，自带 cgo 需要的 MinGW-w64）上：构建前端 → `bash desktop/build-windows.sh` 生成资源并编译 `sec-desktop.exe`（ldflags 注入版本、构建时间与提交号）→ 用 `Compress-Archive` 打包成 `sec-<SEC_VERSION>-desktop-windows-amd64.zip`（zip 内只有 `sec-desktop.exe`）→ 校验 zip 内容 → 上传到 Release。文件名和 `release.DesktopAsset` 的匹配规则一致，「设置 → 检查更新」据此给出下载链接。

安装：解压后把 `sec-desktop.exe` 放到单独的目录（如 `%LOCALAPPDATA%\Programs\sec\`，不要直接在「下载」目录运行）双击运行，可自行创建桌面或开始菜单快捷方式。程序没有代码签名，首次运行 SmartScreen 可能提示「Windows 已保护你的电脑」，确认来源可信后点「更多信息 → 仍要运行」。暂不提供安装程序（MSI／NSIS）与 arm64 包；Windows on ARM 可通过 x64 仿真运行 amd64 包。

`Desktop Windows` 工作流（`.github/workflows/desktop-windows.yml`）在 `desktop/` 下任何 Go 文件（含测试）、`config/`、`release/`、Windows 资源与构建脚本、`go.mod`／`go.sum` 变化时、每周以及手动触发时，在 Windows 上执行 `go vet`、`go test`、带资源的 cgo 编译和 `govulncheck`。Windows 的用户目录取 `USERPROFILE`，测试改用户目录时要同时设置 `HOME` 和 `USERPROFILE`（Desktop 测试用 `isolateHome`）。`.gitattributes` 让 `*.sh` 保持 LF，避免 Windows 检出后 bash 脚本出错。

## 已知问题与风险

- **CGO 依赖**：webview_go 需要 CGO + macOS Xcode Command Line Tools（链接 WebKit）；Windows 需 MinGW-w64 编译，运行时需 WebView2 Runtime（启动前检查，缺失时提示安装）。
- **Windows 安装包未签名**：zip 中的 `sec-desktop.exe` 没有 Authenticode 签名，SmartScreen 可能拦截；正式分发需代码签名证书。
- **Go proxy**：本机 `GOPROXY` 指向 `http://goproxy.bilibili.co` 已失效，拉取新依赖需改用 `https://proxy.golang.org,direct` 或 `https://goproxy.cn,direct`。
- **webview_go 上游**：维护不活跃；当前用 upstream module，若 macOS 新版本出现兼容问题，改 vendor Ollama 的 fork。
- **编辑快捷键失效**：上游 webview 的 Cocoa 后端只设置了 app 激活策略，没有创建 `NSMenu`/`setMainMenu:`，导致 `Cmd+A`（全选）、`Cmd+C/V/X`（复制/粘贴/剪切）等编辑快捷键在 WKWebView 里不生效。当前对搜索框的 `Cmd/Ctrl+A` 在 `SearchBar` 里用 `onKeyDown` + `select()` 做了前端兜底；复制粘贴等其余快捷键留待 vendor Ollama fork（其已内置 Edit 菜单）时一并修复。
- **前端未构建**：`go build ./desktop` 前若未执行 `npm run build`，只会内嵌占位 `placeholder.txt`，运行时提示先构建前端。Vite 每次构建前清空 `dist/`，避免旧的 hash 产物残留；占位文件在配置加载时读取，再随构建重新输出，保持入库文件不变。
- **macOS 安装包未做 Developer ID 签名/公证**：当前仅对完整 `.app` 做 ad-hoc 签名与完整性校验，不保证通过 Gatekeeper；正式分发需补 Developer ID 签名与 Apple 公证。
- **仅 Apple Silicon（arm64）**：release 当前只在 `macos-latest`（arm64）构建，未出 Intel（x86_64）与通用二进制包。`macos-13` 已退役，Intel 需 `macos-15-intel` 等 large runner，或交叉编译 + `lipo` 合通用包。

## 分阶段计划

- **Phase 1（已完成）**：MVP —— 搜索 + 实时行情，跑通「WebView + 本地 API + 内嵌前端」全链路。
- **Phase 2（进行中）**：研究工作台、公司信息/分红、财报、IPO 上市信息、公告、自选股与偏好持久化已接入；后续补充申购排期、多组合与 SQLite 迁移等。
- **Phase 3**：系统托盘、自动更新、Windows 安装程序与代码签名、Intel/通用二进制。macOS `.app`/`.dmg` 打包、Windows `.exe`（zip）打包与 release CI 已完成。
