# sec mcp

`sec mcp` 通过 stdio 运行一个只读的 [MCP](https://modelcontextprotocol.io) server，让 Claude Code、Cursor、Codex 等 AI agent 直接调用 sec 的工具取数。模型由 agent 自己提供，sec 只提供工具，不需要配置模型或 API Key。设计背景见 [AI/LLM 接入设计](ai.md)。

和 [Agent Skill](agent-skill.md) 的区别：Skill 让 agent 运行 `sec ... --json` 命令并自己读输出；MCP 工具的输出是专门给模型精简过的格式，带截止日期和口径说明，不需要 agent 能运行 shell 命令。

## 配置

先确认 `sec` 在 `PATH` 里，`sec --version` 能运行。

**Claude Code**：

```bash
claude mcp add sec -- sec mcp
```

**Cursor**：在 `~/.cursor/mcp.json`（全局）或项目的 `.cursor/mcp.json` 里加：

```json
{
  "mcpServers": {
    "sec": { "command": "sec", "args": ["mcp"] }
  }
}
```

**Codex**：在 `~/.codex/config.toml` 里加：

```toml
[mcp_servers.sec]
command = "sec"
args = ["mcp"]
```

其他支持 stdio MCP server 的工具同理：命令是 `sec`，参数是 `mcp`。`sec` 不在 `PATH` 里时写完整路径。

## 工具

| 工具 | 说明 |
| --- | --- |
| `search_security` | 按代码、名称或拼音搜索 A 股、港股、美股、指数和基金，返回 `ex_code`、名称、市场和类型，最多 10 条 |
| `get_quote` | A 股、港股、美股和基金的最新行情，一次 1 到 5 只，代码或名称都可以 |
| `get_financials` | 一只 A 股、港股或美股最近 5 个年度或 8 个单季（港股只有年度）的营业收入、归母净利润、扣非净利润（仅 A 股）、毛利率、净利率、经营现金流、资产负债率及同比，港股另有 `ttm`；金额单位是亿，A 股来自东方财富，港股来自东方财富港股 F10 原币报表，美股来自 SEC EDGAR |
| `get_quality` | 一只 A 股或美国本土美股近 10 个财年的生意质量：逐年 ROE、ROA、权益乘数、资产负债率、毛利率、净利率（金融企业为成本收入比）、现金含量、资本支出和有息负债倍数，各项汇总与规则说明，1 元留存检验和增量 ROE，股本变化（按拆股、送转调整）与回购及当年 PE／PB 分位，带 `disclaimer`；传 `peers: true` 时另给同行业质量分位（中位数、排名、分位，不含逐家数据，最多 20 秒且按本次调用剩余的时间缩短，来不及时只返回本公司面板并在 `peers_note` 说明）；金额单位亿、股数单位亿股，比率保留 2 位小数、倍数 3 位；A 股回购方案只给条数（`shares.programs`），逐条方案（金额、股数、均价、进展）和同行逐家数据只在 `sec quality --json` 里，模型回答不能引用这些明细；港股和外国公司返回参数错误，口径见[质量面板](quality.md) |
| `get_owner_earnings` | 一只 A 股或美国本土美股近 3 个年报的所有者收益（归母净利润 + 折旧摊销 − 维持性资本支出，维持性资本支出以折旧摊销近似、不超过资本支出）和自由现金流及所用科目、3 年平均，盈利收益率／所有者收益率／FCF 收益率与 10 年期国债收益率的对照和利差，以及按收盘价反推的 5 年隐含增长率（反向 DCF）和所用现金基数、折现率、永续增长率，带 `disclaimer`；可传 `dcf_base`（owner、fcf）、`wacc_source`、`wacc`、`terminal_growth`（`wacc` 在 `wacc_source=treasury` 时只是回退值，但仍按 1 到 50 校验）；港股和外国公司返回参数错误，口径见[估值](valuation.md) |
| `get_portfolio_lookthrough` | 用户自选持仓（`sec watch position` 或 Desktop 自选页填了持仓股数的证券）的看透盈余：所有权比例 = 持仓股数 ÷ 当前总股本，乘以公司归母净利润和所有者收益，年报口径再拆成应占现金分红（税前）和应占留存；按 CNY、USD、HKD 原币分别小计持仓市值、覆盖率、组合 PE、盈利收益率、所有者收益率和分红比例，带 `disclaimer`。可传 `period`（annual、ttm）、`currency`（CNY、USD、HKD，同一观测日的 FRED H.10 汇率折算总计）、`tag`（只算带该能力圈标签的持仓）。金额单位是原币元，`company_net_profit_yi` 单位亿，比率单位 %；基金、外国公司 ADS 等未覆盖的持仓只计入市值，比率只用覆盖市值作分母；明细最多 30 只，单只取数超时只写原因；没有持仓时 `rows` 为空。只读，不修改自选，口径见[自选](watch.md)。**这是个人持仓数据：调用后持仓股数、持仓市值和应占盈余会交给 MCP 客户端及其背后的模型服务商**，其他工具只返回公开行情和披露数据 |
| `get_valuation` | 一只 A 股、港股或美股的 PE/PB/PS（港股不含 PS）当前值和历史分位、股息率、PEG、格雷厄姆数、同行业对比（仅 A 股）、DCF 每股价值（默认以所有者收益为现金基数）、反向 DCF 隐含增长率、收益率与国债收益率对照（`yields`，港股为 `null`）和规则汇总（`signals`、`assessment`），带 `disclaimer`；可传 DCF 参数，包括 `dcf_base`（owner、fcf、profit）和 `wacc_source`（fixed、treasury） |
| `list_filings` | 一只 A 股或港股在巨潮资讯的公告，或一只美股在 SEC EDGAR 的申报，从新到旧列出日期、标题和原文链接（美股另带申报类型），默认 10 条、最多 20 条，不含正文；A 股可按定期报告类型、美股可按申报类型筛选，港股公告没有类别 |
| `simulate_holding` | 模拟投资（持有模拟）：`date` 买入一只沪深 A 股个股、沪深 ETF/LOF、美股个股或港股（`shares` 整手股数或 `cash` 投入现金，至少给一个）后一直持有到 `end`，按不复权日线加逐笔权益事件（现金分红、送股、转增、拆合股）记账；入参和 `sec simulate` 一致（`code`、`date`、`end`、`shares`、`cash`、`price`、`reinvest`、`tax`），费率用默认值。只返回 `summary`（总投入、期末资产、总收益、年化、最大回撤、累计分红、持仓市值变化、股数变化、成本股息率、期末卖出净额）、`years`（最多最近 20 年）、`reference`（同区间等比复权的买入持有收益，用来解释配股、实物分派等没有计入的除权造成的差距，取不到时为 `null`）和 `warnings`，不返回每日曲线和流水；金额是证券计价币种（`currency`：CNY、USD、HKD），不换算汇率；`notes` 写明口径、税制和币种，带 `disclaimer`，口径见[模拟投资](simulate.md) |
| `get_kline_summary` | 一只沪深、港股或美股证券的 K 线摘要：区间涨跌幅、最高最低、最大回撤、MA5/MA20/MA60、平均成交量和成交额，加最近 20 根 K 线；默认等比前复权日线、最近 1 年 |
| `align_cross_asset` | 跨资产联合观察：把宏观序列与股票、纽约 12:00 汇率、上海金交所黄金白银、美债收益率对齐到第一个资产（锚）的交易日，按绝对时刻取当时已知的最新值；宏观按公布时点生效，公布日未知的不参与对齐并说明原因；返回最近 20 行和各宏观序列最近 8 期公布时点、生效日，宏观值不是 point-in-time 版本，见 [跨资产文档](cross-asset.md) |
| `compare_cn_us_macro` | 中美同类宏观指标并排对照：两侧最新值、前值、近期变化和每组的口径差异说明；`comparable` 为 `false` 的配对没有 `spread`，不要计算中美差值或比较高低；可比配对的 `spread` 是后端按同一所属期算出的中国减美国差值。可传 `pair` 只看一组 |
| `get_macro_series` | 一个中国或美国宏观指标（和 Desktop 宏观页同一份目录）最近 12 期的观测和各序列口径：单位、季调、价格基准、官方值还是计算值；可按 `begin`、`end` 查更早的区间，按 `series` 筛选序列 |

## 输出格式

每个工具都返回同一个信封，序列化成一段 JSON 文本：

```json
{
  "schema_version": "1",
  "tool": "get_quote",
  "as_of": "2026-11-06",
  "source": "新浪财经行情",
  "notes": [],
  "data": { "quotes": [ ... ], "missing": [] }
}
```

| 字段 | 说明 |
| --- | --- |
| `schema_version` | 信封和 `data` 的格式版本。删除、重命名字段或改变含义时加 1，新增字段不变 |
| `as_of` | 数据本身的截止日期（交易日、报告期或统计期），不是查询时间。数据不是同一个时点时省略，以 `data` 里各条的日期为准，比如同时查 A 股和美股 |
| `source` | 数据来源 |
| `notes` | 口径说明、推导说明、截短说明，回答时应保留；没有时是空数组 |
| `disclaimer` | 结果自带的免责声明，没有时省略 |
| `data` | 工具自己的数据，`null` 表示缺失或不适用，不是 0 |

工具出错时返回 `isError: true` 的结果，文本是中文原因：参数错误（比如一次超过 5 只，或者给出的代码全都找不到）提示怎么改，上游失败或超时说明哪一步失败；工具 panic 时返回「<工具名> 执行出错」，工具内部并发请求 panic 时转为该子任务的错误，server 都不退出（见 [AI 文档](ai.md)）。以 `get_quote` 为例，部分证券查不到不算出错，列在 `data.missing` 里；几个输入搜到同一只证券时合并为一条，并在 `notes` 里说明；基金净值没有成交，`volume`、`amount` 是 `null`。`search_security` 没有匹配时不算出错，返回空的 `results` 并在 `notes` 里提示换关键字；结果超过 10 条时截短，`total` 是新浪返回的条数（接口最多约 50 条，不是匹配总数）。`market` 是 `sse`、`szse`、`bse`、`hk`、`us` 或 `fund`，基金不区分场内场外。`get_kline_summary` 默认等比前复权（`fq=ratio`，用新浪复权因子按比例调整，见[复权口径](adjust.md)），`qfq` 是和东方财富网站一致的按金额前复权；东方财富失败时不复权行情和沪深股票的等比复权行情改用新浪备用数据并在 `notes` 里说明，`qfq`、`hfq` 以及沪深基金、美股等按金额调整因子的等比复权要用东方财富核对、没有备用数据，提示可改用 `bfq`；没指定 `fq` 时，等比复权做不了（新浪没有复权因子，如港股 ETF、港股指数；新浪复权因子接口失败；因子和东方财富对不上）改用 `qfq` 并在 `notes` 里说明，指定 `fq=ratio` 时返回参数错误，提示改用 `bfq` 或 `qfq`；不支持北交所和场外基金。`get_financials` 的同比在上年同期缺失或 ≤ 0 时是 `null`；美股读取 `sec config` 里的 SEC 联系邮箱，按 IFRS 申报的外国公司没有季度数据，`period=halfyear` 返回在 6-K 里提交中报的 IFRS 公司（比如汇丰、联合利华）最近 6 个半年（label 如 FY2025H1，H2 没有直接申报数时用全年减上半年推算，同比和上年同一半年比较），US GAAP 公司、没有完整中报的 IFRS 公司、A 股和港股用 `halfyear` 都是参数错误，转用 IFRS 之前的 US GAAP 年报（比如丰田 FY2019 及以前）接在后面，各期 `standard` 标注会计准则，跨准则的同比为 `null` 并在 `notes` 里说明；港股用列报币种（`currency`）和港股的会计准则名称（如国际会计准则、香港会计准则），营业收入是营运收入（银行、保险是经营收入总额），没有扣非净利润，`period=quarter` 是参数错误，最新一期不是年报时 `ttm` 是最近十二个月（没有同比，资产负债率为 `null`），`as_of` 是 TTM 的截止日。`get_valuation` 和 `sec valuation` 一样，纯数字代码依次试所有沪深北结果（`000001` 是上证指数也是平安银行）；不返回逐日序列、按历史倍数推算的情景价格和同行业逐家数据；外国公司（IFRS、以 ADS 上市等）返回参数错误。`list_filings` 的 `category` 只用于 A 股、`forms` 只用于美股，用错市场是参数错误（港股传 `category` 也是）；A 股和港股结果带 `total`（巨潮资讯符合条件的公告总数）；纯数字代码同样跳过指数，`000001` 查的是平安银行。`get_macro_series` 复用 `sec macro <region> <command> --standard-json`，`indicator` 是 `cn.cpi`、`us.treasury` 这样的「地区.命令」；`rows` 从新到旧，`values` 和 `series` 一一对应；最新几期所有序列都还没公布时省略并在 `notes` 里说明；一个指标超过 8 个序列（如社会融资规模、美国国债发行）时只返回前 8 个，`notes` 里列出可用于 `series` 筛选的其他序列；口径说明和观测备注去掉链接、去重后放进 `notes`。

server 连接时会给模型一段使用规则（只用工具返回的数字、保留口径说明和日期、不给投资建议），见 `cmd/mcp/mcp.go` 的 `instructions`。

## 日志与排查

stdout 只给 MCP 协议用，日志写到 stderr，默认只记警告和错误；`sec mcp -D` 输出调试日志。单次工具调用 30 秒超时。美股的 SEC XBRL 数据按公司缓存 10 分钟（最多 20 家），同一家公司先查年度再查季度时不重新下载。

仓库里的 `scripts/mcp-smoke.py` 只用 Python 标准库，按 JSON-RPC 走一遍握手、列出工具和调用，不需要 npm：

```bash
go build -o sec . && scripts/mcp-smoke.py ./sec        # 每个工具用示例参数和空参数各调用一次，检查信封格式和大小
scripts/mcp-smoke.py ./sec --call get_quote '{"codes": ["600519", "$AAPL"]}'   # 只调用一个工具，打印完整结果
```

有失败时退出 1。它需要联网，只在本地手动运行，不进 CI。

用官方的 Inspector 可以在网页里手动列出和调用工具：

```bash
npx @modelcontextprotocol/inspector sec mcp
```

## 添加工具

工具都在 [`aitool/`](../aitool) 包里，`sec mcp` 和以后的 `sec ask`、Desktop 对话共用。这个包不能依赖 `cmd/`、`desktop/` 和任何 MCP 或模型 SDK；MCP 的适配只在 `cmd/mcp`。以 `get_quote`（[`aitool/quote.go`](../aitool/quote.go)）为例，新增一个工具：

1. **新建文件** `aitool/<名字>.go`，写一个返回 `Tool` 的函数，比如 `ValuationTool()`：
   - `Name`：英文 snake_case，以动词开头，比如 `get_valuation`、`list_filings`。
   - `Description`：中文，写清楚做什么、什么时候用、返回什么、有什么限制。模型靠它决定调用哪个工具。
   - `InputSchema`：参数的 JSON Schema，顶层是 `object`，写 `required` 和 `"additionalProperties": false`，每个参数带 `description` 和示例写法。
   - `Call`：实现。
2. **解析参数**：用 `Decode(input, &in)`，它拒绝不认识的字段。必填项、取值范围自己检查，不合法时返回 `Inputf(...)`，说明怎么改。
3. **取数**：调用现有的 provider 或计算包（如 `valuation.Analyze`），不要调用 `cmd/` 里的函数；需要的逻辑在 `cmd/` 里时，先把它挪到 provider 或业务包。上游失败返回普通 `error`，写清楚哪一步失败。
4. **精简输出**：`data` 只放回答问题需要的字段，不要原样转发 `--json` 的结构。
   - 每个结果控制在 4 KB 左右：长历史只保留最近几期，或给出区间统计（首尾、最高最低、均值、分位）；截短了就在 `notes` 里写明。
   - 同比、变化量、分位等派生值在 Go 里算好并四舍五入，不让模型自己算。
   - 缺失的值用指针表示 `null`，不用 0。
5. **填写信封**：用 `NewResult(name, source, data)`；设置 `AsOf`；把非空的 `*_note`、推导说明和截短说明放进 `Notes`；估值等自带免责声明的放进 `Disclaimer`。
6. **注册**：在 `aitool.go` 的 `Default()` 里加上新工具。数据只能从 `cmd/` 拿到时（比如宏观命令），像 `get_macro_series` 一样在 `aitool` 里定义接口（`MacroSource`），由 `cmd/` 实现（`macro.AISource()`），调用方传给 `Default`。
7. **测试**：在 `aitool/<名字>_test.go` 里用 `gock` 模拟上游，覆盖正常结果、`notes`、`as_of`、参数错误和上游失败；`cmd/mcp` 的测试会自动检查新工具能被列出。再在 `scripts/mcp-smoke.py` 的 `SAMPLES` 里加一条示例参数，用真实数据跑一遍，看输出大小和内容。
8. **文档**：在上面的工具表里加一行，CHANGELOG 加一条。
