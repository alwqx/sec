# 使用统计与隐私说明（Telemetry）

`sec` 的使用统计用于了解常用功能分布、各平台/版本覆盖情况与端到端耗时表现，帮助确定迭代优先级和性能优化方向。

> **上报范围说明**：只有**官方 Release 构建**（构建时注入了上报端点）且统计处于开启状态（**默认开启**，可随时关闭）时，才会把本地队列中的事件异步上报到 `https://telemetry.alwq.xyz/v1/events`。本地开发构建（`go build`、`go run`，版本为空或 `dev`）与第三方自编译版本未注入端点，**永远不会发起任何上报请求**。当前已接入 CLI、MCP、Desktop 与 `sec web`。

## 设计原则

1. **默认开启（Opt-out），随时可关**：所有入口（CLI、Desktop、Web、MCP）在 `~/.sec/telemetry/state.json` 尚不存在且未被环境变量禁用时，默认记录匿名使用与性能统计；执行 `sec config telemetry off`、在 Desktop / `sec web` 设置页关闭，或设置 `DO_NOT_TRACK=1` / `SEC_TELEMETRY=0`，即可立即并持久关闭。
2. **首次透明提示**：CLI 在交互式终端中首次初始化 `state.json` 时，向 **stderr** 打印一行提示（说明默认开启、不含证券代码/自选/AI 对话，并给出关闭命令与本文档）。提示只出现一次，绝不写入 stdout，不影响 `--json` 输出与管道；非交互脚本与 `sec mcp` 不输出任何提示。
3. **Fail-Closed（异常即关闭）**：状态文件**存在**但读取失败、JSON 损坏、包含未知或非法字段，或文件锁超时，**一律视为关闭**，且不会被自动修复或覆盖，避免因文件损坏让已关闭的用户被重新开启。
4. **独立状态存储，防旧版覆盖**：统计状态独立保存在 `~/.sec/telemetry/state.json`，**绝不写入 `~/.sec/config.json`**，避免旧版 CLI 或 Desktop 保存邮箱/AI 配置时静默抹除开关状态。
5. **强白名单与代码级脱敏**：仅允许预定义事件名、预定义属性键及受控枚举/数值/布尔值，拒绝任意自由文本与原始错误信息。
6. **完全透明可审计**：本地待发事件以明文 JSONL 存储在 `~/.sec/telemetry/queue.jsonl`，随时可通过 `sec telemetry inspect` 原样查看，并可随时重置标识或清空队列。

## 开关优先级

判定当前是否允许记录事件时，按以下优先级**从高到低**求值：

| 优先级 | 来源 | 生效条件 | 说明 |
| --- | --- | --- | --- |
| 1（最高） | `DO_NOT_TRACK` | 非空且不为 `0`、`false`（忽略大小写与首尾空白） | 遵循 [consoledonottrack.com](https://consoledonottrack.com/) 标准，强制关闭 |
| 2 | `SEC_TELEMETRY` | 值为 `0`、`false`、`off` 或 `no`（忽略大小写与首尾空白） | `sec` 专用环境变量，强制关闭 |
| 3 | `CI` | 值为 `1` 或 `true`（忽略大小写与首尾空白） | CI / 自动化测试环境自动关闭 |
| 4 | `~/.sec/telemetry/state.json` | 文件**不存在** → 默认开启；文件可读且格式严格合法 → 以 `enabled` 为准；文件存在但损坏/非法/加锁超时 → 关闭（Fail-Closed） | 仅在未被上述环境变量关闭时生效 |

> 环境变量**只用于强制关闭**，不会强制开启统计（例如设置 `SEC_TELEMETRY=1` 不会绕过 `state.json` 中的 `enabled: false`）。

## 本地存储与队列治理

所有文件均位于 `~/.sec/telemetry/`（Windows 下读取 `USERPROFILE`，缺失时兼容 `HOME`），读写均通过独立 `.lock` 文件（`flock`）与临时文件原子重命名保护，适配并行 CLI / Desktop / Web / MCP 进程：

| 文件 | 用途 | 治理规则 |
| --- | --- | --- |
| `~/.sec/telemetry/state.json` | 保存 `enabled`、`install_id`、`updated_at` | 只读查询（`status`、设置页读取等）不会创建目录或文件；首次记录事件或上报时，在文件锁内二次确认文件仍不存在后原子创建 `{"enabled": true, "install_id": <随机 UUID v4>, "updated_at": <now>}`，若并发进程已写入 `enabled: false` 则严格尊重、绝不覆盖；解析启用严格校验（拒绝大小写变体或重复键、未知字段、非法 UUID 与非法时间戳） |
| `~/.sec/telemetry/queue.jsonl` | 本地待发事件队列（每行一条紧凑 JSON） | 写入时使用短锁超时并在锁内二次确认开关状态，按 FIFO 自动裁剪至 **≤ 500 条** 且 **≤ 1 MiB**；读取与写入均严格复验白名单（丢弃含未知字段或篡改内容的行）并过滤超过 **7 天** 的过期记录 |

### 关于 `install_id`

- `install_id` 是在首次初始化 `state.json`、开启统计或执行 `sec telemetry reset-id` 时由 `crypto/rand` 生成的随机 UUID v4，**不含任何硬件指纹（MAC 地址、磁盘序列号等）、主机名或用户信息**。
- 它是一个用于统计活跃度与留存的**可重置随机安装标识（假名标识）**，而非不可关联的一次性值；你可以随时执行 `sec telemetry reset-id` 更换为全新的随机 UUID v4。

## 收集白名单

### 公共事件信封（Envelope）

| 字段 | 说明 |
| --- | --- |
| `event_id` | 随机 UUID v4，用于服务端幂等去重 |
| `timestamp` | UTC RFC3339 时间戳 |
| `event` | 固定事件名枚举 |
| `surface` | 来源端枚举：`cli`、`desktop`、`web`、`mcp` |
| `app_version` | 版本号（由本包按构建版本填充，本地开发构建为 `dev`，不接受调用方传值） |
| `os` / `arch` | 操作系统与 CPU 架构（由本包按 `runtime.GOOS` / `runtime.GOARCH` 填充，不接受调用方传值） |
| `is_tty` | 是否交互式终端（区分人工操作与脚本/Agent 调用） |
| `props` | 受事件级白名单约束的属性字典（所有字符串 ≤ 64 字节且禁止控制字符） |

### 允许的事件与属性

| 事件名 | 允许的属性键与约束 |
| --- | --- |
| `cli_command` | `command`（已注册 CLI 命令路径显式白名单，与 Cobra 命令树同步）、`duration_ms`、`ok`、`error_kind`、`market`、`has_json`、`has_explain`、`has_backtest`、`has_summary`、`has_standard_json` |
| `mcp_tool` | `tool`（已注册 MCP 工具名显式白名单，与 `aitool` 注册表同步）、`duration_ms`、`ok`、`error_kind`、`market` |
| `app_launch` | `startup_ms`、`mode`（`desktop`/`web`）、`theme`（`light`/`dark`/`system`）、`has_ai` |
| `page_view` | `page`（导航页枚举）、`tab`（研究页 Tab 枚举，含 `company`）、`market`、`render_ms` |
| `api_request` | `route`（已注册 `/api/v1/*` 路由模板显式白名单，与 `desktop/app` 路由表同步）、`status_code`（100–599）、`duration_ms`、`ok`、`error_kind` |
| `ui_action` | `action`（固定交互枚举）、`page`、`tab`、`market`、`duration_ms`、`ok` |
| `ui_error` | `boundary`（错误边界枚举）、`error_kind`、`page`、`tab` |

### 错误分类枚举（`ClassifyError`）

错误在本地即通过 `telemetry.ClassifyError(err)` 映射为以下 9 个固定枚举之一，**严禁记录原始 `err.Error()` 文本**：

`canceled` · `timeout` · `upstream_4xx` · `upstream_5xx` · `network` · `parse_error` · `invalid_arg` · `not_found` · `other`

### 市场维度枚举（`market`）

仅记录粗粒度市场分类，不涉及具体标的：

`cn` · `hk` · `us` · `fund` · `macro` · `fx` · `metal` · `commodity` · `bond` · `other`

## 严禁收集红线

以下信息在设计、白名单校验与代码审查层面均被**严格禁止收集**：

- **具体证券与基金代码**（如 `SH600036`、`HK00700`、`$AAPL`）及**搜索关键词**
- **自选列表、持仓股数、投资笔记、标签与检查清单内容**
- **AI 提问内容、模型回答文本、API Key、自定义模型 URL 与配置名**
- **SEC EDGAR 联系邮箱**
- **本地文件路径、下载目录、本机用户名、主机名、硬件指纹**
- **原始 `err.Error()` 文本与完整错误堆栈**
- **客户端原始 IP 地址**（接收端 Cloudflare Worker 仅保留粗粒度国家代码，转发时显式抹除原始 IP，PostHog 侧开启 Discard client IP data）

## CLI 管理与透明审计命令

```shell
# 查看当前生效状态、配置开关、环境变量覆盖、install_id 与队列条数
sec config telemetry status
sec config telemetry status --json

# 关闭或重新开启使用统计（默认开启；仅写入 ~/.sec/telemetry/state.json，关闭后持久保持直至再次开启）
sec config telemetry off
sec config telemetry on

# 原样查看本地待发队列内容（自动过滤超过 7 天的过期记录）
sec telemetry inspect
sec telemetry inspect --json

# 重置随机 install_id（生成全新 UUID v4，同时清空旧标识下尚未发送的队列）
sec telemetry reset-id

# 清空本地待发队列
sec telemetry clear
```

`sec config telemetry status` 会区分「默认开启（尚未生成状态文件）」「已开启」「已手动关闭」「被环境变量禁用」与「状态文件异常（Fail-Closed）」。运行 `sec config` 查看配置概览时也会显示一行 `telemetry` 摘要，而 `sec config --json` 保持原有 `~/.sec/config.json` 结构不变。

## 异步上报（Release 构建）

### 构建门控

- 上报端点是编译期变量 `github.com/alwqx/sec/telemetry.Endpoint`，**默认为空字符串**；仅 Release CI 通过 `-ldflags -X github.com/alwqx/sec/telemetry.Endpoint=...` 注入（读取仓库变量 `SEC_TELEMETRY_ENDPOINT`，默认 `https://telemetry.alwq.xyz/v1/events`）。
- `Endpoint` 为空，或 `version.Version` 为空 / `dev` 时，`Flush` 硬性跳过，不发起任何网络请求。
- 环境变量强制关闭（`DO_NOT_TRACK` / `SEC_TELEMETRY` / `CI`）、`state.json` 中 `enabled: false` 或状态文件异常时同样不上报；已在队列中的事件也不会在关闭状态下发出。
- CLI（`build-go-binary` 矩阵）、macOS Desktop、Windows Desktop（`desktop/build-windows.sh`）三处 Release 构建都必须注入端点：`telemetry/release_injection_test.go` 在每次 CI 中校验构建脚本，两个 Desktop 构建步骤还会用 `go version -m` 校验产物确实写入了端点，避免某个平台静默无数据。

### 发送流程

| 环节 | 规则 |
| --- | --- |
| 触发（CLI） | 命令结束后，若队列积压 **≥ 10 条**，或距上次尝试上报（记录在 `~/.sec/telemetry/flush.meta`）**≥ 10 分钟**（两次尝试之间至少间隔 1 分钟，离线或被限流时自动退避），拉起隐藏子命令 `sec telemetry flush`。子进程脱离进程组（Unix `Setsid`，Windows `CREATE_NEW_PROCESS_GROUP \| DETACHED_PROCESS`），不继承 stdin/stdout/stderr，主命令**零等待**退出。`sec upgrade` 只记录不拉起，避免 Windows 上子进程占用旧 exe 推迟替换 |
| 触发（MCP） | `sec mcp` 在进程内后台检查（每次工具调用后与每 10 分钟一次），同一时刻最多一个上报任务，不阻塞工具响应，且**绝不向 stdout 写任何字节** |
| 去重 | 独立发送锁 `~/.sec/telemetry/flush.lock` 使用非阻塞 `TryLock`，并发进程拿不到锁立即退出 |
| 分批 | 单批 ≤ 50 条且请求体 ≤ 60 KB；单次请求超时 3 秒，**不做阻塞重试**；单次最多 10 批 |
| 成功 | 收到 `2xx` 后在队列锁内按 `event_id` 原子移除已发送条目，发送期间新追加的事件保留 |
| 失败 | 网络错误、超时、`3xx`（不跟随重定向，避免 POST 被改成 GET 后误判送达）、`5xx`、`408`、`429` 等保留队列下次补发；`400` / `413` / `422` 表示批次内容被接收端永久拒绝，丢弃该批以免队首长期阻塞（7 天过期与 500 条上限仍然兜底） |
| 输出 | 全程静默，不向 stdout/stderr 打印；仅在 `sec telemetry flush --debug` 时输出 `slog.Debug` |

### 上报协议

`POST /v1/events`，`Content-Type: application/json`：

```json
{"events":[{"event_id":"<uuid v4>","install_id":"<uuid v4>","event":"cli_command","surface":"cli","app_version":"v0.4.18","os":"darwin","arch":"arm64","is_tty":true,"timestamp":"2026-12-16T00:00:00Z","props":{"command":"quote","duration_ms":120,"ok":true,"has_json":false}}]}
```

- 队列中的事件不保存 `install_id`，发送时按当前 `state.json` 附加；`sec telemetry reset-id` 会在同一把队列锁内先清空待发队列、成功后再写入新标识（清空失败则不重置），保证重置前的旧事件不会以新标识上报。
- 本地开发构建（`app_version=dev`）写入共享队列的事件只供本地审计，正式版上报前会把它们从队列移除，绝不发出。
- 队列跨版本兼容：读取与写回队列时继续执行严格白名单复验（“重写即净化”），旧版本进程可能丢弃它不认识的新版本命令或字段——这是偏安全的取舍，宁可少统计也不发出未经当前版本白名单校验的内容。

### 采集入口

- **CLI**：每条命令结束时记录 `cli_command`：`command` 为命令路径枚举（如 `quote`、`macro cn cpi`，**不含任何位置参数**）、`duration_ms`、`ok`、`error_kind`（经 `ClassifyError` 分类，绝不上传 `err.Error()`）、`is_tty`（stdout 与 stdin 均为终端）以及 `has_json` / `has_explain` / `has_backtest`。`web`、`mcp`、`telemetry`、`config telemetry` 及其子命令，以及任意命令的 `--help` 调用不记录（常驻会话时长不是命令耗时，管理命令避免重复计数与递归上报；新用户查看状态或关闭方法时不会因此初始化 `state.json`、生成 `install_id` 或入队事件）；`watch` 子命令正常记录，但不含股票代码。
- **MCP**：每次工具调用记录 `mcp_tool`：`tool`（工具名）、`duration_ms`、`ok`、`error_kind`，不含工具参数。
- **Desktop / `sec web`**（共用 `desktop/app` 与 `desktop/ui`，`surface` 由后端按运行形态填为 `desktop` 或 `web`，前端无法指定）：
  - `app_launch`：进程启动、工作台服务就绪后记录一次，`mode` 为 `desktop` / `web`，`startup_ms` 为进程启动到服务就绪的耗时（更新重启时不含等待旧版本退出的时间）。
  - `api_request`：HTTP 中间件记录 `/api/v1/*` 的 `route`、`status_code`（只记大类 `200` / `400` / `500`）、`duration_ms`、`ok`。`route` **只取 Go `ServeMux` 匹配后的 `r.Pattern`**（如 `PUT /api/v1/ai/profiles/{name}`），绝不读取 `r.URL.Path` 与查询参数，证券代码、搜索词与 AI 配置名不会进入队列。高频轮询与管理自身的 `GET /api/v1/quotes`、`GET /api/v1/version`、`/api/v1/telemetry*` 不记录。客户端中途取消（handler 未写响应，或因取消导致上游失败而写了 5xx）时记 `ok=false`、`error_kind=canceled` 且不填状态码；handler panic 时按 `500` 记录后再交给兜底恢复；鉴权失败（403）的请求不记录，避免本机无 token 的进程挤掉队列中的真实数据。
  - 前端事件经同源 `POST /api/v1/telemetry` 上报，见下文。
  - 事件先进入内存有界队列（最多 256 条，超出丢弃），入队时记下发生时间；后台 goroutine 攒批（满 32 条或首条到达后 2 秒）后通过 `Store.RecordBatch` 一次加锁、一次读写落盘，校验、开关二次确认与裁剪语义与逐条写入相同，不阻塞接口响应；写入后按阈值/间隔在进程内后台上报（同一时刻最多一个），并每 10 分钟检查一次。
  - 退出时冲刷（会等待后台正在写入的一批完成）：Desktop 窗口关闭（`w.Run()` 返回）后、自动更新 `secRestartForUpdate` 启动新版本前，以及 `sec web` 收到退出信号优雅停机后，先写入内存中的待写事件，再执行最多 **1.5 秒** 的上报，超时直接放弃，不卡住关闭。已知限制：macOS 从 Dock 或菜单（⌘Q）退出、系统注销时，Cocoa 可能直接结束进程而 `w.Run()` 不返回，这时不会冲刷，尚在攒批窗口内（最多 2 秒）的事件随之丢失；未发送的事件留在本地队列，下次启动或任一 CLI 命令按阈值/间隔补发。工作台内重置安装标识或关闭统计时会一并丢弃内存中尚未落盘的事件；但在另一个进程里执行 `sec telemetry reset-id` / `clear` 时，正在运行的 Desktop / `sec web` 内存中最多 2 秒的待写事件仍可能随后落盘（关闭统计后落盘前会二次确认开关，不会写入）。

### Desktop / Web 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/v1/telemetry/settings` | 当前状态：`enabled`（实际生效）、`config_enabled`（`state.json` 开关，文件缺失时为默认开启 `true`）、`state_exists`（是否已生成 `state.json`）、`disabled_by_env` / `disabled_reason`（环境变量强制关闭时）、`install_id`、`queue_count`、`state_error`；不返回本地文件路径 |
| PUT | `/api/v1/telemetry/settings` | 严格 JSON `{"enabled": true\|false}`（拒绝未知字段与多余内容），写入共享的 `~/.sec/telemetry/state.json`，与 `sec config telemetry on\|off` 等价，返回最新状态 |
| POST | `/api/v1/telemetry/reset-id` | 重置随机 `install_id`（同 `sec telemetry reset-id`，同时清空旧标识下未发送的队列），返回最新状态 |
| POST | `/api/v1/telemetry` | 接收前端事件，成功返回 `204`；统计关闭时同样校验但不入队 |

全部接口要求 token cookie 鉴权；`PUT /api/v1/telemetry/settings`、`POST /api/v1/telemetry/reset-id` 与 `POST /api/v1/telemetry` 另外校验同源（带 `Origin` 时须与 `Host` 一致，带 `Sec-Fetch-Site` 时须为 `same-origin`），请求体上限 4 KiB。`SameSite=Strict` 的 cookie 不区分端口，同源校验用于防止本机其他端口的页面调用这些接口。

前端事件只允许 `event` 与 `props` 两个顶层字段，属性在 telemetry 包白名单之上再收紧为：

| 事件 | 必填 | 允许的属性 |
| --- | --- | --- |
| `page_view` | `page` | `page`、`tab`、`market`、`render_ms` |
| `ui_action` | `action` | `action`、`page`、`tab`、`market`、`duration_ms`、`ok` |
| `ui_error` | `boundary` | `boundary`、`page`、`tab`（**拒绝 `message`、`stack` 与 `error_kind`**） |

其他事件名、未知字段（含 `surface`、`install_id`）、非枚举值或负数一律返回 `400` 且不入队；`app_version`、`os`、`arch`、`surface` 由 Go 补齐，`install_id` 在上报时附加。

### 前端（`desktop/ui/src/telemetry.ts`）

- 挂载前（`main.tsx`）读取 `GET /api/v1/telemetry/settings`，只有 `enabled` 为 true 时才发送；读取前最多缓存 20 条，读取失败视为关闭。设置页切换开关后立即生效；应用运行中用 CLI 改了开关，打开设置页即同步。
- `page_view`：10 个导航页（`watch`→`watchlist`、`ask`→`ai`，其余同名）与研究页 8 个个股栏目（选中证券时才带 `tab`）。首个页面浏览带 `render_ms`，即本地工作区读取完成（首次可交互）的耗时。
- `ui_error`：`ErrorBoundary` 捕获渲染错误时只发送边界名（`app` 整个应用、`page` 导航页、`panel` 研究页栏目、`component` 局部组件），不发送错误信息与堆栈。
- 使用 `fetch` + `keepalive` 发送，全部静默失败，不影响界面；不引入任何第三方埋点 SDK。
- 设置页「使用统计与性能改进」面板：关闭/开启按钮（默认开启，点击关闭立即持久化 `enabled: false` 并停止发送；环境变量强制关闭时置灰并说明原因）、显示并可重置安装标识（需二次确认）、本机待发送条数，以及「会收集 / 绝不收集」说明。
