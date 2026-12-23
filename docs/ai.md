# AI/LLM 接入设计

本文记录 sec 接入大模型的设计和拆分，以及已实现的接口约定。实现进度见 [TODO](../TODO.md) 的 AI/LLM 部分，每一步一个 PR。

## 目标与边界

sec 已经能从官方和公开数据源算出行情、财报、估值和宏观数据，缺的是「把多个结果串起来、用人话解释」。接入大模型只补这一层：

- **数字只来自 sec**：所有数值、同比、变化量和估值都由 Go 代码算好交给模型，模型只负责选择调用哪些工具、串联结果和解释，不自己计算、不估算、不补全缺失值。
- **口径原样保留**：推导标记 `*`、以 `_note` 结尾的说明（`source_note`、`shares_note`、`dividends_note`、`peers_note` 等）和数据截止日期原样交给模型，回答里必须保留。`null` 表示上游缺失或不适用，不能说成 0。
- **不给买卖建议**：只解释数据，不说买入、卖出、持有、目标价或仓位（国内证券投资咨询需持牌）。估值的 `assessment`（偏低区间、合理区间、偏高区间）是规则机械判定，回答里要说明这一点，并带上 `disclaimer`。
- **CLI 和 Desktop 都支持**：模型配置、提示词、数字核对和 agent loop 两边共用，同一个功能在 CLI 和 Desktop 上行为一致。`sec mcp` 另外给 Claude Code、Cursor 等外部 agent 使用，不需要配置模型。

不做：自动交易、定时自主运行的 agent、embedding 向量库、把模型输出写回 sec 的数据或缓存（摘要缓存除外，见下文）。

## 整体结构

```mermaid
flowchart TB
    agent["外部 agent<br/>Claude Code、Cursor"]

    subgraph entry["入口"]
        mcp["sec mcp<br/>stdio MCP server"]
        cli["sec CLI<br/>valuation --explain<br/>announcements / filings --summary<br/>sec ipo ask、sec ask"]
        desktop["sec Desktop<br/>估值「解读」、申报摘要<br/>招股书问答、对话面板"]
    end

    subgraph shared["共用包（跨平台，不依赖 cmd/、desktop/）"]
        llm["llm/<br/>模型抽象、提示词<br/>agent loop、数字核对"]
        aitool["aitool/<br/>只读工具注册表<br/>精简输出格式"]
        config["config/<br/>~/.sec/config.json 的 ai 段<br/>多个模型配置、Key 加密保存"]
    end

    data["valuation/ financials/ usstock/ provider/*<br/>现有的确定性计算和数据源"]
    vendors["模型厂商<br/>Anthropic、OpenAI 兼容接口<br/>DeepSeek、通义、本地 Ollama"]

    agent --> mcp
    mcp --> aitool
    cli --> llm
    desktop --> llm
    cli --> config
    desktop --> config
    llm --> aitool
    llm --> config
    llm --> vendors
    aitool --> data
```

`sec mcp` 不经过 `llm/`，也不读模型配置：模型由外部 agent 自己提供，sec 只提供工具。

新增两个跨平台包，都放在仓库根目录，和 `valuation/`、`financials/` 同级：

- **`aitool/`**：工具注册表和精简输出格式。只依赖现有的业务包和 provider，不依赖 `cmd/`、`desktop/` 和任何模型 SDK。`sec mcp`、`sec ask` 和 Desktop 对话都从这里取工具。
- **`llm/`**：模型接入抽象、提示词组装、agent loop 和数字核对，CLI 和 Desktop 共用。

模型配置放在已有的 `config/` 包（`~/.sec/config.json`），不新建配置文件。

`cmd/` 和 `desktop/` 只做入口：参数解析和终端输出、HTTP 接口和界面。凡是两边共用或要在 Linux CI 上测的逻辑（工具输出、提示词组装、agent loop、数字核对）都放在 `aitool/` 和 `llm/` 里，`desktop/` 只放接口和界面，不放这些逻辑。

## 工具注册表（aitool）

### 接口

```go
// Tool 是一个只读工具，参数和返回都是 JSON。
type Tool struct {
	Name        string          // 英文 snake_case，如 get_valuation
	Description string          // 给模型看的中文说明：做什么、什么时候用、返回什么
	InputSchema json.RawMessage // JSON Schema，MCP 和模型 tool use 共用
	Call        func(ctx context.Context, input json.RawMessage) (*Result, error)
}

// Registry 按名字查找工具，顺序固定，便于测试和生成文档。
type Registry struct{ ... }

func Default(macro MacroSource) *Registry // 第一批 7 类工具；宏观数据由 cmd/macro 注入，见 sec mcp 文档
```

工具全部只读：不改自选、不写配置、不下载文件。参数错误返回带中文说明的 error，上游失败返回 error 并写日志；MCP 和对话都把 error 文本原样交给模型，让它告诉用户哪一步失败了，不让它猜数据。

### 精简输出格式

`--json` 的结构面向脚本，字段多、历史长（10 年财报、几百根 K 线），直接交给模型既费 token，又容易让模型自己去算同比。工具输出另定一个带版本号的信封，不直接暴露 `--json` 的结构（[JSON 输出约定](json.md) 里已经说明）：

```json
{
  "schema_version": "1",
  "tool": "get_valuation",
  "subject": {"code": "SH600519", "name": "贵州茅台", "currency": "CNY"},
  "as_of": "2026-11-05",
  "source": "东方财富估值、业绩报表；新浪行情",
  "notes": ["PE、PB 历史分位按近 10 年日数据计算", "股息率用最近一个完整财年的现金分红"],
  "disclaimer": "估值结果由规则和假设机械计算，不构成投资建议。",
  "data": { ... }
}
```

- `as_of` 是数据本身的截止日期（交易日、报告期或统计期），不是查询时间。同一个结果里有多个时点（比如价格是今天、财报是上季度）时，`data` 里对应的部分各带自己的日期。
- `notes` 汇总所有非空的 `*_note` 和推导说明；带 `*` 的推导值在 `data` 里用 `"derived": true` 标出，不靠字符串里的星号。
- 派生值在工具里算好：同比、环比、区间涨跌幅、最大回撤、历史分位等，模型只需引用。
- 每个工具有输出预算（目标 4 KB 以内），超出时截短历史并在 `notes` 里写明截了什么。

### 第一批工具

| 工具 | 复用 | 输出要点 |
| --- | --- | --- |
| `search_security` | `provider/sina` 搜索 | 代码、名称、市场、证券类型，最多 10 条 |
| `get_quote` | `cmd/quote` 用到的行情 provider | 最新价、涨跌幅、成交额、时间和时区；基金净值标明 `nav` |
| `get_kline_summary` | `provider/eastmoney` K 线（失败时新浪日线），默认等比前复权另用 `provider/sina` 复权因子（见[复权口径](adjust.md)） | 区间首尾价、涨跌幅、最高最低、最大回撤、均线、平均成交额，加最近 20 根 K 线；不返回全部 K 线 |
| `get_financials` | `financials/`（A 股）、`financials.FromSEC`（美股） | 最近 5 个年度（或 8 个季度）的营收、净利润、毛利率、ROE、经营现金流等关键项及同比；A 股和美股统一成同一结构 |
| `get_valuation` | `valuation.Analyze` | PE/PB/PS 及历史分位、股息率、PEG、DCF 情景（含反向 DCF 隐含增长率）、`yields`（盈利收益率、所有者收益率、FCF 收益率与 10 年期国债收益率对照）、`signals` 和 `assessment`、全部 `_note`、`disclaimer` |
| `get_quality` | `quality.Analyze`、`quality.LoadPeers` | 近 10 年逐年主要质量指标（比率 2 位小数、倍数 3 位、金额换成亿）、`summaries`（每项带 `rule`、`note`）、`retention`（1 元留存检验）、`shares`（股本变化与回购，不含回购方案明细）、`peers`（传 `peers=true` 时的行业分位汇总，不含逐家数据，最多 20 秒且不超过本次调用剩余时间减 2 秒）、`notes`、`disclaimer`；约 12 KB，只给到完整面板的一半 |
| `get_owner_earnings` | `valuation.Analyze` 的 DCF 与 `yields` | 近 3 个年报的所有者收益、自由现金流及所用科目和 3 年平均，收益率与国债收益率对照，反向 DCF 隐含增长率及其假设；约 2.5 KB，港股返回参数错误 |
| `get_portfolio_lookthrough` | `watchlist.Default` + `lookthrough.Load`（与 `sec watch earnings` 相同） | 自选持仓（填了持仓股数的证券）的看透盈余：逐只应占净利润、应占分红与留存、应占所有者收益（金额是原币元，公司净利润是亿），分币种小计的持仓市值、覆盖率、组合 PE、盈利收益率、所有者收益率、分红比例，可选同源汇率折算总计；明细最多 30 只，每只取数不超过 25 秒且给本次调用留 4 秒，超时的持仓只写原因；没有持仓时 `rows` 为空。只读，不改自选。**会把用户的持仓股数、持仓市值和应占盈余作为工具结果发给所配置的模型服务商**（`sec ask`、Desktop 对话），不想发送时不要问持仓相关的问题，或不填持仓股数 |
| `list_filings` | `provider/cninfo` 公告、`provider/edgar` 申报 | 标题、类型、日期、链接，最多 20 条；不含正文 |
| `simulate_holding` | `holding.Simulate`（与 `sec simulate` 相同） | 持有模拟的汇总、逐年明细（最多 20 年）、等比复权对照和数据核对提示；不含每日曲线和流水，约 4 KB；`notes` 写明不复权加逐笔事件的口径、税制和币种 |
| `align_cross_asset` | `crossasset.Align` + `cmd/macro.CrossAsset` | 宏观按公布时点对齐到锚资产交易日的最近 20 行、每条宏观序列最近 8 期的公布时点与生效日、排除原因、市场时区与日历说明；宏观值标 `point_in_time: false` |
| `compare_cn_us_macro` | `macrodata.ComparisonPairs` + `cmd/macro.Compare` | 每组配对的口径差异说明、可比标记、两侧摘要；只有可比配对有后端计算的中美差值 |
| `get_macro_series` | `provider/macrodata` 统一导出 | 按 `series` 的口径说明（频率、季调、价格基准）+ 最近 12 期观测；同比用官方值或标明是计算值 |

宏观指标很多，`get_macro_series` 用一个 `indicator` 参数加枚举，枚举从 Desktop 宏观页已有的目录生成，不为每个指标单独建工具。

## sec mcp

- 命令：`sec mcp`，stdio 传输，只暴露 `aitool.Default(macro.AISource())` 里的工具，不暴露 resources 和 prompts。
- stdout 只给 MCP 协议用：日志一律写 stderr，任何 `fmt.Print` 都不能走到 stdout。
- 实现优先用官方 Go SDK（`github.com/modelcontextprotocol/go-sdk`），新增依赖在该 PR 里评估；如果不合适再手写 JSON-RPC。
- 每次工具调用设超时（默认 30 秒，和 Desktop 的美股接口一致），复用现有的 HTTP 重试和缓存。
- 文档 `docs/mcp.md` 给出 Claude Code、Cursor 的配置示例，并说明输出格式和版本。

## 模型接入（llm）

### 抽象

```go
type Client interface {
	// Chat 发一轮请求，返回文本或工具调用。
	Chat(ctx context.Context, req Request) (*Response, error)
}

type Request struct {
	System    string
	Messages  []Message
	Tools     []Tool // 名字、说明、InputSchema，由调用方从 aitool 注册表换过来
	MaxTokens int    // 0 表示 16000
}
```

`llm.New(profile, key)` 按模型配置的实际协议创建客户端，`key` 来自 `config.AIConfig.ResolveKey`；不是本机模型、也不是自定义厂商（自建网关可能不需要认证）时没有 Key 直接报 `llm.ErrMissingKey`，和设错了 Key 的 401 区分开。接口地址在 `base_url` 的路径后面拼接，保留查询参数（如 `?api-version=`）。两个实现，都用 `net/http` 直接调用（`utils.MakeRequest`，POST 不自动重试），不引入厂商 SDK，依赖保持最少（实现见 `llm/`）：

- **Anthropic**：`POST {base_url}/v1/messages`，`x-api-key` 和 `anthropic-version: 2026-10-21`，原生 tool use；不发送 `temperature`、`top_p`、`top_k`（这个版本会拒绝）。助手消息的原始内容块（含 `thinking` 块和签名）原样发回，不重新拼装：thinking 块绑定了对话，改动会被拒绝或丢失推理；调用方改了回复的文字或工具调用时按改过的内容重新拼装（不再带 thinking 块），回复内容为空时不保存；原始内容只发回给产生它的厂商，换到别家的 Anthropic 兼容接口时重新拼装（thinking 签名对不上）。`base_url` 已经以 `/v1` 结尾时只加 `/messages`。
- **OpenAI 兼容**：`POST {base_url}/chat/completions` + function calling，覆盖 OpenAI、DeepSeek、通义千问、Kimi、智谱和本地 Ollama。按厂商处理差异：OpenAI 用 `max_completion_tokens`（新模型不接受 `max_tokens`），其他用 `max_tokens`；没有 Key 时不发 `Authorization`；部分本机模型调用工具时 `finish_reason` 仍是 `stop`、不给调用 id，以是否有工具调用为准、随机补 id；DeepSeek、Kimi 等返回的 `reasoning_content` 原样发回给产生它的厂商（DeepSeek 要求请求带工具时发回之前所有助手消息的推理内容，否则返回 400；Kimi 要求原样保留每条助手消息的推理内容），不发给别的厂商；回复的 `content` 是内容块数组时按顺序拼接文字；不合法的工具参数保留成字符串，交给参数校验报错让模型修正，发回时 Anthropic 发空对象、OpenAI 兼容接口发原来的字符串。
- 停止原因统一成 `end`、`max_tokens`、`tool_use`、`refusal`、`other`，原始值另外保留。接口错误统一成 `llm.APIError`（状态码、厂商错误类型和信息、`Retry-After`），`Retryable()` 区分限流、超时、5xx 和参数、认证错误；`llm.IsRetryable(ctx, err)` 把网络超时、连接被重置或中断也算可重试，连接被拒绝、证书错误、域名找不到不算，调用方取消后也不算；`Retry-After` 支持秒数、HTTP 日期和 `retry-after-ms`；错误里不含 Key。没有文字、工具调用和工具结果的消息在本地报错，说明是第几条；没有参数 Schema 的工具发空的 object。
- `llm.Fake` 按顺序返回预设回复并记下请求，CI 用它测试，不调用真实模型。

不支持工具调用的模型只能用解读和摘要，不能用 `sec ask` 和对话面板，CLI 报错和设置页都给出提示。

### 流式输出（2026-11-10 调研与实现方案）

流式输出优先用于已实现的估值解读，沿用 Anthropic Messages 和 OpenAI Chat Completions。保留 `Client.Chat` 及完整 JSON 输出，增加可选的 `ChatStream(ctx, req, emit)`：持续发送正文增量，同时组装最终 `Response`，让提示词、数字核对、缓存和未来工具循环共用。

协议依据：

- [OpenAI 流式事件](https://developers.openai.com/api/reference/resources/chat/subresources/completions/streaming-events)：`stream: true` 后从 `choices[].delta` 取增量，正文与工具参数分别拼接，以 `[DONE]` 结束。请求 `stream_options.include_usage` 时，最后可能有 `choices: []` 的统计包，不是空回复错误。
- [Anthropic 流式协议](https://platform.claude.com/docs/en/build-with-claude/streaming)：按 `message_start`、内容块 start/delta/stop、`message_delta`、`message_stop` 组装消息；`message_delta.usage` 是累计值，不能逐包相加。处理 `ping` 和流内 `error`，保留 thinking、signature 和工具参数分片，正文与推理内容分离。
- [DeepSeek](https://api-docs.deepseek.com/api/create-chat-completion/) 的用量可能放在最后一个内容块，而不是独立的空 choices 包；[通义](https://help.aliyun.com/zh/model-studio/stream) 的部分模型只支持流式调用；[Ollama](https://docs.ollama.com/api/openai-compatibility) 也支持 OpenAI 兼容流式接口。自定义网关仍需单独验证，不能假设兼容所有扩展参数。

Desktop 继续使用 `POST /api/v1/ai/valuation`，请求 `Accept: text/event-stream` 时返回 SSE，否则保留 JSON。前端用 `fetch`、`ReadableStream` 和 UTF-8 增量解码读取 POST 响应；原生 `EventSource` 不支持当前的 JSON POST 请求体。参考 [Fetch 流式读取](https://developer.mozilla.org/en-US/docs/Web/API/Fetch_API/Using_Fetch) 和 [SSE 格式](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events/Using_server-sent_events)。

应用层事件不直接暴露厂商协议：`status` 表示取数、生成、核对阶段，`meta` 携带证券、模型配置、数据截止日期和免责声明，`delta` 追加正文，`done` 返回完整 `Explanation`，`error` 是脱敏后的失败终态。`done` 与 `error` 二选一，连接提前结束不能当成成功。Go 服务每次输出后调用 `http.ResponseController.Flush`；取数逻辑与 HTTP 错误输出分离，避免开始 SSE 后再写普通 JSON 错误。

正确性约束：

- 生成中的正文是尚未完成核对的草稿；免责声明先显示，完整回答后执行 `Verify` 并用最终结果替换草稿。只有上游正常完成且未截断的结果才缓存，取消或异常断流不缓存半篇回答；缓存命中直接返回完整结果。
- SSE 解析处理 UTF-8 字符、半行、跨网络块事件、CRLF、多行 data 和心跳，明确限制事件和总响应大小，不能按一次网络 read 解析一次 JSON。
- 鉴权、输入和配置错误在流开始前返回 HTTP 错误；取数和模型错误发生在流开始后，以 `error` 事件结束，事件内携带对应 `status`。模型原始错误正文不返回 Desktop 客户端，不输出 Key 或推理内容；CLI 和 Desktop 只显示 `llm.PublicError` 给出的厂商、HTTP 状态码或流内错误和错误类型代码（如 `insufficient_quota`），类型不是代码格式时也不显示。流式 POST 不自动重发，避免重复内容和额外调用。
- 沿用 `AbortController → request context → 模型请求` 的取消链；写出或 Flush 失败时终止上游。保留明确的总超时，心跳不延长总超时。取估值和模型首段输出前的耗时仍存在，通过阶段状态展示。
- CLI 的终端正文可以流式显示，管道及 `--json` 继续返回完整结果；连接测试保持完整结果输出。

实现按以下顺序分层，便于审查：公共 SSE 解析及 OpenAI 兼容客户端 → Anthropic 客户端 → 共享估值解读和 Desktop 端到端 → CLI 终端。每层使用假服务测试，不调用真实模型。验收覆盖上游尚未结束时已经收到首段正文、取消、流内错误、缺少结束标记、用量统计、工具参数分片、最终核对及缓存。

实现入口为 `llm.StreamingClient.ChatStream` 和 `ValuationExplainer.ExplainStream`。SSE 单事件最多 1 MiB，模型和应用流总量最多 16 MiB；服务每 15 秒发送注释心跳，单次写出最多等待 15 秒，取估值最多 20 秒（美股 40 秒）、模型最多 5 分钟。自定义 OpenAI 网关不附加 `stream_options`；其他 OpenAI 兼容厂商请求 `include_usage`，均兼容统计跟随最后一段正文返回。

Desktop 请求示例（正式应用仍需原有 cookie 鉴权及同源校验）：

```http
POST /api/v1/ai/valuation
Content-Type: application/json
Accept: text/event-stream

{"code":"SH600036","profile":"deepseek"}
```

事件的 JSON 数据分别是：`status` / `delta` 为 `{"text":"…"}`，`meta` 为 `ex_code`、`name`、`as_of`、`model`、`profile`、`disclaimer`、`cached`，`done` 为原 JSON 接口的完整 `Explanation`，`error` 为 `{"message":"…","status":502}`。缓存命中不发送虚构的正文增量，直接发送 `meta` 和 `done`；前端只把 `done` 当作成功，保留断流前草稿并标明未完成核对。CLI 直接连接终端时自动流式输出，重定向、管道和 `--json` 保持原输出方式；暂不增加自动降级，网关不支持 SSE 时明确报错。

### 配置与密钥

CLI 和 Desktop 共用一份配置，在任意一边设置后另一边直接可用。

| 配置 | 存放位置 |
| --- | --- |
| 是否启用、默认配置、各个模型配置 | `~/.sec/config.json` 新增的 `ai` 段，和 `sec_edgar_email` 同一个文件，沿用现有的文件锁 |
| API Key | 每个配置各自一个：环境变量，或 `config.json` 里加密保存的 Key |
| 加密密钥 | `~/.sec/secret.key`，首次保存 Key 时生成，和 `config.json` 分开存放，所有配置共用 |

`config.json` 的 `ai` 段可以保存多个模型配置，每个配置写明厂商、模型和 Key，协议和地址默认用厂商的官方设置，切换时只改 `default` 或临时指定，不用改别的字段：

```json
{
  "sec_edgar_email": "you@example.com",
  "ai": {
    "enabled": true,
    "default": "claude",
    "profiles": {
      "claude": {
        "provider": "anthropic",
        "model": "claude-sonnet-5-5",
        "api_key": "enc:v1:3q2+7w...（base64）"
      },
      "ds": {
        "provider": "deepseek",
        "model": "deepseek-chat",
        "api_key": "enc:v1:9xk2Lm...（base64）"
      },
      "local": {
        "provider": "ollama",
        "model": "qwen3"
      },
      "gw": {
        "provider": "custom",
        "api": "openai",
        "base_url": "https://llm.corp.example/v1",
        "model": "x",
        "api_key_env": "CORP_LLM_KEY"
      }
    }
  }
}
```

- `profiles` 是以配置名为键的对象，名字天然唯一，命令里直接用名字引用。名字只能用小写字母、数字和 `-`，以字母或数字开头，最长 32 个字符。Desktop 下拉框按名字排序显示。
- `default` 是不指定时使用的配置，必须是 `profiles` 里存在的名字。
- `provider` 是模型厂商，必填，只能从内置列表里选（`config.AIProviders`），列表给出每个厂商的显示名、默认协议、官方地址和默认环境变量：

  | `provider` | 厂商 | 默认 `api` | 官方地址 | 默认环境变量 |
  | --- | --- | --- | --- | --- |
  | `anthropic` | Anthropic | `anthropic` | `https://api.anthropic.com` | `ANTHROPIC_API_KEY` |
  | `openai` | OpenAI | `openai` | `https://api.openai.com/v1` | `OPENAI_API_KEY` |
  | `deepseek` | DeepSeek | `openai` | `https://api.deepseek.com` | `DEEPSEEK_API_KEY` |
  | `qwen` | 通义千问（阿里云百炼） | `openai` | `https://dashscope.aliyuncs.com/compatible-mode/v1` | `DASHSCOPE_API_KEY` |
  | `moonshot` | 月之暗面 Kimi | `openai` | `https://api.moonshot.cn/v1` | `MOONSHOT_API_KEY` |
  | `zhipu` | 智谱 GLM | `openai` | `https://open.bigmodel.cn/api/paas/v4` | `ZAI_API_KEY` |
  | `ollama` | Ollama（本地） | `openai` | `http://localhost:11434/v1` | 无 |
  | `custom` | 自定义（自建网关、代理等） | 必填 | 必填 | 无 |

  通义千问和 Kimi 分中国和国际两个区域，Key 只能在签发它的区域使用，默认是中国区域，国际区域的 Key 要填 `base_url`。其他厂商用 `custom`。厂商列表用于默认值、隐私提示和以后 `llm/` 里各厂商的差异处理，列表外的值是无效配置，不猜测。
- `api` 是接口协议：`anthropic`（Messages API）或 `openai`（OpenAI 兼容接口），为空时用厂商的默认协议。部分厂商同时提供两种协议（比如 DeepSeek 的 Anthropic 兼容接口），这时填 `api` 和对应的 `base_url`：官方地址只对应默认协议，`api` 和默认协议不同时 `base_url` 必填。
- `base_url` 为空时用厂商的官方地址；`custom` 必须填 `api` 和 `base_url`；`model` 必填。`base_url` 不能带用户名密码、`#` 片段，也不能在查询参数里放 Key、token 或密码（`api-version` 这类普通参数可以），地址会明文写进文件。
- 每个配置只有一个 `api_key`（密文）；`api_key_env` 指定从哪个环境变量读 Key。本地模型两者都可以不填。
- Key 的读取顺序：
  1. `api_key_env` 非空时读这个环境变量，这个环境变量没有设置时报错，不往下找；用 `set-key` 保存 Key 时会清空 `api_key_env`，否则保存的 Key 用不上；
  2. 否则读 `api_key` 解密；
  3. 都没有时，读厂商的默认环境变量（见上表）。`base_url` 改成官方地址以外的地址时不读（只差结尾的 `/` 仍算官方地址），避免把厂商的 Key 发给别的服务。

  默认环境变量按厂商区分，DeepSeek 配置不会误用 `OPENAI_API_KEY`。环境变量适合 CI、服务器和临时覆盖。
- 是否本机按实际地址判断（`localhost` 或回环地址），不按厂商：本机模型的查询内容不出本机，隐私提示据此说明；指向其他主机的 Ollama 不算本机。
- `thinking` 为空时用厂商和模型的默认行为；`off` 关闭思考（推理）。思考 token 也计入输出上限，长公告的一块可能用完上限、没有正文（实测 `deepseek-v4-pro` 摘要 12k 字的一块要 11k～16k+ token），也更慢。各厂商关闭思考的参数不同，只在实现并核实过参数的厂商、协议和官方地址上允许 `off`（`AIProfile.ThinkingOffSupported`）：改了 `base_url` 的配置可能是转发同一模型的第三方服务，参数不一定相同。其他情况报「暂不支持关闭思考」，不发出厂商不认识的参数，也不让用户以为已经关闭；CLI 把原来关闭思考的配置改到不支持的厂商时提示同时加 `--thinking ""`。允许关闭的组合和客户端实际发出的参数由 `TestThinkingOffSupportedSendsParams` 检查一致：

  | 厂商（协议） | 请求参数 | 核实 |
  | --- | --- | --- |
  | DeepSeek | `"thinking": {"type": "disabled"}` | 实测：`deepseek-v4-pro` 推理由 749 字降到 0，输出由 337 降到 64 token，答案相同；`deepseek-reasoner`（实际为 `deepseek-flash`）推理由 240 字降到 0；`deepseek-chat` 默认不推理，带参数也正常 |
  | 通义千问 | `"enable_thinking": false` | 按[百炼文档](https://help.aliyun.com/en/model-studio/deep-thinking)，未实测；默认是否思考因模型而异。国际区域要填 `base_url`，不是默认官方地址，暂不能关闭 |
  | 智谱 | `"thinking": {"type": "disabled"}` | 按[智谱文档](https://docs.bigmodel.cn/cn/guide/capabilities/thinking.md)，未实测；GLM-4.5～5.2 支持，GLM-5.3 不能关闭，会报错而不是静默忽略 |

  表中都是 OpenAI 兼容接口、官方地址。按文档加入的厂商不能保证每个模型都遵守：只思考的模型（如部分 qwq、GLM-4.7）可能忽略关闭参数。所以关闭思考后，回复里仍有 `reasoning_content` 或推理 token 时，`llm.Response.ThinkingIgnored` 标为 true 并记警告日志；`sec config ai test` 和 Desktop 的测试连接显示「配置关闭了思考，但模型仍在思考」，用户可以先测试确认设置生效。

  不支持的有：Anthropic 协议（Claude 各模型规则不同，Claude Opus 5.5 不能关闭，Sonnet 5.5 要用 `between_tools`，Haiku 5.5 只在 effort `high` 及以下可关，没有统一的关闭方式）；OpenAI（`reasoning_effort: "none"` 只有 gpt-5.1 及以后支持，其他模型直接返回 400，错误里不说明和思考设置有关）；Kimi（`kimi-k2-thinking` 总是思考，K3 改用 `reasoning_effort`）；Ollama（OpenAI 兼容接口是否生效说法不一）。Desktop 设置页「AI 模型」的配置表单有「关闭思考」开关，列表显示思考设置；设置接口返回 `thinking_off_providers`，表单按和 `ThinkingOffSupported` 相同的规则（去掉空白后）决定开关能不能打开，不能时显示支持的厂商。开关总是显示真实的设置，页面不悄悄改掉：已经关闭思考的配置换到不支持的厂商、协议或地址时仍显示勾选并提示取消勾选，原样提交时后端拒绝并说明原因，和 CLI 一致。保存什么以后端校验为准，两边规则不一致时最多是报错，不会存成别的值。
- 以后需要按配置区分的其他设置（如 `max_tokens`、超时）作为可选字段加到每个配置里，属于兼容变更，第一版不加。

### 选择配置

- **CLI**：所有调用模型的命令（`--explain`、`--summary`、`sec ipo ask`、`sec ask`）都支持 `--ai <配置名>`，不写时用 `default`。
- **Desktop**：解读按钮、摘要按钮和对话面板旁边有配置下拉框，默认选中 `default`；临时切换只对当前页面有效，不改 `default`，要改默认值去设置页。
- 缓存键里的「模型」用配置实际的 `api` + `base_url` + `model`，不用配置名，改名或复制配置不会让缓存失效，换了模型才会重新调用。

### API Key 加密

- **算法**：AES-256-GCM，只用 Go 标准库 `crypto/aes`、`crypto/cipher`，不新增依赖。每次加密用新的随机 nonce，配置名作为附加认证数据（AAD），把一个配置的密文复制到另一个配置下会解密失败。
- **格式**：`enc:v1:` + base64(nonce ‖ 密文)。`v1` 留给以后更换算法或密钥来源。
- **加密密钥**：`~/.sec/secret.key` 存 32 字节随机数，首次保存 Key 时用 `crypto/rand` 生成，文件权限 `0600`。先写临时文件再硬链接到目标位置，CLI 和 Desktop 同时第一次保存 Key 时只会生成一个密钥，不会互相覆盖；文件系统不支持硬链接（exFAT、部分网络盘）时改用 `O_EXCL` 直接创建。生成前删掉超过 1 分钟的 `.secret-*` 临时文件，它们是进程中途退出留下的，含有完整密钥。读取时发现权限过宽（组或其他用户可读）就报错，提示 `chmod 600`；文件大小不是 32 字节时报已损坏。Windows 上文件权限位不起作用，不检查权限，依靠用户目录本身只对当前用户开放，第一版不另设 ACL。实现见 `config/secret.go`。
- **防护范围**：`config.json` 单独泄露（贴到 issue 里排查问题、同步 dotfiles、备份到网盘）时 Key 不会泄露；`config.json` 可以放心用 `sec config` 显示和分享。不防能读取用户主目录的本机程序，它能同时读到 `secret.key`。文档和设置页都如实说明这一点，不称之为「安全存储」，并提醒不要把 `secret.key` 和 `config.json` 一起同步或备份。
- **密钥丢失**：`secret.key` 被删或换了机器后，已保存的 Key 无法解密。此时报错「API Key 无法解密，请重新设置」，不自动删除密文；重新设置时生成新密钥并覆盖。`secret.key` 已损坏（大小不对）时同样处理，重新设置 Key 时生成新密钥替换：损坏的密钥解不开任何 Key，替换不会丢东西。权限过宽时只报错，不替换。
- **以后增强**：可以把 `secret.key` 改存到系统钥匙串（macOS Keychain、Windows Credential Manager），`config.json` 的格式不用变，用 `v2` 区分。第一版不做，避免引入依赖和处理没有钥匙串的 Linux。

设置方式：

- **CLI**：配置是嵌套结构，用 `sec config set` 的点号路径太长，改为 `sec config ai` 子命令：

  ```bash
  sec config ai list                     # 列出所有配置：名字、厂商、协议、地址、模型、Key 来源和末 4 位，标出 default；--json 输出 JSON
  sec config ai add ds --provider deepseek --model deepseek-chat
  sec config ai add gw --provider custom --api openai --base-url https://llm.corp.example/v1 --model x
  sec config ai edit ds --model deepseek-reasoner   # 修改 provider、api、base-url、model、api-key-env、thinking
  sec config ai edit ds --thinking off   # 关闭思考，--thinking "" 恢复厂商默认
  sec config ai set-key deepseek         # 设置 Key
  sec config ai unset-key deepseek       # 删除保存的 Key
  sec config ai use deepseek             # 设为 default
  sec config ai test deepseek            # 发两个最小请求测试连接和工具调用，不写名字时测 default
  sec config ai remove deepseek
  sec config ai enable / disable
  ```

  - `test` 先发一句固定的测试文字（「请只回复 OK」）检查地址、Key 和模型，显示耗时、实际模型和用量；再让模型调用一个测试工具，判断是否支持工具调用（`sec ask` 和 Desktop 对话需要）。不含用户数据，启用 AI 功能前也可以用。连接失败时按原因给出建议（401 是 Key 不对、404 是地址或模型名不对、本机连接被拒绝是模型服务没启动等），退出码非 0；回复被截断或为空时仍算连接正常，但提示可能要更大的输出上限。带工具的请求被厂商拒绝（如 400）时提示可能不支持工具调用，限流、5xx、超时、网络中断时报「没测出来」，都不算失败。读取 Key 时就失败的不会发出请求，输出里也说明没有发出。`--json` 输出同样的内容。
  - `set-key` 在终端里隐藏输入（`golang.org/x/term`），非终端（管道）时从 stdin 读一行（如 `pbpaste | sec config ai set-key ds`），不接受命令行参数，避免 Key 进 shell 历史和进程列表。先确认配置存在再读 Key。终端里按 Ctrl-C 取消时先恢复回显再退出；stdin 不是终端时在 stderr 说明输入不会隐藏（Windows mintty 等控制台不算终端）；输入有多行内容或第一行超过 4096 字节时报错，不截断保存。第一次生成或替换了损坏的 `secret.key` 时提醒不要和 `config.json` 一起同步或备份。`unset-key` 删除后显示现在会用哪个 Key（比如厂商环境变量）。
  - 第一次 `add` 的配置自动成为 `default`；不能删除 `default` 指向的配置，要先 `use` 另一个。
  - `edit` 改了厂商或实际地址时删除保存的 Key：那是原来那个服务的 Key，不能发给新地址，要重新设置。
  - 第一次 `enable` 时提示哪些配置会把数据发给外部厂商、哪些是本机模型；已启用后 `add` 或 `use` 一个外部厂商的配置时再提示一行。
  - `ai` 段无效时所有 `sec config ai` 子命令都直接报原因，不做修改，要先手动修正。
  - 第一版不提供改名：Key 加密绑定了配置名，改名需要重新加密，等有需要再加 `rename`。
  - `sec config get/set` 继续只管 `sec_edgar_email` 这类单值配置，`sec config` 显示全部配置时 `ai` 段的 Key 只显示来源和末 4 位。
- **Desktop**：设置页列出所有配置，可以新增、编辑、删除、设为默认、保存 Key 和测试连接，规则和 CLI 一致，都通过同一个 `config` 包读写。
  - 已实现只读列表：设置页「AI 模型」调用 `GET /api/v1/ai`，返回启用状态、`default` 和各配置的显示信息（`config.AIProfileView`，和 `sec config ai list --json` 一致，Key 只有来源和末 4 位）；`ai` 段无效时按没有配置显示，`invalid` 给出原因。非本机配置旁边说明数据会发给厂商。从访达或开始菜单打开的 Desktop 读不到终端里的环境变量，用环境变量提供的 Key 可能显示「未设置」。
  - 已实现管理：`POST /api/v1/ai/profiles` 新增，`PUT`、`DELETE /api/v1/ai/profiles/{name}` 编辑和删除，`PUT /api/v1/ai/default` 设为默认，`PUT /api/v1/ai/enabled` 启用和关闭，都调用 `config.AIConfig` 的同名方法，返回修改后的配置和提示（`notice`，如换地址后保存的 Key 被删除）。请求不含 Key，带 `api_key` 字段时拒绝；JSON 内容类型和同源校验与工作台一致。修改通过 `config.UpdateAIFile`：在文件锁里读到 `ai` 段无效或整个文件不是 JSON 时拒绝修改（包括关闭），返回 409，不从默认值开始写、不覆盖文件。编辑表单提交全部字段，协议和地址与厂商默认值相同时留空，继续跟随默认值；换厂商时协议和地址清空。还有别的配置时不显示默认配置的删除按钮。启用前在页面上说明哪些配置会把数据发给外部厂商、哪些是本机模型，确认后才启用；删除也要再点一次确认（WebView 不一定支持 `window.confirm`，都在页面内确认）。
  - 已实现保存和清除 Key：`PUT /api/v1/ai/profiles/{name}/key`（`{"key": "..."}`）调用 `AIConfig.SetKey`，`DELETE` 同一地址调用 `UnsetKey`，规则和 `sec config ai set-key/unset-key` 一致：去掉首尾空白，不能为空或含空白字符，保存后清空 `api_key_env`；第一次生成 `secret.key` 时提醒不要和 `config.json` 一起同步或备份，替换了无法使用的 `secret.key` 时另外列出其他配置保存的、已无法解密的 Key；清除后说明现在用哪个 Key。Key 无效（`config.ErrInvalidKey`）或没有这个配置时返回 400，加密和读写 `secret.key` 失败（如权限过宽）记日志并返回 500，提示里保留原因。Key 只提交不返回，接口返回和错误信息里都不回显，也不写日志；页面上用密码输入框，保存或取消后清空输入。`AIProfileView` 加了 `key_stored`，有保存的 Key 时才显示「清除 Key」，清除前要再点一次确认。
  - 已实现测试连接：每个配置的「测试连接」按钮调用 `POST /api/v1/ai/profiles/{name}/test`，和 CLI 共用 `llm.ProbeProfile` 及其 `ProbeResult`，不要求先启用 AI。每次读取磁盘上的最新配置和 Key，不修改配置；向模型发送两个固定测试请求，不含用户数据，也不执行测试工具。每个请求最长等待 2 分钟，页面显示等待状态，可以取消，离开设置页时取消未完成的请求。结果展示实际地址、模型、Key 来源、耗时、回复、用量、工具调用能力及失败建议；修改配置或刷新时清除旧结果。测试失败也返回 200，由 `ok`、`error`、`hint` 和 `tools` 区分；配置不存在返回 404，`ai` 段无效或整个文件不是 JSON 对象时返回 409，跨站请求被拒绝。

约束：

- 明文 Key 不写入任何文件，不在 `sec config`、接口和日志里回显，只显示来源和末 4 位（`config.AIConfig.KeyStatus`，比如「加密保存（末 4 位 ab12）」「厂商环境变量 DEEPSEEK_API_KEY（末 4 位 cd34）」）；不到 12 个字符的 Key 不显示末 4 位，避免露出大半。
- Desktop 前端提交 Key 后，后端不在任何接口里返回 Key 或密文。
- 本地模型（Ollama 等）可以不填 Key。
- `ai` 段和其他配置分开解析。`ai` 段无效（比如手动编辑后 `default` 指向不存在的配置，或 `"enabled": "yes"` 这样的类型错误）时，读取时忽略整个 `ai` 段并提示，相当于未启用；修改其他配置（比如 SEC 联系邮箱）照常保存，`ai` 段按文件里的原始内容写回；要修改 `ai` 段时不保存，提示先手动修正，避免丢掉已保存的 Key。其他配置项无效或类型不对时只把它们换成默认值，`ai` 段照常保留；只有文件根本不是 JSON 对象时才整体使用默认配置。校验错误不回显填的值，Key 填错位置时不会出现在提示和日志里。
- 默认关闭，用户主动配置后才启用。首次启用时 CLI 和设置页都提示：查询的证券、自选股和工具结果会发送给所选厂商，本地模型的数据不出本机。

### 提示词

系统提示词放在 `llm/prompts/`，带版本号，随代码审查。核心约束：

1. 只能使用工具返回的数字，回答里的每个数字都要能在工具结果里找到；工具没有给出的数值就说「数据中没有」。
2. 保留 `notes`、`disclaimer` 和各数据的截止日期；不同截止日期的数据放在一起时要分别说明。
3. 不给买卖、持有、目标价、仓位建议；`assessment` 要说明是规则判定。
4. 用中文回答，数字保留工具给出的精度和单位。

### 数字核对

提示词约束靠不住，所以加一层确定性检查，在 `llm` 包里实现，解读、摘要和对话都用：

- 从回答中提取所有数字（含百分号、万/亿单位），归一化后和本次所有工具结果里的数字比对，允许四舍五入误差。
- 找不到来源的数字在界面上标出来，并在回答下方提示「以下数字未在数据中找到」。
- 回答出现买入、卖出、加仓、减仓、目标价等词时同样标出。

核对只提示、不拦截，误报率在离线评测里统计后再决定是否收紧（评测集见「测试」的「离线评测集」）。

实现见 `llm/verify.go`：`llm.Verify(answer, sources...)` 返回参与核对的数字个数、找不到来源的数字和投资建议用语（带按字符计的位置，界面可以直接标出），`Warnings()` 给出提示文字；`llm.Sources(messages)` 收集对话里的用户问题和工具结果作为来源。具体规则：

- 数字含小数和 JSON 的指数形式，后面可以跟 `%`、万、亿、万亿。千分位只在回答里合并（每组正好 3 位），来源里逗号是分隔符，`[5,1523.45]` 是两个数。
- 按回答给出的精度四舍五入比较：回答写 1523 对得上 1523.45，写 1524 对不上。
- 回答里的万、亿、万亿先换算成原值；来源按自己写明的单位换算：工具结果里有「单位是亿」「100_million」时乘 1 亿，「万元」「单位是万」乘 1 万，`million`、`billion`、`thousand` 分别乘 100 万、10 亿、1000；没有写明单位的只按原值比较，不猜，所以把万、亿、万亿写错的回答对不上。get_quote 的成交额以元为单位，回答写「52.36 亿」直接和原值比较。
- 正负号不计（「下跌 1.27%」对应 -1.27）；100% 以内的百分数也按比例比较（12.5% 对应 0.125）。
- 前面有大约、接近、将近、超过、左右、约、近、逾（中间可以有空格和一个「为」「是」「在」，如「约为 1500」），或后面隔着最多 3 个字的单位跟「左右」（「22 倍左右」）时，允许 5% 的误差；「最近」「附近」里的近不算。
- 不核对：0 到 10 的整数（个数、序号）、行首不超过 99 的列表序号（`1.`、`2、`），以及紧跟在字母后面的整数（`MA20`、`Q3`、`SH600519` 这类名称和代码；`PE21.3` 这种带小数的照常核对）。日期和证券代码不用特殊处理，来源里有同样的数字。
- 建议用语：买入、卖出、加仓、减仓、建仓、清仓、抄底、止损、止盈、目标价、逢低吸纳、逢高减持、满仓、重仓。紧挨着不、勿、别、非、无（「非目标价」「无止损」）时不算。否定短语（不构成、不建议、不能、不会、不提供、不给、不应、不宜、不要、不是、不代表、不意味着、不等于、不做、并非、无法、没法、没有、勿）管到同一句里它后面的建议用语，遇到断句标点（含冒号）或连词（但、却、而是、所以、因此、直接，整词匹配）为止，最多隔 12 个字。「建议」「可以」「应该」不挡住否定：「我不能给出买入建议或目标价」里的建议是名词，「不代表 sec 建议卖出」的否定管着它。数字数时，闭合的中文引号（「」『』“”‘’，同一行里、不超过 30 个字就闭合的才算）连同里面的话、中间列举的其他建议用语都不算，所以「不构成买入或卖出建议」「不能给出买入、持有或卖出的建议」「我不能回答“现在是否适合买入”或给出目标价」都不算，「不建议卖出，建议买入」「别止损直接加仓」「我不能保证“茅台”会涨所以买入」照常算。不用单字否定，「非常」「无论」「不断」不算否定。「是否」「能否」紧挨在建议用语前面（中间可以有适合、应该、应当、要、该、可以）时是在问，不算（「是否买入需要你自己判断」「现在是否适合买入」）；隔开时照常算（「无论是否回调都建议买入」「看是否放量再加仓」）。建议用语在引号里时看整个引号：引号在否定的范围里（「我不能回答“现在该加仓吗”」），或者紧跟在复述用户的说法后面（你问的、你提到的、你说的、问题里的）时不算；「建议“买入”」「我的结论是“买入”」照常算。以关于、对于、至于开头的一句是话题，同一句话后面有否定时不算（「关于买入时机和目标价，sec 没有这类数据」），后面没有否定时照常算（「关于买入时机，建议现在买入」）。建议用语出现在意思不同的复合词里、并且来源里有对应原文时也不算：「目标价值」（股权奖励的目标金额，来源要有「目标价值」或 target value）、「建仓期」（基金合同约定的建仓期限，来源要有「建仓期」）。来源里没有时同样的词是在给建议（如估值解读里的「该股目标价值 50 元」），照常提示；「目标价值得参考」按「目标价 / 值得」切分，照常提示；「目标价格」仍算。
- 来源数字按单位倍数分组、去重排序后二分查找，位置只在回答里计算，几万个数字的 K 线结果也很快。

## 各功能设计

每个功能在 `llm/` 里实现一次，CLI 和 Desktop 只是两个入口，提示词、数字核对和缓存都共用。模型未配置时，CLI 报错并提示 `sec config ai add ...`，Desktop 按钮置灰并提示去设置页。CLI 的 `--json` 输出回答文本、核对结果和所用工具结果的 `as_of`，便于脚本使用。

### 估值解读

- 入口：CLI `sec valuation <code> --explain`，在估值表格后输出解读；Desktop 估值 tab 右上角的「解读」按钮，调用新接口 `POST /api/v1/ai/valuation`。
- 实现：调用 `get_valuation` 工具取精简输出，组装提示词，不开放工具调用（单轮）。
- 输出：一段 300 字以内的说明，分「估值水平」「历史位置」「数据口径」三部分，末尾附 `disclaimer`，下方是数字核对结果。
- 缓存：按 证券代码 + `as_of` + 模型 + 提示词版本 缓存在 `~/.sec/cache/ai/`，CLI 和 Desktop 共用，同一天重复调用不再请求模型。
- 实现见 `llm/explain.go` 的 `ValuationExplainer`：`get_valuation` 的完整结果（含 notes 和 disclaimer）放进用户消息，系统提示词是 `llm/prompts/system.md` 的核心约束，任务说明是 `llm/prompts/valuation_explain.md`（版本 `valuation-explain-v2`，0.4.11 起工具结果包含 DCF 现金基数、折现率来源和反向 DCF，版本随之更新，旧缓存不再复用）；`disclaimer` 由代码从工具结果附上，不靠模型；模型拒绝或没有给出文字时报错。缓存键用解析后的 `ex_code`（600519 和 SH600519 共用）、`as_of`、`llm.Model.ID()`（协议、地址、模型名，不含配置名）、提示词版本和内容摘要、除代码外的其他参数（如 DCF 参数，按键排序）；被截断的解读不缓存。被截断时和公告摘要共用 `Model.TruncationAdvice` 给原因和建议：有正文时 `Explanation.TruncationHint` 接在「输出达到上限，解读不完整」后面（CLI 和 Desktop 都显示），推理用完上限时提示关闭思考；一个字都没有就被截断时直接报错并给出同样的建议。
- 客户端由 `llm.Open(ai, name, secret, getenv)` 按配置名创建（不写名字时用 `default`，并记一条 Debug 日志）：没有模型配置、AI 功能没有启用、Key 读不出来时报错并说明怎么处理，解读、摘要和对话共用。
- CLI：`sec valuation <code> --explain [--ai <配置名>]` 先检查模型配置再取数，配置有问题时不请求估值数据；按 `--method` 输出表格后附上解读、核对结果和免责声明（解读总是覆盖整体估值，不受 `--method` 影响），解读复用已经算好的估值（`aitool.ValuationResult`），不再取一次数。`--json` 时只输出 `llm.Explanation`；`--ai` 不带 `--explain` 时报错。只有改过的 DCF 参数写进缓存键，和默认参数的解读共用缓存。
- Desktop：估值页顶部的「解读」按钮旁可临时选择模型，默认选中 `default`，选择只保存在当前页面，不写配置。未配置、未启用或配置无效时按钮置灰并提示去设置页；可手动刷新模型配置。点击前说明估值数据会发给所选厂商，本机地址标明不出本机。生成可取消，切换证券、模型、已应用的 DCF 参数或离开页面时取消请求并清除旧解读，旧响应不会覆盖新页面。结果显示模型、配置、数据截止日期、缓存生成时间、截断提示、数字及建议用语核对结果和免责声明。
- `POST /api/v1/ai/valuation` 接收 JSON：`code`（`SH600036` 或 `$AAPL`）、可选 `profile`（不填用 `default`），以及可选数值 `growth`、`terminal_growth`、`wacc`、`margin_of_safety`。只发送已应用且非空的参数，零值保留。后端校验鉴权和同源，读取最新模型配置，先通过 `llm.Open` 检查可用性，再按估值页相同路径重新查询并计算；不接受前端提交的估值或提示词。将 `aitool.ValuationResult` 的精简输出交给 `ValuationExplainer`，返回 `llm.Explanation`，与 CLI 共用提示词、缓存和核对。解读以本次查询的 `as_of` 为准，不保证与页面先前加载的交易日相同。JSON 模式下，无效输入返回 400，模型配置不可用返回 409，没有估值返回 404，不支持的外国公司返回 422，上游失败返回 502，模型超时返回 504；模型错误正文不回传，避免厂商回显 Key。`Accept: text/event-stream` 选择流式输出，开始后通过事件返回状态和错误，见上文「流式输出」。

### 申报与公告摘要

入口：CLI 在 `sec announcements`、`sec filings` 上加 `--summary <序号或链接>`，招股书问答用 `sec ipo ask <代码> "<问题>"`；Desktop 在对应列表的每一行加「摘要」按钮，招股书页加问答框。

长文档不整篇交给模型：先在 Go 里切出需要的部分，按页或按节分块，每块带位置信息，再让模型逐块摘要后合并。所有摘要都附原文链接和位置（页码或章节）。

1. **巨潮公告摘要**：PDF 转文本按页分块（需要新增 PDF 文本提取依赖，在该 PR 里评估），摘要附页码。
2. **美股 8-K 事项摘要**：按 Item 编号切分（Item 1.01、2.02、5.02 等），每个事项一段。
3. **10-K Risk Factors 和 MD&A**：从 EDGAR HTML 按章节标题切出 Item 1A 和 Item 7；风险因素逐年对比时，先在 Go 里按小标题做新增、删除、保留的确定性对比，模型只解释变化，不负责找差异。
4. **招股书 PDF 问答**：按页分块，用关键词检索（BM25）取最相关的几页交给模型，回答必须附页码；检索不到相关页就回答「招股书中未找到」。

摘要缓存键为 文档 ID + 模型 + 提示词版本，文档不变时不重复调用。

#### 已实现：巨潮公告摘要

CLI 示例（先按「模型配置」章节添加配置并启用 AI）：

```bash
# 列表显示从 1 开始的本页序号，过滤掉失效公告；重新查询时公告顺序可能变化。
sec announcements SH600036
sec announcements SH600036 --summary 1
sec announcements SH600036 --type annual --page 2 --summary 3 --ai local --json
sec announcements --latest --summary 1

# 直接指定原文 PDF，无需证券代码或查询列表。HTTP 链接自动升级为 HTTPS。
sec announcements --summary 'https://static.cninfo.com.cn/finalpage/2026-11-10/1225664110.PDF'
```

`--summary` 必须带本页序号或巨潮 CDN PDF 直链，不接受公告详情页；`--ai` 只与 `--summary` 一起用。序号按本次查询返回的有效公告排列，使用同样的证券、类别和页码才能对应列表；所选公告没有 PDF 原文时直接报错；要固定文档请用 PDF 链接。模型配置先校验，AI 未启用或 Key 不可用时不查询公告、不下载 PDF。普通列表的 `--json` 保持原结构；`--summary --json` 只输出 `llm.AnnouncementSummary`，包括 `document_id`、`source_url`、`as_of`、`page_count`、`sections`（每段文字与 `pages`）、带引用的 `text`、`notes`、`check`、模型/配置、`prompt_version`、`prompt_hash` 和缓存元数据。`as_of` 来自巨潮 PDF 路径中的披露日期，不是报告期。

Desktop 的公告列表每行提供「摘要」和生成中的「取消摘要」按钮，没有 PDF 原文的公告按钮不可用，列表上方可临时选择模型并刷新配置，点击前说明公告文本会发给所选厂商。结果展示披露日期、模型、配置、核对警告和可点击的页码引用；切换模型、证券、列表页或离开页面时取消请求，旧响应不能覆盖新页面。第一版为完整结果输出，不发送未经核对的摘要草稿。

后端 `POST /api/v1/ai/announcements/summary` 只接收 `url` 和可选 `profile`，服务器自己读取 PDF，不接受浏览器传入正文或提示词；沿用鉴权、同源和 AI 启用检查。无效输入返回 400，配置不可用返回 409，文档/模型错误返回 502，超时返回 504；模型错误正文不回传，避免回显 Key。

实现约定：

- `provider/cninfo.ReadDocument` 只接受 `static.cninfo.com.cn/finalpage/YYYY-MM-DD/<数字 ID>.pdf`（扩展名大小写兼容），校验每次重定向，下载最多 20 MiB、200 页、40 万个文本字符，超限报错、不截取后冒充完整摘要；下载最多等待 1 分钟。页码从 PDF 首页开始，空白或无文本页保留位置并在结果 `notes` 里说明；全篇无文本时提示可能为扫描件，不做 OCR。图片内容不参与摘要，表格还需核对原文。
- 采用 [ledongthuc/pdf](https://github.com/ledongthuc/pdf)（BSD-3-Clause，固定到 `5e46805f718e`），按页解析，支持带 ToUnicode 映射的中文 PDF，无 CGO 或外部命令，适用于 CLI 的跨平台构建。损坏文件提取失败时返回中文错误；离线 fixture 覆盖中文映射、多页、空白页和拆成多段绘制的数字。库自带的 `GetPlainText` 在每个文本对象前加换行，巨潮 PDF 常把一个数字拆成多个文本对象（`2026` 变成 `202⏎6`），导致数字核对误报；`GetTextByRow` 又不跟踪 `Td` 等移动。所以 `pageText` 自己跟踪文本矩阵和 `cm`：同一行紧挨着的片段直接相连，间距超过 0.3 em（如表格相邻单元格）加空格，换行或回退时换行，不会把不同单元格的数字拼成一个数。字宽按中文全角 1 em、其他 0.5 em 估算。
- `llm.AnnouncementSummarizer` 每块最多 12,000 个字符，单页太长时继续分块并保留页码；最多 40 块。先逐块摘要（最多 4 块同时请求，任一块失败即取消其余请求），多块时再合并分块摘要；分块和合并请求的输出上限都是 `summaryMaxTokens`（16000 token，申报摘要共用），思考模型的推理也计入上限，被截断时单独报错，说明是分块还是合并，格式为「被截断（原因）。建议」，分块和合并用同样的建议。按回复实际有没有推理判断：`Response.Reasoned`（有推理内容或推理 token；Anthropic 协议按 thinking 块），或者回复一个字都没有（部分厂商不返回推理，没有正文几乎总是推理用完了上限），都算推理用完上限。推理用完上限时：能关闭思考的配置给出 `sec config ai edit <配置名> --thinking off` 和 Desktop 设置页的位置；已关闭但模型仍在思考时给出共用的 `ThinkingIgnoredHint`（换模型或恢复默认，连接测试也用它）；不能关闭的配置建议换用非思考模型。没有推理、只是正文太长时说明公告可能太长，建议重试或换模型。建议由 `llm.Model.TruncationAdvice` 生成，估值解读也用它；`llm.Model` 带 `ThinkingOff`、`ThinkingOffSupported` 供这类建议使用，不进缓存键，整次操作最多 10 分钟，可取消。提示词把原文视为不可信数据，不开放工具调用。模型必须输出每段的文字和引用页码，代码拒绝不存在、缺失的页码；合并不能增加分块摘要未引用的页码。正文和引用以普通文本展示，不执行模型生成的 HTML。
- 数字和建议用语复用 `llm.Verify`，每段只与该段引用的原文页核对。PDF 是自然语言，所以先合并原文里的千分位分组，保持其他工具的 JSON 数字核对规则不变。核对只提示、不证明语义准确；来源里找不到的数字和建议用语会明确显示。代码附加免责声明、原文地址和物理页码说明。
- 缓存保存在 `~/.sec/cache/ai/announcements/`，CLI 与 Desktop 共用；键包含文档 ID、完整地址、模型实际协议/地址/名称、提示词版本和内容。配置改名不失效；缓存命中不再下载或调用模型。只有完整、正常结束且核对无警告的结果写入，失败、取消、截断和引用不合法的结果不缓存。缓存假设巨潮的文档地址对应不可变文档。

#### 已实现：A 股年报管理层讨论与分析摘要

CLI 示例：

```bash
sec annual-report SH600519 --summary
sec annual-report SH600519 -y 2024 --summary --ai deepseek --json
sec annual-report 'https://static.cninfo.com.cn/finalpage/2025-04-03/1222993911.PDF' --summary
```

- 与普通公告摘要（20 MiB / 200 页上限、整篇公告摘要）不同，A 股完整年度报告常在 200–400 页、20–35 MiB：`provider/cninfo.ReadAnnualReport` 放宽到 60 MiB、1000 页、150 万字符并隔离个别损坏装饰页，先由 `annualreport.Extract` 确定性切出「管理层讨论与分析 / 经营情况讨论与分析」章节（支持沪深标准版式、北交所第四节版式、银行「第X章」重复页眉及小数编号版式、2020 旧准则版式），再只把该章节的物理 PDF 页面交给 `llm.AnnualReportSummarizer`（提示词 `llm/prompts/annual_report_summary.md`，版本 `cninfo-annual-mda-summary-v1`）。
- 每段摘要必须标注引用的 PDF 物理页码；章节超过 12 万字时保留前部核心经营讨论（8.5 万字）与尾部未来发展展望章节（3.5 万字）并在 `notes` 写明参与摘要及省略的物理页码范围。数字和投资建议用语核对复用 `llm.Verify`，并带上每页及前 3 页续表继承的表格单位说明（如「单位：万元」「（亿元）」）。
- 缓存在 `~/.sec/cache/ai/annual-reports/`，CLI 与 Desktop（`POST /api/v1/ai/annual-reports/summary`，公告列表 A 股年报行的「管理层讨论摘要」按钮）共用；只缓存正常结束且 `Check.OK()` 的结果。不调用模型的确定性章节提取（`--mda`）与下一年度经营计划兑现对照（`--plan`）见 [A 股年报摘要与经营计划对照](annual-report.md)。

#### 已实现：美股 8-K 事项摘要

CLI 示例（先按「模型配置」章节添加配置并启用 AI）：

```bash
# 列表第一列是从 1 开始的序号；用同样的代码、--form、-n 和日期参数才能对应列表。
sec filings AAPL --form 8-K
sec filings AAPL --form 8-K --summary 1
sec filings AAPL --form 8-K --summary 2 --ai local --json

# 直接指定申报目录下的任意文件（主文件、附件或目录页），不需要股票代码。
sec filings --summary 'https://www.sec.gov/Archives/edgar/data/320193/000032019326000024/aapl-20261102.htm'
```

`--summary` 接受列表序号，或 `www.sec.gov/Archives/edgar/data/<CIK>/<申报编号>/` 下的文件链接（CIK 可带前导零），也接受浏览器里内联 XBRL 查看器的地址 `https://www.sec.gov/ix?doc=/Archives/...`；用链接时不需要股票代码，给了代码或 `--form`、`-n`、`-b`、`-e` 时报错，不悄悄忽略；所选申报不是 8-K 或 10-K（含修订版和 10-KT，见下文 10-K 一节）时直接报错，不读原文。`--ai` 只与 `--summary` 一起用，`--summary` 不能和 `-o` 一起用。先校验模型配置，AI 未启用或 Key 不可用时不请求 EDGAR。`--summary --json` 只输出 `llm.FilingSummary`：`document_id`（申报编号）、`form`、`source_url`（主文件）、`index_url`（申报目录）、`as_of`（申报日）、`report_date`（8-K 是最早事项的发生日，10-K 是财年截止日）、`sources`（参与摘要的各节和地址）、`sections`（每段文字与 `refs`）、带引用的 `text`、`notes`、`check`、模型/配置和缓存元数据。

Desktop 的美股「公告」标签页（SEC 申报列表）在 8-K（含修订版）、原始 10-K 和 10-KT 行上提供「摘要」和生成中的「取消摘要」按钮，其他类型的申报没有按钮；当前页有这些申报时，列表上方可临时选择模型并刷新配置，按页面上实际有的申报类型说明哪些文本会发给所选厂商（8-K 正文和 EX-99 附件、10-K 风险因素和管理层讨论与分析；风险因素变化只在点「解读」时发送），本机模型标明不出本机。结果展示表格类型、申报日、事项日（8-K）或报告期（10-K）、模型、配置、核对警告，每段的 Item 和 Exhibit 引用链接到对应的原文文件；切换模型、证券、申报类别、列表页或离开页面时取消请求，旧响应不能覆盖新页面；刷新模型配置时保留上次读到的配置，不打断正在进行或已完成的摘要。页面上没有可以摘要的申报时不读取模型配置。10-K 行另有「风险因素变化」，见 10-K 一节。公告和申报摘要共用请求状态（`useSummaryRequest`）、模型配置（`useAIModels`）、模型下拉框（`SummaryModelPicker`）和结果面板（`SummaryPanel`）。

后端 `POST /api/v1/ai/filings/summary` 也接受 10-K，只接收 `url`（申报目录下的文件链接）和可选 `profile`，服务器自己读取 EDGAR 原文，不接受浏览器传入正文或提示词；沿用鉴权、同源和 AI 启用检查，SEC 联系邮箱用共享配置里的设置。无效链接返回 400，模型配置不可用返回 409；申报内容的问题（类型不支持、没有 Item、超过大小等，重试也不会成功）返回 422 和 sec 生成的原因；从 SEC 下载失败（`edgar.ErrDownload`）返回 502 和固定提示，不回传网络细节和联系邮箱；模型错误返回 502，只含 `llm.PublicError` 给出的部分；整次摘要超过 10 分钟返回 504，单次模型请求超时也返回 504，单个 SEC 文件下载超时按下载失败处理，不让用户去换模型。与 CLI 共用 `~/.sec/cache/ai/filings/` 缓存。Desktop 的四个 AI 接口（估值解读、公告摘要、申报摘要、风险因素变化解读）共用读取模型配置（`openAIModel`），后三个共用错误响应（`writeSummaryError`）。

实现约定：

- `provider/edgar.Read8K` 先读申报目录页（`<申报编号>-index.htm`），取表格类型、申报日、Period of Report 和文件表，文件地址限定在本申报目录下：按申报编号判断，不比较 CIK，共同申报人的申报在各自 CIK 下都有同一个目录（内联 XBRL 的 `/ix?doc=` 查看器链接还原为文件地址）。主文件按行首的 `Item X.XX` 切分：第一个 Item 之前的封面、`SIGNATURE` 之后的签名不参与摘要；Item 9.01 只是附件清单，跳过；同一个 Item 出现多次时合并。Item 2.02、7.01 等事项的正文往往只有「见附件 99.1」，所以最多再读 5 个 EX-99 附件（新闻稿、演示材料），各为一节；PDF、图片等非 HTML/文本附件跳过并在 `notes` 里说明，不占附件名额。两个附件类型相同（如都是 `EX-99`）时，后一个的标签加上文件名（`Exhibit 99 (b.htm)`），引用和数字核对不会混在一起。
- HTML 转文字用 `golang.org/x/net/html`：跳过脚本、样式和内联 XBRL 的隐藏数据（`ix:header`、`display:none`），块级标签换行，表格一行保持在一行、单元格之间加空格，`span` 等行内标签直接相连，不把一个数字拆开。旧申报的纯文本主文件保留原有换行。单个文件最多 20 MiB，下载时按上限读取，超过即报错，不把整个文件读进内存；正文超过 40 万字时报错，附件加上后超过时跳过并说明。
- `llm.FilingSummarizer` 与公告摘要共用 `llm/summary.go` 的 `summaryDoc`：分块、并发、停止原因和截断建议、限定引用的合并、输出校验、逐段数字核对和缓存读写都在这里，按引用类型泛型（公告是页码，申报是节标签），两个摘要器只提供各自的输入格式、原文来源和结果字段。每块最多 20,000 个字符（英文原文，同样字数的 token 比中文少），最多 40 块，多块时再合并。模型按事项分段，每段的 `refs` 只能是输入里的节标签（如 `Item 2.02`、`Exhibit 99.1`），代码拒绝不存在的引用，合并不能增加分块摘要未引用的节；引用去重后按原文顺序排列。分块摘要每段上限 600 字（提示词要求 400 字，留出余量），合并后每段 800 字。
- 数字核对每段只与它引用的节核对。英文原文的千分位合并后再核对，million、billion 换算成万、亿的写法按 `Verify` 的来源单位规则核对；原文 `November 2, 2026` 这类英文月份补上对应的月份数字，摘要写「11 月」时能找到来源。
- 缓存保存在 `~/.sec/cache/ai/filings/`，键包含申报编号、目录页地址和模型实际协议/地址/名称，提示词版本和内容记在结果的 `prompt_hash` 里核对（见 10-K 一节）；同一申报目录下的不同链接命中同一份缓存。只有完整、正常结束且核对无警告的结果写入。EDGAR 的申报按编号不可变。

#### 已实现：10-K Risk Factors 和 MD&A

拆分见 TODO.md 的「10-K 的 Risk Factors 和 MD&A 摘要」。已完成 10-K 摘要、风险因素逐年对比和变化解读，CLI 和 Desktop 都有入口。10-K 摘要：

```bash
sec filings AAPL --form 10-K --summary 1
sec filings --summary 'https://www.sec.gov/Archives/edgar/data/320193/000032019326000026/aapl-20260926.htm'
```

- `sec filings --summary` 接受 10-K、10-K/A、10-KT 行和链接，和 8-K 用同一个 `llm.FilingSummarizer`、同样的参数、JSON 格式和缓存目录。CLI 抬头写「报告期」（财年截止日），8-K 写「事项日」。`provider/edgar.ReadFiling` 按申报目录页的类型选择 8-K 或 10-K 的读法，只用链接摘要时目录页只读一次；其他类型报「这份申报是 S-1，不是 8-K、10-K 或 10-KT」。可以摘要的类型只在 `edgar.SummarizableForms` 列一次，CLI 选择列表行、`ReadFiling` 和 `llm` 选择提示词都按它判断；`llm` 遇到其他类型报错，不套用 8-K 的设置。Desktop 后端也改用 `ReadFiling`：和 CLI 共用缓存，读不读得到缓存结果都一样；前端目前只在 8-K 行上有按钮，10-K 的按钮见后面的 Desktop 一项。
- 只摘要 Item 1A 和 Item 7，提示词要求每段只写其中一节；代码只校验引用存在，不因为一段同时引用两节让整次摘要失败。10-K 有自己的提示词（`llm/prompts/tenk_summary.md`）：风险因素按原文顺序概括、突出公司特有的风险，不评价风险大小，只看一份年报时不能说某项风险是新增的；MD&A 概括经营结果和原文给出的原因、分部或产品表现、流动性和资本安排、公司自己的展望。合并后 Item 1A 和 Item 7 各 2 到 5 段，共约 2000 字以内；两节合计不超过一块（较小的申报公司）时不合并，按分块摘要的上限输出。
- 每块 40,000 个字符（约 1 万 token），是 8-K 的两倍：两节合计常有 10 万到 17 万字，按 8-K 的块大小要分 6 到 9 块、超过 4 个并发分两轮请求。块大了，分块摘要最多 6 段、每段上限 800 字（提示词要求 400 字）；合并后的上限和 8-K 一样，最多 12 段、每段 800 字。
- 读到原文才知道类型，所以缓存文件名不含提示词，只有申报编号、目录页地址和模型；结果的 `prompt_hash` 记下所用提示词版本和内容的 SHA-256，读缓存时按结果的类型核对，修改一类申报的提示词不会让另一类的缓存失效。缓存文件名改了，加入 10-K 后已有的 8-K 摘要缓存失效一次。
- 数字核对时一节被多段引用，该节的数字来源只准备一次。
- 实测 Apple 2026 财年 10-K（Item 1A 约 8.6 万字、Item 7 约 1.7 万字），DeepSeek `deepseek-v4-pro` 关闭思考：3 块加一次合并共 24 秒，5 段约 1800 字，35 个数字都找到来源（以百万美元为单位的金额换算成亿也能核对）。开着思考时每次请求推理 8000 到 16000 token、耗时 1.5 到 2.5 分钟，两次实测分别在合并和一个分块时超过 16000 token 的输出上限，按截断建议关闭思考即可。

风险因素逐年对比（不调用模型）：

```bash
sec filings AAPL --form 10-K --risks 1
sec filings --risks 'https://www.sec.gov/Archives/edgar/data/320193/000032019326000026/aapl-20260926.htm' --json
```

- `--risks` 和 `--summary` 一样接受列表序号或链接，参数规则相同（两者不能一起用，不能和 `-o` 一起用，`--ai` 只用于 `--summary`）；只支持 10-K 和 10-KT 行。上一年是报告期更早的最近一份原始 10-K 或 10-KT，跳过修订版（多半只补充第三部分，没有风险因素）；只查申报日不晚于本年 10-K 的 4 份 10-K，申报很多的公司也不用多读历史分页。对比不调用模型，不受摘要 40 万字的上限限制。`--json` 输出 `edgar.RiskChanges`：两份申报的编号、类型、日期、报告期、地址和条数，`added`、`removed`、`revised`（新旧小标题和两种相似度）、`kept`、`notes`；风险因素的正文不输出，留给后面的模型解读。
- 小标题：`Read10K` 转文字时保留每行行首连续加粗或斜体的文字（`b`、`strong`、`i`、`em` 和 `font-weight`、`font-style`、简写 `font`，内联 XBRL 常用 `font-weight:400` 关闭加粗），Item 1A 里这样的文字是完整句子（句号或问号结尾，句末的引号和括号不算）的就是小标题，可以单独成段，也可以和正文写在同一段（微软的句号不在加粗范围内）。各公司排版不同：Apple、特斯拉的类别加粗、小标题粗斜体，摩根大通都只加粗，微软小标题加粗、小标题下的分项粗斜体、类别是带下划线的大写；所以只取句子形式里最常见的样式，排除特斯拉、摩根大通开头的斜体引言。类别是整行加粗、斜体或带下划线、不是句子、下一行就是小标题的短行；「Item 1A.」和「Risk Factors」分成两行时，第二行不算类别。带项目符号的加粗行不算小标题，它们多半是 Item 1A 开头的风险因素摘要列表，算上会让同一条风险出现两次。正文是小标题到下一个小标题或类别之间的文字，去掉页眉页脚。结果在 `FilingDocument.RiskFactors`。
- 对比（`edgar.CompareRiskFactors`）：小标题规范化（不计大小写、弯引号和末尾句号）后相同的算保留；其余两两计算小标题的词相似度（Dice 系数，去掉虚词和「could materially adversely affect the Company’s business」这类套话）和正文的相似度（连续三个词的 Dice 系数），小标题相似度不低于 0.6、或两者平均不低于 0.3 的算改写，按平均值从高到低配对；剩下的是新增和删除。只看小标题时，摩根大通 2026 年改写了大半小标题，同一条风险的小标题相似度只有 0.17 到 0.5；正文通常还保留很多原句，同一条风险的平均值在 0.33 以上，明显不同的风险在 0.2 以下。
- 实测（小标题条数，新增、删除、改写、保留）：Apple 2026 对比 2025 财年 27→28 条，新增 1（人工智能），改写 10（2026 年删掉了小标题末尾的套话）、保留 17；微软 2026 对比 2025 财年 23→26 条，新增 3、改写 3、保留 20（「supply or quality problems」拆成两条，正文更接近的一条算改写，另一条算新增）；特斯拉 2025 对比 2024 年 40→40 条，新增 2（Optimus、2025 年 CEO 绩效奖励）、删除 2（纽约州立大学协议、ESG）、改写 5、保留 33；摩根大通 2025 对比 2024 年 42→43 条，新增 2、删除 1（移民和出行政策）、改写 34、保留 7。

风险因素变化解读（调用模型）：

```bash
sec filings AAPL --form 10-K --risks 1 --explain
sec filings AAPL --form 10-K --risks 1 --explain --ai local --json
```

- `--explain` 只和 `--risks` 一起用，`--ai` 选择模型配置；先校验模型配置，有问题时不请求 EDGAR。解读和列表共用一个 EDGAR 客户端，找上一年 10-K 时不再下载一遍申报列表；申报内容的问题（没有上一年的 10-K、识别不出小标题）和不加 `--explain` 时一样直接报错。CLI 先列出确定性的对比（同 `--risks`），再输出解读，解读每段后面的引用（如「新增 1、改写 3」）对应列表里的序号。`--json` 输出 `llm.RiskExplanation`：`changes`（同 `--risks --json`）、`sections`（每段文字与 `refs`）、带引用的 `text`、`notes`、`check`、模型/配置和缓存元数据。
- `llm.RiskExplainer` 只把变化交给模型，模型不找差异：每条新增、删除和改写是一条变化，标签是「新增 1」「删除 2」「改写 3」。新增和删除发小标题、类别和正文开头的 4000 字；改写发两年的小标题，以及两年正文里不同的句子（`added_text` 是今年新出现的句子，`removed_text` 是上一年有、今年没有的句子，句子比较时不计大小写、空白和引号），两年相同的句子不发。保留的风险因素、申报地址和编号不发给模型。
- 和摘要共用 `summaryDoc`：每块最多 4 万字，一条变化不拆到两块；模型按主题分段，每段的 `refs` 只能是输入里的标签（「改写3」规范成「改写 3」再比较，共用流程的 `normalizeRef`），代码拒绝不存在的引用。分块每段上限 800 字、最多 12 段（一块常有十几条改写，模型常一条一段）；合并后最多 12 段、每段 800 字。提示词要求变化不多时控制在 1500 字以内，变化很多时不超过 3000 字，只是措辞调整的改写合并成一两句话。
- 数字核对每段只和它引用的变化发给模型的文字（含类别）核对，两份 10-K 的申报日、报告期和条数每段都可以用（英文月份、千分位和单位换算同申报摘要）。提示词要求正文里不写标签，模型仍写了「改写 13」时，核对前把输入里真有的标签的序号换成同样长度的 `#`，不当作找不到来源的数字，核对结果的位置不变（共用流程的 `mask`）；后面紧跟量词或单位的（「新增 3 条」「新增 50 亿美元」）是数量或金额，照常核对。
- 没有新增、删除和改写时不请求模型，结果说明两年的小标题相同。缓存在 `~/.sec/cache/ai/risks/`，文件名由今年 10-K 的申报编号、目录页地址和模型决定（上一年的 10-K 和对比结果由它确定地得出），结果的 `prompt_hash` 记下提示词版本和内容，以及对比规则（`edgar.RiskComparisonVersion`）和模型输入（截取字数、找不同句子的方法）的版本，规则改了缓存失效，解读的引用不会和现在 `--risks` 列出的对不上；只缓存核对无警告的结果，命中时连 EDGAR 也不读。
- 实测 DeepSeek `deepseek-v4-pro` 关闭思考：Apple 2026 财年（1 条新增、10 条改写）27 秒，8 段约 1700 字，抓住了新增的人工智能风险、算力和存储供应、人工智能带来的网络攻击和新的诉讼类型，措辞调整合并成一段；特斯拉 2025 年 11 秒，约 900 字；摩根大通 2025 年（2 条新增、1 条删除、34 条改写）分 4 块加一次合并共 36 秒，8 段约 1900 字。

Desktop：申报列表原始 10-K 和 10-KT 行在「摘要」之外有「风险因素变化」按钮；修订版 10-K/A 多半只补充第三部分，没有这两个按钮（CLI 仍然接受）。点击后用 `GET /api/v1/filings/risks?url=` 确定性地对比今年和上一年的 10-K（同 `--risks`，不调用模型，不需要启用 AI），按新增、删除、改写编号列出，保留的只给条数，附上一年原文链接；有新增、删除或改写时，下面的「解读」按钮用 `POST /api/v1/ai/filings/risks`（`url`、可选 `profile`，同 `--risks --explain`）请求模型；两个接口共用后端内存里的对比结果（按申报编号，最多 16 份），点了「风险因素变化」再点「解读」不再下载两年的 10-K；解读每段的引用（如「新增 1、改写 3」）对应上面列表的序号，按钮文字、取消和结果面板和摘要共用 `SummaryPanel`。两个接口：无效链接 400；申报内容的问题（不是 10-K、识别不出小标题、没有上一年的 10-K）422 和 sec 生成的原因；从 SEC 下载失败 502 和固定提示；对比 2 分钟、解读 10 分钟超时返回 504；解读的模型配置不可用 409、模型错误按摘要的规则处理，与 CLI 共用 `~/.sec/cache/ai/risks/` 缓存。

已完成的第一步 `Read10K`：

- `provider/edgar.Read10K` 读取 10-K（含 10-K/A、过渡期年报 10-KT）主文件，取出 Item 1A 风险因素和 Item 7 管理层讨论与分析，各为一节。和 `Read8K` 共用 `readPrimary`：读申报目录页、核对表格类型、下载主文件并转成文字。
- 章节从标题包含 Risk Factors（Item 1A）或 Management（Item 7）的 Item 标题行开始，到下一个其他 Item 的标题或 SIGNATURES 为止；目录里也有同样的标题行，但它到下一个目录行之间几乎没有正文，所以取最长的一段。章节中间只有编号的页眉（如微软每页的「Item 1A」）和每页重复的完整页眉是同一个 Item，不会截断章节；各段长度用前缀和计算，不会反复拼接。
- 标题的几种写法：编号和标题分成两行（「Item 1A.」下一行「Risk Factors」）时，下一行是该 Item 的标准标题才算；复数标题（「Items 7 and 7A」「Items 7A and 8」）取第一个编号；超过 200 字节的行多半是以「Item 8 of this Form 10-K」开头的句子，只有标题和正文写在同一段、并且是该 Item 的标准标题时才算标题。
- 去掉页眉页脚：Table of Contents、PART 标题、只有编号的 Item 页眉、带 Form 10-K 字样并以页码结尾的短行（如 Apple 的「Apple Inc. | 2026 Form 10-K | 5」；正文里「of this Form 10-K.」的句子保留）。单独一行的数字只有挨着其他页眉页脚，或和前后单独一行的数字连成递增的页码（相差 1 或 2，摩根大通只在偶数页印页码）时才删，不用表格排版的申报里单独一行的数字可能是金额。不按重复次数判断，MD&A 表格的表头（如 2026 Change 2025）也会反复出现。
- 少于 1,500 字的章节不参与摘要，在 `notes` 里说明：较小的申报公司可以不披露风险因素。银行等公司的 Item 7 只写一句「见年报第 X 页」（如摩根大通），这时按标题在年报正文里找管理层讨论与分析：从加粗或斜体、以「Management’s discussion and analysis」开头的标题行（以冒号结尾的是目录）到下一个结束行（审计报告或管理层内部控制报告的标题或目录行、Item 8、SIGNATURES），和 Item 章节一样取正文最长的一段（目录和每页同名页眉开始的段都更短），去掉每页重复的同名页眉。完全没有 Item 7 标题时（花旗）也这样找，说明里写明没有 Item 7 标题。Item 1A 没有或太短时同样按标题找风险因素（花旗的正文不写 Item 编号，只有交叉索引表）：从单独成行、加粗或斜体的「RISK FACTORS」标题到下一个样式相同（加粗、斜体、是否全大写都相同）、不是句子的标题（花旗是 SUSTAINABILITY），或 Item 标题、SIGNATURES；风险类别（MARKET-RELATED RISKS）和章标题样式一样，但下一行是风险因素小标题，不算结束。每页重复的同名页眉和只有编号的 Item 1A 页眉不结束章节。Item 1A 写明不适用（较小的申报公司）时不按标题去找。按标题找的两部分共用 `sectionByTitle`，都写在 `tenKSections` 里。改了取法后 10-K 摘要的提示词版本升到 `edgar-10k-summary-v3`，风险因素对比的 `RiskComparisonVersion` 升到 2，旧缓存（摘要和变化解读）失效。Item 编号后面不是标准标题、标准标题在下一行的（美国银行的「Item 7. Bank of America Corporation and Subsidiaries」）也算标题。两节都没有时报错，比如只补充第三部分的 10-K/A。两节合计超过 40 万字时报错。
- 管理层讨论与分析最多取开头的 10 万字（尽量按整行截取，后面是很长的一行时截这一行的开头），在 `notes` 里说明原来的字数：大银行的 MD&A 有 30 多万字（高盛的 Item 7 约 31 万字，摩根大通年报里的约 38 万字，美国银行约 29 万字），全部摘要要十几块，加上 Item 1A 也会超过 40 万字的上限；开头通常是概览、经营结果和财务状况。改了取法后 10-K 摘要的提示词版本升到 `edgar-10k-summary-v2`，旧缓存失效。页脚也去掉页码在开头的写法（摩根大通偶数页的「160 JPMorgan Chase & Co./2025 Form 10-K」），这时要求 Form 10-K 前面是年份，「1 See Note 2 of this Form 10-K」这样的脚注不算。
- 花旗 2025 年 10-K：风险因素约 8.5 万字、24 条，MD&A 约 47 万字取开头 10 万字，合计不超过 40 万字的上限；风险因素对比上一年 22 条，新增 2 条、改写 13 条、保留 9 条。小标题在分栏处断成两行时（「Citi Faces Potential Disruptions from an Evolving」和下一行「Business Environment, …」），前一行整行是小标题的样式、不是句子、不是全大写、不带 Risk 或 Risks、至少 6 个词时接到下一行前面，不当成类别；样式和小标题相同的类别（摩根大通、美国银行都只加粗）最多 4 个词，更长的类别多半带 Risks（Risks Related to Our Business and Industry）。美国银行也有一条这样断开的小标题，以前只取到后半句。
- 年报附件 Exhibit 13：富国银行的 Item 1A 和 Item 7 只引用年报，风险因素和 MD&A 在附件 EX-13（年报）里。主文件里按 Item 和按标题都找不到时，读取申报目录里的 EX-13（也接受 EX-13.1 这样的编号），按同样的标题规则找；MD&A 的标题也认「Financial Review」（富国银行年报里的 MD&A）。附件只在需要时下载一次（富国银行的有 11 MB），风险因素对比只为风险因素读取附件，不为用不到的 Item 7 下载。找到的章节引用附件的地址，风险因素对比的原文链接也指向附件；说明里写「按「Risk Factors」标题在年报附件 Exhibit 13 里取出风险因素」，说明里的标题是实际找到的标题行。附件下载失败（网络、404 等）时报错，不返回并缓存缺了一节的结果；附件本身用不了（超过 20 MB 等）时照常返回已经找到的章节，在说明里写明。按标题找章节时，下一行是带页码的目录行（「2 Overview 114 4 Equity Securities」）的标题是目录，不从这里开始；加粗或斜体、以 (continued) 结尾的短行（年报每页的「Risk Factors (continued)」）算页眉，不放进正文，也不结束章节，风险因素里也跳过，其他地方不算页眉（表格的续表标题也可能这样写）。按标题找的 MD&A 也在单独成行、加粗或斜体的「Risk Factors」标题处结束：富国银行的风险因素在 Financial Review 里面，花旗的在 MD&A 后面，不重复摘要。改了取法后 10-K 摘要的提示词版本升到 `edgar-10k-summary-v4`，`RiskComparisonVersion` 升到 3。
- 富国银行 2025 年 10-K：风险因素约 10 万字、26 条（7 个类别），Financial Review 到风险因素为止约 24 万字，取开头 10 万字；风险因素对比上一年 27 条，删除 1 条、改写 3 条、保留 23 条（两条按揭风险合成了一条，配上其中一条，另一条算删除）。
- 还不完善的地方：富国银行年报的页脚（「Wells Fargo & Company 61」「62 Wells Fargo & Company」）没有 Form 10-K 字样，还会留在正文里。
- 实测 Apple 2025、2026 年、微软、特斯拉、摩根大通的 10-K：Item 1A 约 6.8 万到 11 万字，Item 7 约 1.7 万到 5.5 万字，没有残留页眉页脚，微软 MD&A 里两句「of this Form 10-K.」的引用保留；摩根大通的 Item 7 只有 395 字的引用。
- 实测银行的 10-K：摩根大通 Item 1A 11.2 万字，MD&A 在年报里找到 38.5 万字，取开头 10 万字；美国银行 Item 1A 11.7 万字，Item 7 找到 29.3 万字，取 10 万字；高盛 Item 1A 14.1 万字，Item 7 30.7 万字，取 10 万字（以前两节合计超过 40 万字，摘要报错）。Apple、微软、特斯拉的章节和以前完全一样。摩根大通的摘要（DeepSeek `deepseek-v4-pro` 关闭思考）6 块加一次合并共 67 秒，8 段约 2700 字，覆盖了风险因素、2025 年经营结果、分部业绩、资产负债表和资本、管理层对 2026 年的指引，69 个数字都找到来源。

#### 已实现：招股书问答

```bash
# 取这只股票最新的招股说明书（没有时取招股意向书）
sec ipo ask 688795 "最近三年的营业收入和净利润是多少？"
sec ipo ask 688795 募集资金投向哪些项目 --ai local

# 指定一份巨潮 PDF（sec ipo prospectus 列出链接），也可以是招股意向书
sec ipo ask https://static.cninfo.com.cn/finalpage/2025-11-28/1224820000.PDF 实际控制人是谁 --json
```

- 第一个参数是股票代码、名称或巨潮 PDF 链接，后面的参数合起来是问题（最多 200 字）。按代码时查 IPO 公告，取标题以「招股说明书」结尾的最新一份，没有时取「招股意向书」，末尾括号里的说明（「（注册稿）」「(更新后)」）不计；「招股说明书提示性公告」「招股意向书附录」「招股说明书摘要」不是全文，不选。先校验问题（为空、太长或没有可以查找的词，如「请问是什么」）和模型配置，有问题时不请求新浪和巨潮、不下载 PDF。`--json` 输出 `llm.ProspectusAnswer`：`document_id`、`source_url`、`as_of`（披露日期）、`question`、`page_count`、`pages`（挑出的页）、`sections`（每段文字与 `pages`）、带页码引用的 `text`、`notes`、`check`、模型/配置和缓存元数据。
- 读取：招股书比公告大（科创板、北交所的常有 400 多页、10 MB 左右），`cninfo.ReadProspectus` 用单独的上限：40 MB、1000 页、150 万字，公告摘要的上限不变。巨潮的部分 PDF 在 `%%EOF` 后面还附了一串十六进制字符（森峰激光的招股说明书），解析器要求文件以 `%%EOF` 结尾，解析前去掉，公告摘要也受益。实测摩尔线程 466 页、48 万字和森峰激光 431 页、45 万字，提取各约 2 秒。
- 挑页（`llm/retrieve.go`）：按问题里的词给每页打 BM25 分。中文不分词，用相邻两个汉字作为词，英文和数字按整词；问题先去掉问句说法（「是否」「有哪些」「为什么」「多少」「如何」「是谁」）和「公司」「发行人」「招股说明书」这类每页都有的词（「子公司」保留），再在「的、了、是、和、与、及、或、吗、呢」等虚字处断开，单个字不计，避免「入和」「司最」「否存」这样跨词的组合。「对、有、在」会出现在「对赌」「有限」「存在」这样的实词里，不作断开的字。按分数从高到低取页，每取一页也取下一页（风险因素、财务表格常跨页），总字数不超过 3.6 万、最多 30 页，按页码排序一次发给模型，不分块、不合并。中文约 0.6 token 一字（实测 31141 字为 17905 token），一次请求约 2 万多 token，本地模型（Ollama 等）需要至少 32k 上下文，默认上下文较小时要调大；没有一页包含问题里的词时报错，提示换成招股书里的用语。
- 模型只根据给出的页回答，找不到时直说「给出的页面里没有找到……」，不猜测；每段 `pages` 只能是挑出的页，代码拒绝其他页码。数字只和引用的页核对，每页的核对来源附上这页的单位说明：只认会放大数字的「单位：万元」「（亿元）」这类（「（元）」「单位：%」「（股）」不算），去掉空白再找，表头把单位拆到两行（「销售金额（万⏎元）」）也能认出。跨页的表格（「续表」）常只在第一页写单位，这页没有单位说明时带上前 3 页里最近的单位说明（只带说明，不带那几页的数字）。这些只用在招股书问答，其他摘要的数字核对不变。
- Desktop：「招股说明书」栏目里招股说明书、招股意向书全文的行（`cninfo.ProspectusKind`，和 CLI 选文档的规则一致，列表返回 `askable`）有问答框，本页有这样的行时列表上方可临时选择模型并刷新配置，说明问题和挑出的页面文本会发给所选厂商，本机模型标明不出本机。接口 `POST /api/v1/ai/prospectus/ask` 只接收 PDF 链接、问题和配置名，在读取模型配置、下载 PDF 之前校验链接和问题，和 CLI 共用缓存（回答和提取出的页）。结果显示问题、披露日期、挑出的页数、模型、配置、核对结果，每段的页码链接到原文对应页；改问题不清除上一个回答，提问时才替换；切换模型、列表页或离开页面时取消请求。结果外框（`SummaryResultView`）和页码引用（`PDFSections`）与公告摘要共用。
- 问得宽泛时只覆盖一部分：比如「有哪些主要风险」，风险因素一节有十几页，只能挑到开头几页，`notes` 里说明，建议问得具体一些。
- 缓存在 `~/.sec/cache/ai/prospectus/`，按文档、模型和问题（合并空白后）缓存，结果的 `prompt_hash` 核对提示词；只缓存核对无警告的结果。巨潮 `finalpage` 下的 PDF 不会改动，提取出的页也按文档缓存在同一目录（一份招股书约几 MB），同一份招股书再问别的问题时不再下载和解析 PDF；提取逻辑改动时更新 `prospectusPagesVersion`，旧的页面缓存不再使用。
- 实测 DeepSeek `deepseek-v4-pro`：摩尔线程（关闭思考）问营业收入和净利润、募集资金投向、实际控制人各一次请求 5 到 7 秒，答案和引用页都对，数字都找到来源；森峰激光问前五大客户（开着思考）约 2.5 分钟，列出四个报告期的前五大客户、销售金额和占比，79 个数字都找到来源（加上续表带单位、单位拆行这两条之前有 15 个金额报找不到来源）。

### 问答：sec ask 与 Desktop 对话面板

- agent loop 在 `llm` 包里实现：模型返回工具调用 → 从 `aitool` 注册表执行 → 结果回传，最多 8 轮，单次工具调用 30 秒超时，整轮可取消（CLI 用 Ctrl-C）。
- CLI：`sec ask "<问题>"` 单次问答，stderr 逐行显示调用了哪个工具和截止日期，stdout 输出回答和数字核对结果；`--code <代码>` 带入证券上下文。第一版不做多轮交互。
- Desktop：对话面板显示每一步调用的工具、参数和截止日期，回答下方显示数字核对结果；当前研究页的证券作为上下文默认带入，用户可以去掉。
- 对话历史只保存在内存，CLI 命令结束或 Desktop 关闭窗口即清空；以后要保存再单独设计。

#### 已实现：sec ask

```bash
sec ask "贵州茅台最近 5 年的营业收入和净利润"
sec ask 现在的估值处于历史什么位置 --code 600519
sec ask "美国最新的 CPI 同比是多少" --ai local --json
```

- 实现见 `llm/ask.go` 的 `Asker`：工具来自 `aitool.Default(macro.AISource())`，和 `sec mcp` 相同；系统提示词是 `system.md` 加上 `llm/prompts/ask.md`（版本 `ask-v3`，加入追问时从 `ask-v2` 升级），要求先查数据再回答、写明每项数据的截止日期、不同日期的数据不拼在一起计算，并用纯文本回答（终端和 Desktop 都按原样显示，不用 Markdown 标题、加粗和表格）。模型返回工具调用就执行、把结果按调用顺序发回，没有工具调用时就是回答。同一轮的多个调用同时执行，最多 4 个（`maxParallelTools`，和摘要分块的并发数一致），每个调用结束时显示一行，所以终端和 Desktop 按结束顺序显示（Desktop 回答完成后也不按调用顺序重排），`steps` 仍按调用顺序；取消后还没开始的调用不再执行；工具 panic 只算这次调用失败（`aitool.NewRegistry` 给每个工具包上 recover，`sec mcp` 和 Desktop 也一样；超时后才 panic 的也报执行出错，不报超时），交给模型的是「<工具名> 执行出错」，错误日志只记 panic 的值，堆栈只在 Debug 级别记录，不夹在 `sec ask` 的进度行里。工具自己另起的 goroutine（`sina.ResolveAll`、`financials.Analyze`、`valuation.Analyze`、`valuation.AnalyzeUS`、`edgar.CoverShares`/`ClassEarnings` 的并发请求）也会接住 panic（`utils.Recover`）并转成这一项的错误，不会让进程退出；可选子任务（如分红核对、行业信息）panic 时只降级跳过该附加项，其余数据照常返回。`sec ask` 自己的代码（查找工具、编码结果）panic 时也只算这次调用失败。同时执行的调用共用缓存：同一轮同时查一家美股的财报和估值时，SEC XBRL 数据只下载一次（`edgar.FactsCache` 合并同时进行的下载）；巨潮股票列表缓存先写临时文件再改名，不会读到写了一半的文件。最多请求 8 轮：第 7 轮的工具结果后面附一句「下一轮不能再调用工具，用已经取到的数据回答」，不丢掉已经查到的数据；第 8 轮仍在调用工具时才报错，提示把问题问具体。工具结果编码时不转义 HTML（`MD&A`、`S&P 500`），和 `sec mcp` 一致。
- 工具失败不中断问答：参数错误、上游失败、没有这个工具、单次调用超过 30 秒，都把原因作为出错的工具结果发给模型，让它改参数或在回答里说明哪项数据没有取到。Ctrl-C 或总时限（10 分钟）取消正在进行的模型请求和工具调用（同一轮的调用都停下后才返回），分别报「已取消」和「超过 10 分钟没有完成」。
- 截止日期：每次工具调用记下结果的 `as_of`（搜索结果、日期各不相同的结果没有），成功的调用按「工具 截止日期」去重放在 `data_dates`。用到的截止日期不止一个时，代码在说明里逐项列出（如 `get_quote 2026-11-17、get_financials 2026-09-30`），提醒不同日期的数据不能直接比较或计算；不靠模型自己说明。
- 数字核对用问题和本次成功的工具结果作来源；出错的结果不算，错误说明里常有模型自己给的参数，算进来源会让编出来的数字也能核对上。模型没有调用工具时说明回答没有用到 sec 的数据。免责声明由代码附上：工具结果自带的（如估值的「不构成投资建议」）去重后加上通用说明。
- 问题最多 500 字，`--code` 最多 32 字、不能换行，写进问题前面作为证券上下文，由模型决定怎么查；问题或 `--code` 不能用时不读模型配置。不缓存：行情等数据随时在变。
- CLI：stderr 逐行显示工具调用（轮次、工具、参数、截止日期或失败原因、耗时），stdout 输出回答、各工具的数据截止日期、核对结果、说明和免责声明；`--json` 输出 `llm.Answer`（含 `steps`）。还没有调用过工具时模型接口就返回 400 或 422，提示模型可能不支持工具调用，用 `sec config ai test` 检查；调用过工具之后的 400 是别的原因（如超过上下文长度），不给这个提示。
- CLI 不流式输出，回答完整生成后才显示。回答质量用离线评测集手动检查，见「测试」。
- 实测 DeepSeek `deepseek-v4-pro`：问招商银行的股价和市盈率历史位置，第一轮就同时调用 `search_security`、`get_quote`、`get_valuation`，共 2 轮约 8 秒，23 个数字都找到来源；问贵州茅台的市值和最近一季净利润，先搜索再取行情和单季财务，回答说明行情里没有市值，代码列出两个不同的截止日期。

#### 已实现：Desktop 对话面板

- 左侧导航「AI 问答」，`POST /api/v1/ai/ask` 用 `llm.Asker` 和同样的工具、提示词，界面和接口见 [Desktop 文档](desktop.md#ai-问答对话面板)。
- 追问：同一对话的问题带上最近 5 轮问答，见下面的「追问」；`sec ask` 仍是单次问答。
- 接口用 SSE 逐条发送工具调用（`step`），回答完整生成后才发送（`done`），正文不逐字流式输出。
- 研究页选中的证券默认作为 `code` 带入，可以去掉；还没调用工具就被拒绝（400、422）时提示可能不支持工具调用，可以在设置页测试连接。

#### 已实现：追问

- 历史保存在 Desktop 服务端的内存里：页面为每个对话生成一个 id（32 位十六进制随机数），请求只带 `conversation` 和新问题，接口仍然不接受浏览器提交的历史回答、工具结果或提示词，页面不能伪造前面的回答。回答送到页面后服务端记下这一轮（`llm.AskTurn`），失败、取消或没送到（连接已断开）时不记；每个对话只留最近 5 轮（`llm.MaxAskHistory`），最多保留 20 个对话，超过时丢掉最久没用的，关闭 Desktop 即清空。同一个对话一次只回答一个问题：上一个问题还没结束时最多等 5 秒（取消后马上追问时，上一个请求还在收尾），仍未结束返回 409。不带 `conversation` 时和以前一样单独回答。
- 发给模型的是前几轮的问题（带各自的证券上下文）和回答，以及新问题前面的一段说明：每轮调用过的工具（名字、参数、截止日期或失败），并要求前面回答里写出的数据可以引用但要写明截止日期，没有写出的数据（包括同一次查询结果里的其他字段）必须重新调用工具。工具结果不再发给模型：一轮常有 5—20 KB，几轮下来本机模型的上下文放不下。
- 数字核对的来源：前几轮的问题和成功的工具结果（只留在本机），加上这一轮的问题和工具结果。前面回答里模型自己写的数字、追问说明里模型给的工具参数不算来源，前面没核对上的数字追问时仍然核对不上。这一轮没有调用工具、前几轮有成功的工具调用时，说明写「回答里的数据来自前面几轮的查询」，不再写「没有用到 sec 的数据」；前几轮也没查到数据时仍然写后者。「数据截止」和截止日期不同的提醒只看这一轮的工具调用：代码分不出回答引用了前几轮的哪些数据，引用时由模型按说明写明截止日期。`llm.Answer.history` 是带上的前几轮个数，界面显示在回答上方；单独提问时不输出（`sec ask --json` 的结果不变）。
- 实测 DeepSeek `deepseek-v4-pro`：先问招商银行的市盈率历史位置，追问「那市净率呢」「刚才这两个指标哪个分位更高」，后两问不再查询，直接用第一轮的结果回答。说明里还没有「没有写出的数据必须重新调用工具」时，模型补了第一轮回答里没写的市净率历史区间，数字核对标出了这两个数；加上这句后追问区间会重新调用 `get_valuation`，两次对话的数字全部找到来源。

## 测试

- **CI 不调用真实模型**：`llm` 包提供假的 `Client`，按脚本返回文本或工具调用，用来测试 agent loop、提示词组装、数字核对和错误处理。
- **工具输出**：用 `gock` 录制上游响应，对精简输出做 golden 测试，确认派生值、`notes`、`as_of` 和输出预算。
- **sec mcp**：在测试里用内存管道启动 server，测试 `tools/list` 和 `tools/call`。
- **配置**：`config` 包测试 `ai` 段的读写、校验和旧文件兼容；多个配置的增删改、`default` 校验、Key 读取顺序；Key 加密解密往返、篡改密文、密文复制到其他配置、`secret.key` 丢失和权限过宽的报错；测试在临时目录里进行，不碰真实的 `~/.sec`。
- **CLI 入口**：用假客户端测试 `--explain`、`--summary`、`sec ask` 的终端输出和 `--json`。
- **回答质量**：离线评测集放在 `testdata/aieval/`，每条包含问题、期望调用的工具、必须出现的口径说明、禁止出现的词；用 `go run ./scripts/aieval` 对真实模型手动运行，输出数字核对失败率和违规次数，不进 CI。

### 离线评测集

```bash
go run ./scripts/aieval                         # 默认模型配置，跑全部问题
go run ./scripts/aieval -ai ds -run valuation   # 指定配置，只跑 id 匹配的问题
go run ./scripts/aieval -json > result.json     # 每条的完整回答（llm.Answer）、检查结果和汇总
```

- 评测集是 `testdata/aieval/ask.json`，每条有 `id`、`question`、可选的 `code`（和 `sec ask --code` 一样），以及 `tools`（必须调用的工具）、`must`（回答里必须出现的词，如口径）、`forbid`（不能出现的词）。`tools` 和 `must` 的每一项可以用 `|` 写几个候选，出现其中一个即可，比如 `"get_quote|get_valuation"`、`"营业收入|营收"`。第一版 14 条，覆盖每个工具、A 股和港股、美股、宏观，以及荐股、新闻和预测这类超出数据范围的问题；之后加了巴菲特质量指标的 3 条（ROE 是否稳定、所有者收益、市场隐含增长率），共 17 条。这 3 个问题在 CI 里另有一个假模型测试（`aitool/ask_example_test.go`）：用示例数据走一遍真实的 `get_quality`、`get_owner_earnings` 和 `llm.Asker` 工具循环，检查调用了哪个工具、回答里的数字都能和工具结果核对上，编造的数字会被标出。看透盈余的示例问题（“我的持仓一年替我赚了多少钱？”）依赖用户自己的自选持仓，没有放进评测集，只在 `aitool/ask_example_test.go` 里用示例持仓（贵州茅台 100 股、沪深300ETF 1000 股）走一遍 `get_portfolio_lookthrough`，检查数字核对通过、编造的数字和买卖建议会被标出。
- 脚本用和 `sec ask` 相同的 `llm.Asker` 和工具逐条回答，读取模型配置的方式也一样（`ai` 段无效时停下）；模型接口出错只显示 `llm.PublicError` 的部分，厂商的错误正文可能回显 Key，不写进终端和 `-json` 的结果。每条完成后在 stderr 显示一行（通过或违规项、请求轮数、调用的工具、数字核对、耗时），最后输出汇总；有问题没通过或出错时退出 1。
- 违规：缺少工具、缺少必须词、出现禁止词、`llm.Verify` 发现的投资建议用语、回答达到输出上限被截断，以及成功的工具结果的 `as_of` 在回答里没写出（提示词要求写明每项数据的截止日期；接受 `2026-11-17`、`2026年11月17日`、`2026/11/17` 等写法，月度数据接受 `2026-10`、`2026年10月`，季度数据接受 `2026Q3`、`2026年第三季度` 等，比较时忽略空格）。数字核对单独统计：有找不到来源的数字的回答比例和数字比例，用来看核对的误报率，不算违规。
- CI 只校验评测集本身（`scripts/aieval` 的测试）：id 唯一，问题和 `code` 能被 `sec ask` 接受，工具名都存在，候选不为空；评分和汇总用假的模型测试。
- 2026-11-18 用 DeepSeek `deepseek-v4-pro`（`ask-v2`）跑一遍：通过 13/14，215 个数字全部找到来源，截止日期都写出。没通过的是荐股问题：回答拒绝了（「我不能回答「现在是否适合买入」」），但 `llm.Verify` 把引用问题里的「买入」算成建议用语。之后的几次运行还出现了「关于你问的「目标价」」「不能给出买入、持有或卖出的建议」「也不能给目标价——这类买入/卖出/目标价判断」这几种误报，按上面的否定范围修正。

## 拆分顺序与完成标准

| 顺序 | PR | 完成标准 |
| --- | --- | --- |
| 1 | Agent Skill 与文档（已完成，见[使用说明](agent-skill.md)） | 一份 SKILL.md，说明各命令用 `--json`、macro 用 `--standard-json`，以及口径说明和不给建议的要求；不改 Go 代码 |
| 2 | `aitool` 注册表与 `sec mcp` | 先做框架和 `get_quote`（已完成，见 [sec mcp](mcp.md)），其余 6 个工具一个一个 PR；每个工具的精简输出带测试；`sec mcp` 能在 Claude Code 里列出并调用工具 |
| 3 | 共用 AI 配置 | `config.json` 的 `ai` 段和多个模型配置、Key 加密存储和 `secret.key`、`sec config ai` 子命令（`test` 除外）；不调用模型 |
| 4 | `llm` 抽象 | 两种接口的适配器和假客户端、数字核对模块、`sec config ai test` 测试连接、各命令的 `--ai` 参数 |
| 5 | Desktop 模型设置 | 设置页编辑 `ai` 段、保存 Key、测试连接、隐私提示 |
| 6 | 估值解读 | `llm` 里的解读逻辑和缓存，CLI `--explain`；用假客户端测试提示词组装和核对 |
| 7 | Desktop 估值「解读」按钮 | 接口和按钮，复用第 6 项 |
| 8a | 巨潮公告摘要 | PDF 分块和页码引用，CLI `--summary` 和 Desktop 按钮 |
| 8b | 美股 8-K 事项摘要 | 按 Item 切分，CLI 和 Desktop 入口 |
| 8c | 10-K Risk Factors 和 MD&A | 章节切分和确定性逐年对比，CLI 和 Desktop 入口 |
| 8d | 招股书 PDF 问答 | 关键词检索和页码引用，`sec ipo ask` 和 Desktop 问答框 |
| 9 | `sec ask` | agent loop、工具调用展示、取消；评测集第一版 |
| 10 | Desktop 对话面板 | 复用第 9 项的 agent loop，界面展示 |

功能先在 `llm/` 里实现并接上 CLI 入口，再单独提 PR 接 Desktop 界面，每个 PR 更小，也让逻辑先在 Linux CI 上测过。第 8 组的四项互不依赖，可以按需要调整顺序；单项改动不大时，CLI 和 Desktop 入口可以放在同一个 PR 里。
