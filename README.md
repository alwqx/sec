# SEC

SEC（Security Information Client）是一个查询证券与宏观数据的工具，提供命令行（CLI）和桌面端（Desktop）两种界面：行情与 K 线、公司资料、财务报表、公告与 SEC 申报、IPO、估值、技术分析与回测、中美宏观、汇率、贵金属、大宗商品等。两端共用数据源、自选列表和配置，并提供基于确定性数据的 AI 问答与摘要，以及供外部 AI Agent 调用的只读 MCP Server。

[下载安装](https://github.com/alwqx/sec/releases) · [快速上手](#快速上手) · [命令一览](#命令一览) · [文档](#文档) · [开发计划](TODO.md)

## 功能

| 功能 | 说明 | CLI |
| --- | --- | --- |
| 搜索与自选 | 代码／名称／拼音搜索（含指数），自选行情与对比，CLI 与 Desktop 共享自选 | `search`、`watch` |
| 行情与 K 线 | 实时与历史行情，日／周／月 K 线，不复权、前复权、等比前复权，MA／BOLL 叠加 | `quote`、`quote-history`、`kline` |
| 公司研究 | 公司资料、核心指标、分红（美股含回购与拆股调整）、基金净值与档案 | `info`（`-d` 查分红） |
| 行业分类 | A 股与可转债/可交换债申万 2021、中证、证监会行业，按日期查询归属（含历史调整）和行业成分；ETF 类型与行业暴露；A 股、港股、美股按 GICS 一级跨市场比较 | `industry`、`info` |
| 财务报表 | 资产负债表、利润表、现金流量表，CSV／JSON 导出；A 股年报管理层讨论提取与经营计划兑现对照；Desktop 有桑基图、瀑布图、趋势图 | `financials`、`annual-report` |
| 公告与申报 | 巨潮公告（A 股、港股）、增减持公告、美股 SEC EDGAR 申报及 10-K 风险因素对比 | `announcements`、`insider`、`filings` |
| IPO | 新股上市、发行公告日期、招股说明书查询与下载 | `ipo` |
| 质量 | 近 10 年 ROE 与杠杆、毛利率／净利率稳定性、现金含量、资本支出、1 元留存检验、股本变化与回购、行业内质量分位（A 股、美股） | `quality` |
| 估值 | PE／PB／PS 历史分位、股息率、PEG、格雷厄姆数、同行业对比（A 股）、DCF | `valuation` |
| 技术分析 | 双均线、MACD、RSI、布林带信号，沪深 A 股日线回测 | `strategy` |
| 模拟投资 | 某天买入后一直持有，逐笔计入分红、送转，输出总资产、年度明细和事件流水（沪深 A 股） | `simulate` |
| 宏观 | 中国 26 个、美国 37 个指标（含股票总市值/GDP），统一 JSON 导出，前值与近期变化，中美对照，跨资产对齐 | `macro` |
| 汇率 | 人民币（在岸／离岸）、美元、港币行情、中间价、参考汇率、交叉汇率与价差 | `fx` |
| 商品与利率 | 上金所黄金白银、国内外期货、美债收益率 | `metal`、`commodity`、`bond` |
| AI | 数据问答、估值解读、公告／8-K／10-K 摘要、风险因素变化解读、招股书问答；数字只来自 sec 的确定性计算 | `ask`、`--explain`、`--summary`、`ipo ask` |
| Agent 接入 | 只读 MCP Server 与 Agent Skill，供 Claude Code、Cursor、Codex 等调用 | `mcp`、[`skills/sec`](skills/sec/SKILL.md) |
| 设置与更新 | SEC 联系邮箱、AI 模型配置（Key 加密存储）、版本与升级 | `config`、`upgrade`、`--version` |

### 市场覆盖

| 能力 | 沪深北 A 股 | 港股 | 美股 | 公募基金 |
| --- | --- | --- | --- | --- |
| 搜索、实时行情 | ✓ | ✓（含恒生等指数） | ✓（含 OTC） | ✓（场内为交易所行情，场外为净值） |
| 历史行情、K 线、技术分析 | 沪深 | ✓ | ✓ | 场内 |
| 公司资料、分红 | ✓ | ✓ | ✓（SEC EDGAR） | 净值与档案 |
| 财务报表 | ✓ | ✓（原币，含 TTM） | ✓（SEC XBRL，US GAAP／IFRS） | — |
| 估值 | ✓ | ✓（PE、PB、股息率） | ✓（美国本土公司） | — |
| 公告 | ✓（巨潮） | ✓（巨潮） | ✓（SEC EDGAR） | — |

回测只支持沪深 A 股个股日线；财报图表分析支持 A 股和美股；外国公司的美股估值暂不支持。

## 安装

**CLI**：从 [Releases](https://github.com/alwqx/sec/releases) 下载对应平台的压缩包（Linux／macOS 支持 amd64、arm64，Windows 支持 amd64），解压后将 `sec` 所在目录加入 `PATH`。已安装的 CLI 可用 `sec upgrade` 升级。

**Desktop**：提供 macOS Apple Silicon 与 Windows amd64 安装包。

- macOS：下载 `sec-<版本>-desktop-darwin-arm64.dmg`，打开后将应用拖入 `Applications`。安装包为 ad-hoc 签名、未经 Apple 公证，系统拦截时见 [Desktop 文档](docs/desktop.md#发布macos)。
- Windows：下载 `sec-<版本>-desktop-windows-amd64.zip`，解压后双击 `sec-desktop.exe`。需要 Microsoft Edge WebView2 运行时（Windows 11 自带，缺失时程序会提示安装）；程序未签名，SmartScreen 拦截时见 [Desktop 文档](docs/desktop.md#发布windows)。

## 快速上手

```shell
sec search 招商银行
sec quote SH600036,HK00700,'$AAPL'
sec kline SH600036 -f ratio --ma 5,20,60
sec info HK00700 -d
sec financials '$AAPL' --type income --period annual
sec valuation SH600036

sec watch add SH600036 SZ002475
sec watch

sec filings AAPL --form 10-K -n 5
sec ipo list --since 2026-01-01
sec strategy ma SH600036 -b 20210101 -e 20251231 --backtest

sec macro cn overview
sec macro us cpi --standard-json
sec macro compare
sec fx quote
```

只读数据命令都支持 `--json`；宏观指标命令支持统一口径的 `--standard-json`。各命令的参数用 `sec <命令> --help` 查看，脚本调用约定见 [命令文档](docs/commands.md#脚本调用) 与 [JSON 输出约定](docs/json.md)。

### AI 功能

先配置并启用模型（CLI `sec config ai`，或 Desktop「设置 → AI 模型」），支持 Anthropic 与 OpenAI 兼容接口（DeepSeek、通义、智谱、本地 Ollama 等）。API Key 可来自环境变量，或用 `~/.sec/secret.key` 以 AES-256-GCM 加密保存在 `~/.sec/config.json`。

```shell
sec config ai add ds --provider deepseek --model deepseek-chat
sec config ai set-key ds   # 隐藏输入，Key 不出现在命令行参数里
sec config ai test
sec config ai enable

sec ask "招商银行最近 5 年的营业收入和净利润"
sec valuation SH600036 --explain
sec announcements SH600036 --summary 1
sec annual-report SH600519 --summary
sec annual-report SH600519 --plan
sec filings AAPL --form 10-K --risks 1 --explain
sec ipo ask 300750 "主营业务是什么"
```

AI 命令都支持 `--ai <配置名>` 临时切换模型。回答中的数字会和工具结果核对，不给投资建议。外部 Agent 接入：`claude mcp add sec -- sec mcp`，见 [MCP 文档](docs/mcp.md) 与 [Agent Skill 文档](docs/agent-skill.md)。

## 命令一览

| 类别 | 命令 |
| --- | --- |
| 个股 | `search`、`quote`、`quote-history`、`kline`、`info`、`industry list／members／show`、`financials`、`annual-report`、`valuation`、`quality`、`strategy ma／macd／rsi／boll`、`simulate` |
| 自选 | `watch`、`watch add`、`watch remove`、`watch note`、`watch tag`、`watch check`、`watch position`、`watch earnings` |
| 公告与 IPO | `announcements`、`insider`、`filings`、`ipo list／calendar／prospectus／download／ask` |
| 宏观 | `macro cn <指标>`、`macro us <指标>`、`macro cn／us overview`、`macro compare`、`macro cross-asset` |
| 汇率 | `fx quote／history／fixing／reference／cross／spread` |
| 商品与美债 | `metal`、`commodity`、`bond`、`bond-history` |
| AI 与 Agent | `ask`、`mcp` |
| 网页界面 | `web`（在浏览器中使用和 Desktop 一样的工作台） |
| 配置与版本 | `config`、`config ai`、`config telemetry`、`telemetry`、`upgrade`、`--version` |

每个命令的数据来源、口径和 Desktop 对应位置见 [命令与 Desktop 功能对照](docs/commands.md)，宏观指标清单见 [宏观指标一览](docs/macro-coverage.md)。

## Desktop

左侧导航有「自选 / 研究 / AI 问答 / IPO / 公告中心 / 宏观 / 汇率 / 贵金属 / 大宗商品 / 设置」10 个页面。「研究」中个股分为「概览 / 行情 / 财报 / 分红 / 公告 / 技术分析 / 估值」7 个栏目，A 股、港股、美股均已覆盖。支持浅色、深色与跟随系统外观；导出文件默认保存到 `~/Downloads`，可在设置中修改。

不想安装 Desktop，或在 Linux 上，可以运行 `sec web`：在本机 `127.0.0.1:8686` 起服务并用浏览器打开同样的工作台，见 [sec web](docs/web.md)。

以下截图使用早期演示数据，部分新页面尚未更新截图。

![自选与行情](https://raw.githubusercontent.com/alwqx/picx-images-hosting/refs/heads/master/blog/2026/sec-quote.3rc18xtfai.webp)

![财报](https://raw.githubusercontent.com/alwqx/picx-images-hosting/refs/heads/master/blog/2026/sec-desktop-financials.4g5asyp8t7.webp)

![IPO](https://raw.githubusercontent.com/alwqx/picx-images-hosting/refs/heads/master/blog/2026/sec-desktop-ipo.9rk7doetna.webp)

![黄金行情](https://raw.githubusercontent.com/alwqx/picx-images-hosting/refs/heads/master/blog/2026/sec-desktop-metal.39lzkd3udz.webp)

![美债收益率](https://raw.githubusercontent.com/alwqx/picx-images-hosting/refs/heads/master/blog/2026/sec-desktop-bond.1vzggbssd1.webp)

CLI 终端 K 线（`sec kline`）：

![CLI K 线](https://github.com/alwqx/picx-images-hosting/raw/master/blog/2026/sec-kline.8vnjmsfq85.webp)

## 本地数据

| 路径 | 内容 |
| --- | --- |
| `~/.sec/config.json` | CLI 与 Desktop 共用配置：SEC 联系邮箱、AI 模型配置 |
| `~/.sec/secret.key` | AI API Key 的加密密钥，不要和 `config.json` 一起同步 |
| `~/.sec/watchlist.json` | CLI 与 Desktop 共享的自选列表、投资逻辑、能力圈标签、检查清单与持仓股数（最多 500 只，带文件锁） |
| `~/.sec/cache/` | 证券列表、宏观历史、SEC 数据等缓存 |
| `~/.sec/desktop/` | Desktop 界面偏好 |
| `~/.sec/telemetry/` | 使用统计独立状态（`state.json`，默认开启，可用 `sec config telemetry off` 关闭）与本地有界队列（`queue.jsonl`） |

## 文档

- 使用：[命令与 Desktop 对照](docs/commands.md) · [JSON 输出约定](docs/json.md) · [复权口径](docs/adjust.md) · [K 线](docs/kline.md) · [行情](docs/quote.md) · [自选](docs/watch.md) · [使用统计与隐私](docs/telemetry.md) · [升级](docs/upgrade.md)
- 研究：[财报](docs/balance-sheet.md) · [A 股年报摘要与经营计划对照](docs/annual-report.md) · [估值](docs/valuation.md) · [质量面板](docs/quality.md) · [港股数据](docs/hk-research.md) · [IPO 招股书](docs/research-ipo.md)
- 宏观与市场：[宏观指标一览](docs/macro-coverage.md) · [统一导出](docs/macro-standard.md) · [跨资产对齐](docs/cross-asset.md) · [汇率](docs/forex.md) · [美债](docs/bond.md) · [数据源](docs/data-sources.md)
- AI：[AI/LLM 设计](docs/ai.md) · [MCP Server](docs/mcp.md) · [Agent Skill](docs/agent-skill.md)
- 开发：[UI 设计准则](docs/design-system.md) · [Desktop 构建与发布](docs/desktop.md) · [AGENTS.md](AGENTS.md) · [变更日志](CHANGELOG.md)

## 本地开发

需要 Go 1.26.12 或更新版本：

```shell
go build -o sec .
go test ./...
scripts/ci-local.sh   # 推送前在本地运行 CI 检查
```

macOS Desktop 另需 Node.js 24、npm 与 Xcode Command Line Tools：

```shell
npm ci --prefix desktop/ui
npm run build --prefix desktop/ui
go build -o sec-desktop ./desktop
./sec-desktop
```

Windows Desktop 需要 Node.js 24、npm、Git Bash 与 MinGW-w64 gcc，用 `bash desktop/build-windows.sh sec-desktop.exe` 编译（带图标与版本信息，见 [Desktop 文档](docs/desktop.md#构建与开发)）。

## 开发计划

未完成事项（宏观历史版本与补采、汇率口径、外国公司估值、Desktop 依赖升级等）见 [TODO.md](TODO.md)。

## 致谢

- [efinance](https://efinance.readthedocs.io/)
- [akshare](https://github.com/akfamily/akshare)
- [rains](https://github.com/rookie0/rains)
