# 使用统计与隐私说明（Telemetry）

`sec` 的使用统计用于了解常用功能分布、各平台/版本覆盖情况与端到端耗时表现，帮助确定迭代优先级和性能优化方向。

> **上报范围说明**：只有**官方 Release 构建**（构建时注入了上报端点）且**用户主动开启**统计时，才会把本地队列中的事件异步上报到 `https://telemetry.alwq.xyz/v1/events`。本地开发构建（`go build`、`go run`，版本为空或 `dev`）与第三方自编译版本未注入端点，**永远不会发起任何上报请求**。当前已接入 CLI 与 MCP；Desktop / Web 将在后续版本接入。

## 设计原则

1. **默认关闭（Opt-in）**：所有入口（CLI、Desktop、Web、MCP）默认不采集、不记录任何事件，仅在用户主动开启后生效。
2. **Fail-Closed（异常即关闭）**：状态文件缺失、读取失败、JSON 损坏、包含未知或非法字段，或文件锁超时，**一律视为关闭**，绝不因异常误开启采集。
3. **独立状态存储，防旧版覆盖**：统计状态独立保存在 `~/.sec/telemetry/state.json`，**绝不写入 `~/.sec/config.json`**，避免旧版 CLI 或 Desktop 保存邮箱/AI 配置时静默抹除开关状态。
4. **强白名单与代码级脱敏**：仅允许预定义事件名、预定义属性键及受控枚举/数值/布尔值，拒绝任意自由文本与原始错误信息。
5. **完全透明可审计**：本地待发事件以明文 JSONL 存储在 `~/.sec/telemetry/queue.jsonl`，随时可通过 `sec telemetry inspect` 原样查看，并可随时重置标识或清空队列。

## 开关优先级

判定当前是否允许记录事件时，按以下优先级**从高到低**求值：

| 优先级 | 来源 | 生效条件 | 说明 |
| --- | --- | --- | --- |
| 1（最高） | `DO_NOT_TRACK` | 非空且不为 `0`、`false`（忽略大小写与首尾空白） | 遵循 [consoledonottrack.com](https://consoledonottrack.com/) 标准，强制关闭 |
| 2 | `SEC_TELEMETRY` | 值为 `0`、`false`、`off` 或 `no`（忽略大小写与首尾空白） | `sec` 专用环境变量，强制关闭 |
| 3 | `CI` | 值为 `1` 或 `true`（忽略大小写与首尾空白） | CI / 自动化测试环境自动关闭 |
| 4 | `~/.sec/telemetry/state.json` | 文件可读、格式严格合法且 `enabled == true` | 仅在此条件成立且未被上述环境变量关闭时生效 |

> 环境变量**只用于强制关闭**，不会强制开启统计（例如设置 `SEC_TELEMETRY=1` 不会绕过 `state.json` 的默认关闭状态）。

## 本地存储与队列治理

所有文件均位于 `~/.sec/telemetry/`（Windows 下读取 `USERPROFILE`，缺失时兼容 `HOME`），读写均通过独立 `.lock` 文件（`flock`）与临时文件原子重命名保护，适配并行 CLI / Desktop / Web / MCP 进程：

| 文件 | 用途 | 治理规则 |
| --- | --- | --- |
| `~/.sec/telemetry/state.json` | 保存 `enabled`、`install_id`、`updated_at` | 未开启前只读查询不会创建目录或文件；解析启用严格校验（拒绝大小写变体或重复键、未知字段、非法 UUID 与非法时间戳） |
| `~/.sec/telemetry/queue.jsonl` | 本地待发事件队列（每行一条紧凑 JSON） | 写入时使用短锁超时并在锁内二次确认开关状态，按 FIFO 自动裁剪至 **≤ 500 条** 且 **≤ 1 MiB**；读取与写入均严格复验白名单（丢弃含未知字段或篡改内容的行）并过滤超过 **7 天** 的过期记录 |

### 关于 `install_id`

- `install_id` 是在开启统计或执行 `sec telemetry reset-id` 时由 `crypto/rand` 生成的随机 UUID v4，**不含任何硬件指纹（MAC 地址、磁盘序列号等）、主机名或用户信息**。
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
| `page_view` | `page`（导航页枚举）、`tab`（研究页 Tab 枚举）、`market`、`render_ms` |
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

# 开启或关闭使用统计（仅写入 ~/.sec/telemetry/state.json）
sec config telemetry on
sec config telemetry off

# 原样查看本地待发队列内容（自动过滤超过 7 天的过期记录）
sec telemetry inspect
sec telemetry inspect --json

# 重置随机 install_id（生成全新 UUID v4，同时清空旧标识下尚未发送的队列）
sec telemetry reset-id

# 清空本地待发队列
sec telemetry clear
```

运行 `sec config` 查看配置概览时也会显示一行 `telemetry` 摘要，而 `sec config --json` 保持原有 `~/.sec/config.json` 结构不变。

## 异步上报（Release 构建）

### 构建门控

- 上报端点是编译期变量 `github.com/alwqx/sec/telemetry.Endpoint`，**默认为空字符串**；仅 Release CI 通过 `-ldflags -X github.com/alwqx/sec/telemetry.Endpoint=...` 注入（读取仓库变量 `SEC_TELEMETRY_ENDPOINT`，默认 `https://telemetry.alwq.xyz/v1/events`）。
- `Endpoint` 为空，或 `version.Version` 为空 / `dev` 时，`Flush` 硬性跳过，不发起任何网络请求。
- 环境变量强制关闭（`DO_NOT_TRACK` / `SEC_TELEMETRY` / `CI`）或 `state.json` 未开启时同样不上报；已在队列中的事件也不会在关闭状态下发出。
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

- **CLI**：每条命令结束时记录 `cli_command`：`command` 为命令路径枚举（如 `quote`、`macro cn cpi`，**不含任何位置参数**）、`duration_ms`、`ok`、`error_kind`（经 `ClassifyError` 分类，绝不上传 `err.Error()`）、`is_tty`（stdout 与 stdin 均为终端）以及 `has_json` / `has_explain` / `has_backtest`。`web`、`mcp`、`telemetry` 及其子命令不记录（常驻会话时长不是命令耗时，管理命令避免重复计数与递归上报）；`watch` 子命令正常记录，但不含股票代码。
- **MCP**：每次工具调用记录 `mcp_tool`：`tool`（工具名）、`duration_ms`、`ok`、`error_kind`，不含工具参数。
