# TODO

## 宏观数据采集

目标：先分别建立 CN、US 宏观数据体系，支持各自历史趋势观察，再进行中美对照。汇率与跨资产分析留待后续。

这里只列未完成的条目。已实现的指标见 [宏观指标一览](docs/macro-coverage.md)，统一导出口径见 [统一导出文档](docs/macro-standard.md)，汇率见 [汇率文档](docs/forex.md)。

### CN：中国

- [ ] 存款准备金率 2006 年以前历史：内置公告已覆盖 2006-01-01 起公布的调整；2004 年两篇公告网页公布日期与生效日相同、时间为零点，2003 年 9 月调整未收录，需找到可核验的首次发布来源后再补，见 [PBC 文档](docs/pbc.md#存款准备金率调整)。
- [x] 服务贸易伙伴分项核验：商务部、外汇局、国家统计局均不公开发布中国服务进出口的伙伴分项（月度、季度、年度都没有），不用货物贸易伙伴、附属机构销售或服务外包执行额替代，见 [服务贸易文档](docs/cn-services-trade.md#伙伴分项核验结论)。
- [x] 住户存款官方可比同比核验：官方只在季度《中国货币政策执行报告》人民币存款结构表公布季末同比，内置快照收录 2016Q2—2026Q3，可查询 2021Q1—2026Q3（查询起点仍为 202101），非季末月份保持 null，见 [居民存款文档](docs/cn-deposits.md#住户存款官方同比核验结论)。
- [ ] 住户存款季报同比增量更新：季报只发 PDF，内置快照之后的季度需按文档步骤补样本重新生成（`scripts/mpr-deposit-table.sh`），标准导出会在季末后 60 天标记过期；可评估在运行时解析季报 PDF 表格。
- [ ] 住户存款查询前移到 2021 年以前：快照已有 2016Q2—2020Q4 季报同比，需先核验更早年度余额表结构再放开 202101 起点。

候选来源：海关总署、国家统计局、财政部、中国人民银行。具体接口、历史覆盖与使用条件在各项实现前核验。

### US：美国

- [x] 非农就业官方首次、第二次、第三次新增公布值：`sec macro us payrolls --releases` 读取费城联储RTDSM公开档案（1964-11起），见 [BLS 文档](docs/bls.md#官方首次第二次第三次公布值--releases)。BLS官网修订表对自动下载返回403，不作为采集源。
- [ ] 非农岗位水平历史版本（as_of 回溯）：费城联储 `employMvMd.xlsx` 提供1964-12起每月版本的岗位水平矩阵，可按查询时点取当时可得水平；需与 `macro us gdp --vintages` 统一设计 `as_of` 契约后接入。
- [x] 实际贸易分项净额核验：BEA NIPA不发布商品、服务各自的实际净出口，季度分项净额保持null，见 [贸易文档](docs/us-trade.md#分项实际净额核验结论)。
- [ ] Census口径月度实际商品贸易：FT-900附表11（[realpetr.xlsx](https://www.census.gov/foreign-trade/statistics/historical/realpetr.xlsx)，1994-01起）发布2017年链式美元商品实际出口、进口及官方差额，作为独立月度入口接入，不与NIPA季度拼接。
- [x] 成屋销售长历史核验：NAR历史数据仅付费出售，公开文件禁止未经许可转载，没有合规免费来源；保持FRED约13个月滚动窗口，见 [住宅文档](docs/us-housing.md#成屋销售长历史核验结论)。
- [x] 国债逐券结算与公众净融资核验：逐券结算确认无公开官方数据；剔除美联储的官方口径只有Treasury Bulletin OFS-2季度私人持有存量，见 [国债文档](docs/us-debt.md#逐券结算与公众净融资核验结论)。
- [ ] 国债私人持有季度存量：接入Fiscal Data OFS-2（`Total Privately Held` 及持有人分项，2010Q1起），作为剔除美联储与政府账户后的官方口径，不用MSPD减SOMA推算。

候选来源：BEA、美国人口普查局、美联储、美国财政部、NAR、FHFA；可评估 FRED 转接。具体接口、历史覆盖与使用条件在各项实现前核验。

### 采集基础与数据质量

`macro us` 和 `macro cn` 的指标命令都已接入 `--standard-json`，见 [统一导出文档](docs/macro-standard.md)。以下全局条目还涉及历史版本、部分抓取失败和中美可比口径，不因格式迁移完成而整体勾选。

- [x] 国债收益率非数值标记：provider 只校验表格显示的六个期限，遇到 `--` 直接报错，`--standard-json` 只有另外五个期限按缺失处理；若接口真的返回这类标记，把校验移到表格和普通 `--json` 路径，统一导出全部按缺失处理。已完成：provider 不再校验收益率数值，表格和普通 `--json` 校验六个显示期限，统一导出十一个期限都按缺失处理；美债各路径校验一致，见统一导出文档。

- [x] 计算值的初步标记：非农新增、时薪工时变化等计算值目前不带初步标记，需新增独立字段（如 `derived_from_preliminary`）表明当期或基期为初步估计，不改变官方水平的 `preliminary` 含义。
- [x] 统一导出的来源与署名：将逐序列来源、发布机构和版权（如 NAR 成屋销售）放入规范字段并覆盖已迁移指标，避免丢弃 `original` 后失去署名；需确认各数据的使用条件。
- [x] 统一元数据：地区、指标标识、所属期、数值、单位、频率。
- [x] 明确口径：季调/非季调、名义/实际、当期/累计、指数/增速、同比/环比/环比年化（含 Desktop 宏观页完整口径展示）。
- [x] 分别保存公布时间、抓取时间、来源链接及修订版本；历史版本不可获得时明确标记（含中债与美债缓存真实抓取时间回填）。
- [x] 保留可获得的原始水平值与原始响应，避免只存衍生增速（含中债原始 JSON、美债按年原始 XML 及 `raw_value`）。
- [x] 缺失值与零值严格区分；标记部分抓取失败、历史缺口与数据过期（统一层 `stale` / `expected_latest_period`，并对齐 `target-rate` 声明下载失败与美债跨年抓取失败报错）。
- [x] 正确处理中国 1—2 月合并发布，不拆分虚构月份（含数据过期判定对 1 月单月的豁免）。
- [x] 不通过累计增速直接相减计算当月增速。
- [x] 记录统计范围、基期和方法变化，避免跨口径连接历史序列（统一层 `base_period_note`、`breaks`、`break_note` 结构化暴露）。
- [ ] 历史分析按当时可获得的数据版本取值，避免使用未来公布或修订数据（公布时点已由跨资产对齐按 `available_at` 处理；修订值仍是当前可见版本，需保存历史 vintage 后才能 point-in-time，输出中以 `point_in_time: false` 标注）。
- [x] 明确中美可比口径：GDP 增速、就业、消费、政策利率不直接按默认展示值排名（`macrodata.ComparisonPairs` 显式配对并强制口径说明，不可比配对只并排展示，不计算差值、不排名）。
- [x] 为各指标确定历史起点、更新频率、缓存与增量更新策略（全部 61 个指标补齐 `EarliestBegin`、支持 `--refresh` / `--no-cache`、中债与美债历史封账年度分层 TTL 缓存及桌面端防 502 区间保护）。

### 汇率（高优先级）

- [x] HKMA 历史采集及港币历史交叉核验：`sec fx history --source hkma` 提供自1981年起的 USD/HKD，已与美联储 H.10 交叉核验。
- [x] HKMA 人民币字段在岸／离岸口径核验：来源为恒生银行收市中间价，且自1981年起有值，不是 CNY 或 CNH，暂不提供。
- [ ] 具有统一历史观测时点的 CNY/CNH 价差序列：新浪日线收盘时间未核实，当前只提供原始时间戳可校验的报价价差。
- [ ] TMA 基准接入需先明确数据使用授权。

### 后续阶段（本轮不实现）

先分别补齐 CN、US 数据体系；中美指标对比放到采集工作完成后最后实施。

- [x] CN、US 分别展示历史趋势、前值及近三个月变化：`sec macro cn overview`、`sec macro us overview`、`--standard-json --summary`，Desktop 宏观页显示前值与近期变化。
- [x] 中美宏观指标并排对照，保留口径差异说明：`sec macro compare`、MCP `compare_cn_us_macro`、Desktop 宏观页「中美对照」。
- [x] 跨资产分析：连接宏观、汇率、股票、黄金及利率数据：`sec macro cross-asset`、MCP `align_cross_asset`、Desktop 宏观页「跨资产」，宏观按公布时点对齐交易日（见 `docs/cross-asset.md`）。

## 美股

数据优先使用 SEC EDGAR 官方接口，见 [命令文档](docs/commands.md) 和 [估值文档](docs/valuation.md)。

- [x] 美股营业收入取错科目：蔚来（`$NIO`）FY2021—FY2023 的 `Revenues` 只是关联方收入，按优先级被选中，营业收入只有 0.58 亿到 1.67 亿人民币。和「营业成本 + 毛利」对不上的收入科目在这家公司的所有期间都排到后面（`edgar.Facts.revenueConcepts`）。
- [x] 共用 SEC companyfacts 缓存：Desktop 的 `cachedUSFacts`（`desktop/app/us.go`，10 分钟）挪到 `provider/edgar`，让 `sec mcp` 的 `get_financials` 和以后的 `get_valuation` 共用；现在 `sec mcp` 每次调用都重新下载几 MB 的 companyfacts。
- [x] Desktop 美股栏目的错误重试：财报、财报图表、分红接口对没有 XBRL 数据的公司返回 404，但前端 `ResourceState` 对所有错误都显示"重新加载"按钮，`api.ts` 的 `request()` 也不保留 HTTP 状态码，重试永远不会成功。请求失败时保留状态码，404 不显示重试按钮。
- [x] Desktop 美股接口超时：`serveUS` 的 30 秒超时被当成上游失败（502），提示里是原始的 `context deadline exceeded`，可以改成专门的超时提示。
- [ ] （暂缓）外国公司估值，包括 IFRS 公司（台积电、诺和诺德、SAP）和以外币列报的 US GAAP 公司（阿里巴巴、ASML）。评估结论是投入大、结果难保证准确，重心先放在美国本土上市公司的估值；目前外国公司估值报"暂不支持"（`valuation.ErrForeign`）。现有做法用 ADS 价格乘 SEC 封面的普通股数，ADS 比例不是 1 时市值出错（网易 1 ADS = 5 股，估出 3871 亿美元，新浪是 774 亿；阿里巴巴封面股数疑似少一位）。调研记录：
  - 汇率：美联储 FRED 的 H.10 日度汇率覆盖所需币种（`DEXTAUS`、`DEXJPUS`、`DEXCHUS`、`DEXDNUS`、`DEXUSEU`、`DEXBZUS`、`DEXUSUK`、`DEXSDUS`、`DEXINUS` 等，多数从 1970—80 年代开始），每周更新、滞后几天，仓库已有 `provider/fred` 客户端。欧洲央行没有台币。口径上宜按当天汇率把市值折成列报币种，再和原币财报比较，不用美元便利折算数。
  - ADS 比例没有统一来源：companyfacts 的 `dei:EntityListingDepositoryReceiptRatio` 多数公司按类别标注，读不到（7 家里只有阿里巴巴有）；20-F 封面第 12(b) 条的证券名称有时写明（"each representing eight Ordinary Shares"），丰田、台积电没有；台积电要用 XBRL 实例里按 ADS 维度的每股收益反推；新浪的 ADS 折算股数可以反解当前比例，但只有当前值，且受库存股影响（丰田算出 11.07，实际为 10）。比例会随拆股变化（丰田 2021 年从 2 变为 10）。存托银行网站是 JS 页面，不适合。
  - IFRS 公司只有 20-F 年报，TTM 只能用最近财年；诺和诺德没有封面股数，要用加权股数。
- [x] IFRS 财报补充：
  - [x] 丰田等转用 IFRS 之前的同币种 US GAAP 年报接在 IFRS 年度报表后面，各期标注会计准则，跨准则不算同比。
  - [x] 汇丰等在 6-K 里有半年数据：整理成半年度报表（H1、H2），三张表的关键行都有才算一期，H2 用全年减上半年推算时核对口径。

## 港股

- [x] Desktop 港股栏目：港股研究页的概览、行情、技术分析、公告、分红、财报、估值全部栏目均已上线，调研与口径见 [港股数据源调研](docs/hk-research.md)：
  - [x] 公告：巨潮资讯 `column=hke`，复用 `provider/cninfo`。港股公告没有类别，只支持标题搜索；人民币柜台和 ETF 不在巨潮港股列表里。
  - [x] 分红：东方财富 `RPT_HKF10_MAIN_DIVBASIC`，同时修复 `sec info HK00700 -d` 误调 A 股分红接口。非现金分配（实物分派、送股）没有金额，列出方案原文。
  - [x] 财报：东方财富原币利润表、资产负债表，现金流量表由人民币版本按利润表反推的期末汇率换回原币；利润表和现金流量表带 TTM。`sec financials HK00700`、MCP `get_financials`、Desktop 财报栏目。
  - [x] 估值：按每股口径用原币财报、不复权日线、巨潮业绩公告日与公开汇率计算 PE、PB、股息率近 10 年历史分位（样本不少于 3 年），接入 `sec valuation HK00700`、MCP `get_valuation`、Desktop 估值栏目与 AI 估值解读。

## CLI

- [x] `provider/sina/sina.go` 中标注待拆分的函数拆成 2 个函数。
- [x] 港股指数行情：搜索能找到恒生指数（`HKHSI`）等港股指数，但 `sec quote` 报 `invalid HK stock quote line`，行情接口和解析都不支持港股指数。
- [x] 搜索结果标出指数：`parseBasicSecurity` 把指数都当成 `stock`，`search_security` 只能在 `aitool/search.go` 的 `indexCode` 里按代码规则（`SH000`、`SZ399`、`BJ899` 开头、港股字母代码）判断。港股指数在新浪有单独的类型 33，可以直接用；A 股指数和股票同为 11，仍要按代码判断。把判断移到 provider，新增 `index` 类型（`types.SecurityType`），再删掉 `indexCode`。会改变 `sec search --json` 的 `security_type`，`watchlist/store.go` 目前只接受 `stock` 和 `fund`，要一起改。
- [x] 等比复权：东方财富的前复权（`fqt=1`）把分红金额直接从更早的价格里减去，不是按比例缩小，区间越长，早期价格越接近 0 甚至为负，百分比都会失真。例如招商银行（SH600036）2002 年起的前复权月线，第一根收盘价是 −13.24；2007 年高点到 2016 年的回撤按前复权算是 −99.26%，实际 2007—2008 年约 −70%。受影响的有 `get_kline_summary`（默认前复权，目前只在 `notes` 里提示）、`sec strategy` 回测（固定前复权，长区间收益率失真）、`sec kline -f qfq`、`sec quote-history -f qfq` 和 Desktop 的 `fq=qfq`。已核实：后复权（`fqt=2`）也按金额调整，港股、美股同样如此，长区间前复权负价格更多（腾讯到 2012 年、苹果到 2010 年都是负数）；现有分红数据没有配股，不能用来自己算。改用新浪复权因子算等比复权，作为新的复权方式加入，`qfq`、`hfq` 保持和东方财富网站一致。核对记录和计划见 [复权口径](docs/adjust.md)。拆成以下几个 PR：
  - [x] `sina.QueryAdjustFactors`：读取沪深股票、沪深基金、港股、美股四种格式的新浪前复权因子，统一成 `不复权价 × Scale + Offset`。
  - [x] `history` 包计算等比复权：按除权日算比例，用东方财富前复权逐段核对新浪因子，周线、月线由日线合成。只核对美股、沪深基金这类按金额调整的因子，沪深股票和港股的口径和东方财富不同。
  - [x] `get_kline_summary` 和 `sec strategy` 回测默认改用等比复权。
  - [x] `sec kline`、`sec quote-history` 加上 `-f ratio`，K 线图纵轴和 `sec strategy` 表格按价格大小保留小数位。
  - [x] Desktop 的复权选项加上等比复权，回测也用它。
- [ ] K 线图纵轴标签宽度只按最高价计算：长区间前复权的最低价是负数（如 −15.00）时，标签比按最高价（如 5.00）算出的宽度长，会被截断（`render/candlestick.go` 的 `yAxisLabelWidth`）。宽度应同时考虑最高价和最低价。
- [x] 巨潮证券列表没找到时重新下载：`cninfo.GetStockList` 把证券列表在 `~/.sec/cache/` 缓存 24 小时，刚上市的股票在缓存过期前查不到 orgId，`sec announce`、Desktop 公告栏目和 `list_filings` 都会报找不到（`list_filings` 目前只在报错里说明缓存）。缓存里没有这个代码时绕过缓存重新下载一次，并限制频率，避免查不存在的代码时反复下载。

## Desktop

- [x] Windows 适配：Windows amd64 Desktop 随 Release 发布 `sec-<版本>-desktop-windows-amd64.zip`（图标、版本信息、高 DPI 清单，无控制台窗口），启动前检查 WebView2 运行时，检查更新匹配 Windows 安装包，`Desktop Windows` CI 编译测试。
- [x] 设置页带着旧的 SEC 联系邮箱保存会覆盖 CLI 刚改的邮箱：前端每次保存工作台（切换左侧菜单、保存其他设置）都发送打开时读到的 `sec_edgar_email`。改为设置页记录用户是否编辑过邮箱输入框，只在编辑过时发送，切换菜单等其他保存不发送；没编辑过时设置页跟随后端返回的最新邮箱。后端收到空邮箱时不修改。
- [ ] 升级或修补 `github.com/webview/webview_go` 依赖，消除新版 Clang 的 `-Wdeprecated-literal-operator` 警告：将 `operator"" _cls`、`operator"" _sel`、`operator"" _str` 改为后缀紧邻引号的写法（如 `operator""_cls`）。通过依赖升级或仓库内维护补丁处理，不直接修改 Go 模块缓存。
  - 当前这三条警告来自 WebView 的 C++ 代码，不代表构建失败；未将警告视为错误时，可正常生成二进制。临时隐藏该类警告，可在 `desktop` 目录执行：
  ```shell
  CGO_CXXFLAGS="-O2 -g -Wno-deprecated-literal-operator" go build -o sec-desktop
  ```

该参数仅隐藏警告，不替代依赖修复。详见 [Clang 诊断说明](https://clang.llvm.org/docs/DiagnosticsReference.html#wdeprecated-literal-operator)。

## 工程

- [x] 更新 README：截图已过时，Desktop 功能列表需要补上美股公司、财报（含图表分析）、分红、估值和 SEC 申报。

## AI/LLM

原则：数字只来自 sec 的确定性计算，LLM 只负责选择调用、串联结果和解释，不产出数值；推导标记 `*`、`shares_note`、`dividends_note` 等口径说明和数据截止日期原样交给模型，并要求回答保留；只解释数据，不给买卖建议（国内证券投资咨询需持牌）。agent mode 调研（[#99](https://github.com/alwqx/sec/issues/99)）并入本节推进。

设计方案见 [AI/LLM 接入设计](docs/ai.md)。按以下顺序拆分，一项一个 PR：

- [x] Agent Skill 与文档（[使用说明](docs/agent-skill.md)）：写一份 SKILL.md，说明如何在 Claude Code、Cursor 等工具里配合 sec CLI 使用：各命令用 `--json`，macro 命令用 `--standard-json`；不改 Go 代码。
- [x] `sec mcp`：stdio MCP server，第一个 PR 先提供 7 类只读工具（search、quote、kline 摘要、financials、valuation、filings / announcements、macro），复用现有 provider；工具输出另定精简格式，避免把 10 年财报 JSON 原样塞给模型，每条结果带来源、截止日期和口径说明，并直接给出同比、变化量等派生值，不让模型自己计算。工具注册表独立成 `aitool/` 包，放在 `cmd/`、`desktop/` 之外，保证跨平台编译，供 `sec ask` 和 Desktop 对话复用。一个工具一个 PR，添加方法见 [sec mcp 文档](docs/mcp.md#添加工具)：
  - [x] 框架与 `get_quote`：`aitool` 注册表和输出信封、`sec mcp` stdio server、最新行情工具。
  - [x] `search_security`：搜索证券代码。
  - [x] 重构：并发搜索去重抽成 `sina.ResolveAll`，涨跌计算抽成 `SecurityQuote.Change`，`cmd/quote`、`cmd/watch` 和 `aitool` 共用。
  - [x] 基金净值的 `volume`、`amount` 在 `sec quote --json` 里也改成 `null`，和 `get_quote` 一致。
  - [x] Desktop 行情接口（`/api/v1/quote`、`/api/v1/quotes`）的基金净值 `volume`、`turnover` 改成 `null`，行情卡片和自选页显示 —。
  - [x] 搜到同一只证券的关键字（如 `600036,cmb`）在 `sec quote` 表格、`--json` 和 `get_quote` 里都合并为一条并说明，说明文字由 `sina.MergeNote` 统一生成。
  - [x] `get_kline_summary`：K 线区间统计和最近 20 根。
  - [x] `get_financials`：最近 5 年或 8 个季度的关键财务项及同比，A 股和美股统一结构。
  - [x] `get_valuation`：估值、历史分位、`assessment`、全部 `_note` 和 `disclaimer`。
  - [x] `list_filings`：巨潮公告和 SEC 申报列表。
  - [x] `get_macro_series`：宏观指标的口径和最近 12 期观测。
- [x] 共用 AI 配置：CLI 和 Desktop 共用 `~/.sec/config.json` 的 `ai` 段，可以保存多个模型配置（`profiles`，按名字区分，各自有厂商 `provider`、接口协议 `api`、`base_url`、模型和 Key，协议和地址默认用厂商的官方设置），`default` 指定默认配置；`sec config ai list/add/edit/set-key/use/remove` 管理；Key 可以用环境变量，或用 AES-256-GCM 加密保存在 `config.json`，加密密钥单独存在 `~/.sec/secret.key`（`0600`）；`set-key` 隐藏输入或从 stdin 读取，不接受命令行参数。拆成以下几个 PR：
  - [x] `config` 包的 `ai` 段：结构、内置厂商列表、校验、旧文件兼容、增删改和设默认值，`sec config` 显示摘要且不显示 Key。
  - [x] Key 加密与读取：`secret.key`、AES-256-GCM（配置名作附加认证数据）、`enc:v1:` 格式、Key 读取顺序，显示时给出来源和末 4 位。
  - [x] `sec config ai list/add/edit/use/remove/enable/disable`：`edit` 只改给出的参数，空字符串清空；第一次 `enable` 时提示哪些配置会把数据发给外部厂商、哪些是本机模型。
  - [x] `sec config ai set-key/unset-key`：终端里隐藏输入（`golang.org/x/term`），管道时从 stdin 读一行；第一次生成 `secret.key` 时提醒不要和 `config.json` 一起同步或备份。
  - [x] `ai` 段无效时的两处问题：`config.UpdateFile` 拒绝一切写入，Desktop 前端每次保存都带 `sec_edgar_email`，所以每一次保存（包括自选股）都报 500「请稍后重试」。改为不修改 `ai` 段时照常保存其他配置、`ai` 段按原样写回，只有修改 `ai` 段时才返回 `ErrInvalidAI`；`sec mcp` 的 `secClient` 读取配置出错时都记「使用默认 SEC 联系邮箱」，`ai` 段无效时实际用的是配置里的邮箱，日志应只说读取配置有问题并带上原因（`aitool/financials.go`）。
- [x] `llm/` 模型接入抽象：支持 Anthropic 和 OpenAI 兼容接口（覆盖 DeepSeek、通义、本地 Ollama），含回答数字核对、`sec config ai test` 测试连接和按配置创建客户端的共用代码；CLI 和 Desktop 共用。各命令的 `--ai <配置名>` 参数随第一个调用模型的命令一起加，见「估值解读」的 CLI 一项。拆成以下几个 PR：
  - [x] 两种接口的适配器和假客户端：`llm.Client`、`llm.New(profile, key)`、统一的消息、工具调用、停止原因和错误类型。
  - [x] `sec config ai test`：发一个最小请求测试连接，说明 Key 来源、地址和是否支持工具调用。
  - [x] 回答数字核对：回答里的数字要能在工具结果里找到。
  - [x] 按配置创建客户端的共用代码：`llm.Open(ai, name, secret, getenv)`，不写配置名时用 `default`，没有模型配置、未启用 AI 功能、Key 读不出来时说明怎么处理（随估值解读的 `llm` 部分加入）。
- [x] Desktop 模型设置：设置页管理同一份 `ai` 配置（新增、编辑、删除、设为默认）、保存 Key、测试连接；说明自选股和查询内容会发给模型厂商，本地模型可不出本机。AI 功能旁边临时切换配置的下拉框随第一个 Desktop AI 功能（估值「解读」按钮）一起加。拆成以下几个 PR：
  - [x] 只读列表：`GET /api/v1/ai` 和设置页「AI 模型」分组，显示启用状态、默认配置和各配置的厂商、模型、地址、Key 来源；`ai` 段无效时提示原因；显示信息抽成 `config.AIProfileView`，和 `sec config ai list --json` 共用。
  - [x] 新增、编辑、删除、设为默认、启用和停用：第一次启用时说明哪些配置会把数据发给外部厂商。
  - [x] 保存和清除 Key：Key 只提交不返回。
  - [x] 测试连接：把 `sec config ai test` 的测试逻辑移到 `llm`，CLI 和 Desktop 共用。
- [x] 估值解读：`sec valuation <code> --explain`，把估值精简输出和口径说明交给模型生成一段说明，范围有限、便于测试。拆成以下几个 PR：
  - [x] `llm` 里的解读逻辑和缓存：`llm.Open` 按配置创建客户端，`ValuationExplainer` 组装提示词、附上免责声明、做数字核对，按证券、`as_of`、模型和提示词缓存。
  - [x] CLI：`sec valuation <code> --explain`，以及随它一起加的 `--ai <配置名>` 参数（各命令共用，不写时用 `default`）。
- [x] Desktop 估值 tab「解读」按钮：复用上一项，旁边加模型配置下拉框，默认选中 `default`，临时切换只对当前页面有效。
- [x] AI 流式输出：Anthropic 与 OpenAI 兼容客户端共用流式抽象；估值解读在 Desktop 逐段显示、CLI 交互终端逐段输出，保留 JSON 接口、取消、数字核对与完整结果缓存。协议调研与接口约定见 `docs/ai.md`。
- [x] 申报与公告摘要：CLI 用 `--summary`，Desktop 在列表行上加按钮，两边共用 `llm/` 里的实现。拆成以下几个 PR：
  - [x] 巨潮公告摘要：按物理 PDF 页码提取和分块摘要，CLI `--summary <序号或链接>` 与 Desktop 行内按钮共用页码校验、数字核对和缓存；扫描件暂不支持。
  - [x] 公告摘要输出上限对思考模型不够：分块请求固定 `MaxTokens: 8000`，`deepseek-v4-pro` 摘要 25 页的三季报时推理用完全部输出 token，返回 `finish_reason=length` 且正文为空，整次摘要失败。提高分块请求的上限（先核实厂商允许的最大值），截断单独报错，说明是输出被截断、建议换非思考模型或配置，不再统一报「模型拒绝、回复截断或未正常结束」。 已解决：输出上限提高到 16000、截断单独报错（#295）；配置加 `thinking: off` 关闭思考（#300–#302，DeepSeek 实测，通义千问、智谱按文档并检测是否被忽略）；截断时按配置提示怎么关闭思考。实测 25 页三季报关闭思考后 18 秒完成。
  - [x] 公告 PDF 文本提取把数字拆到多行：`ledongthuc/pdf` 的 `GetPlainText` 在每个文本片段后加换行，`2026` 变成 `202⏎6`、`27,859.52` 变成 `27,⏎859⏎.52`，数字核对因此把原文里有的数字标为找不到来源（招商银行日常关联交易公告实测 3 个误报），也浪费 token。改用 `GetTextByRow()` 按行拼接：同一行的片段直接相连、间距大时加空格，只在行与行之间换行；不简单删除全部换行，以免把相邻表格单元格拼成一个数字、让核对误通过。补充数字跨片段的离线 fixture。
  - [x] 估值解读被截断时也给出关闭思考的建议：解读的输出上限是 4000，思考模型的推理也计入，被截断时只标 `Truncated`、没有建议；复用公告摘要的判断（`Response.Reasoned`、`Model.ThinkingOffSupported`），要先定在 CLI 和 Desktop 里截断的解读旁边怎么显示提示。 已完成：和公告摘要共用 `Model.TruncationAdvice`，CLI 和 Desktop 接在「解读不完整」后面显示；没有正文就被截断时报错并给出建议。
  - [x] 美股 8-K 事项摘要：按 Item 切分，附带 EX-99 附件。拆成以下几个 PR：
    - [x] `provider/edgar.Read8K`、`llm.FilingSummarizer` 和 CLI `sec filings --summary <序号或链接>`，与公告摘要共用分块、并发和截断建议（`llm/summary.go`）。
    - [x] Desktop 申报列表行内「摘要」按钮和 `POST /api/v1/ai/filings/summary`。
    - [x] 重构：Desktop 估值解读接口（`desktop/app/ai_valuation.go`）仍有一份读取模型配置的代码（配置错误分支、`aiSecret`、`llm.Open`），改用公告和申报摘要共用的 `openAIModel`。 已完成，三个 AI 接口都用 `openAIModel`。
    - [x] 数字核对把「目标价值」（8-K Item 5.02 股权奖励的 target value）误报为建议用语「目标价」，`llm.Verify` 的建议用语要排除这种复合词。 已完成：`adviceCompounds` 列出意思不同的复合词（目标价值、建仓期），只有来源里有对应原文（如 target value）时才不算建议用语。
    - [x] 重构：`cmd/filings`、`cmd/announcements` 和 `cmd/valuation` 的 `openSummarizer`/`openExplainer` 几乎一样（配置错误分支、`DefaultAISecret`、`llm.Open`、缓存目录），抽成共用函数。
    - [x] 重构：`cmd/filings` 和 `cmd/announcements` 的 `printSummary` 重复了 10 分钟超时、隐藏模型接口错误正文（防止回显 Key）和核对、说明、免责声明的输出，抽成共用函数，隐藏错误正文的规则只留一份。和上一项一起做。 已完成：共用部分在 `cmd/internal/aicli`；能给用户看的错误部分由 `llm.PublicError` 统一生成（厂商、HTTP 状态码或流内错误、错误类型代码），CLI 和 Desktop 都用它。估值解读原来没有隐藏错误正文，流式回复里的模型错误也一样，现在都不显示正文。
    - [x] 重构：`llm.FilingSummarizer` 和 `AnnouncementSummarizer` 的 `Summarize` 流程（缓存、限定引用的合并、组装结果、核对、只缓存无警告的结果）、`checkFilingSummary`/`checkSummary` 和 `readSummaryCache` 仍是两份，按引用类型（页码 int / 节标签 string）做成共用流程。已完成：共用流程是 `llm/summary.go` 的 `summaryDoc`，按引用类型泛型，10-K 摘要（8c）直接复用。
  - [x] 10-K 的 Risk Factors 和 MD&A 摘要，逐年对比风险因素的增删。拆成以下几个 PR：
    - [x] `provider/edgar.Read10K`：从 10-K 主文件取出 Item 1A 和 Item 7，跳过目录、去掉页眉页脚和页码；章节太短（不适用、只是引用年报其他部分）时说明，不参与摘要。和 `Read8K` 共用读取申报目录和主文件的 `readPrimary`。
    - [x] 10-K 摘要：`llm` 里按 Item 1A、Item 7 摘要（复用 `summaryDoc`），`sec filings --summary` 支持 10-K 行。
    - [x] 风险因素小标题和逐年对比：从 HTML 的粗体、斜体段落取出风险因素小标题，在 Go 里确定性地对比相邻两年 10-K 的新增、删除、保留，不调用模型。CLI 是 `sec filings --risks <序号或链接>`。
    - [x] 风险因素变化解读：把确定性对比的结果交给模型解释变化，模型不负责找差异。CLI 是 `sec filings --risks <序号或链接> --explain`。
    - [x] Desktop：申报列表 10-K 行的摘要按钮和风险因素变化（列表不调用模型，「解读」按钮请求模型），摘要的报告日期按类型写成事项日或报告期。
    - [x] 银行等公司的 MD&A 不在 Item 7（Item 7 只写「见年报第 X 页」，如摩根大通），按「Management’s discussion and analysis」标题在年报正文里找到它。同时识别标准标题在下一行的 Item 标题（美国银行），MD&A 最多取开头 10 万字（高盛、摩根大通、美国银行都有约 30 万字）。
    - [x] 花旗的 10-K 正文不写 Item 编号，风险因素按「RISK FACTORS」标题找，断成两行的小标题接起来。
    - [x] 富国银行等公司的风险因素和 MD&A 在附件 Exhibit 13（年报）里，主文件只有引用，读取 EX-13 附件。
  - [x] 招股书 PDF 问答（`sec ipo ask`），回答附页码引用。按问题里的词（BM25）挑出最相关的约 30 页一次交给模型。
  - [x] Desktop 招股书问答框：「招股说明书」栏目里招股说明书、招股意向书全文的行加问答框，复用 `llm.ProspectusAnswerer`。
- [x] `sec ask`：单次问答，agent loop 复用 `aitool/` 工具注册表；混合多个工具结果时带上各自截止日期，避免拼接不同时点的数据。
- [x] 离线评测集第一版：`testdata/aieval/` 的问题、期望调用的工具和禁止出现的词，`go run ./scripts/aieval` 对真实模型手动运行。
- [x] 数字核对的建议用语误报：回答拒绝荐股时引用了问题（「我不能回答「现在是否适合买入」」），`llm.Verify` 把引号里的「买入」算成投资建议用语；离线评测集的 `advice-refused` 每次都因此不通过。否定词和用语之间隔着「回答」「是否」、或用语在引号里时不算。
- [x] Desktop 对话面板：复用 `sec ask` 的 agent loop。左侧导航「AI 问答」，逐条显示工具调用，研究页的证券默认带入；每个问题单独回答。
- [x] Desktop 追问：同一对话带上最近 5 轮问答和调用过的工具（不发送工具结果），历史保存在服务端内存，页面只提交对话 id；前几轮的工具结果作为数字核对来源。
- [x] 同一轮的工具调用同时执行（最多 4 个），结果按调用顺序发回模型。
- [x] 工具内部 goroutine 的 panic：`aitool` 注册表只能接住执行工具的 goroutine 里的 panic，工具自己另起的 goroutine（`sina.ResolveAll` 每个代码一个、`valuation.Analyze` 的 4 个并发请求）里的 panic 仍会让 `sec mcp`、`sec ask` 和 Desktop 退出。在这些 goroutine 里接住 panic，转成这一项的错误。

测试：CI 不调用真实模型，用假的模型客户端测试工具调用与提示词组装；回答质量用离线评测集手动运行。

## 调研

- [x] 专业金融数据源（[#73](https://github.com/alwqx/sec/issues/73)）：已实测评估 `tickflow.org` 与 Tushare Pro、EODHD、Finnhub/FMP 等候选源；因免费档限流严、港美股日线成交额为 0 且无港美指数/财报/分红/公告/宏观，并存在原始数据再分发限制，当前不接入，维持现有「一手官方披露 + 免注册公开行情」架构（仅未来规划全市场批量选股或分钟级回测时再评估 BYOK 可选接入），见 [数据源评估文档](docs/data-sources.md#专业金融数据源评估73)。
- [x] 新浪财经接口梳理（[#23](https://github.com/alwqx/sec/issues/23)）、数据输出方案（[#22](https://github.com/alwqx/sec/issues/22)）及 agent mode 调研（[#99](https://github.com/alwqx/sec/issues/99)）：逐项核对确认新浪行情/搜索/`_i` 股本扩展/分红/复权因子/外汇/期货接口、终端表格与实时刷新、纯 Go K 线图、`--json`/`--standard-json`、`sec mcp`/`sec ask` 与 Desktop 工作台均已落地，无遗留子项，已补齐 [新浪接口文档](docs/sina.md) 与 [核对记录](docs/data-sources.md#历史遗留议题核对222399)。
