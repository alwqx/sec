# sec watch — 自选组合、投资逻辑、检查清单与看透盈余

## 概述

`sec watch` 管理 CLI 与 Desktop / `sec web` 共享的自选组合（`~/.sec/watchlist.json`）。除查看实时行情与增删证券外，每只自选证券还可以记录**投资逻辑（买入理由）**、**日常备注**、**能力圈标签**和一份按“**企业 / 管理 / 财务 / 市场**”四类组织的**检查清单**，帮助按“生意”而非短期价格做判断。填入**持仓股数**后，`sec watch earnings` 还能把持仓组合当作“按比例拥有的一家企业”，汇总组合应占的底层盈余（**看透盈余**，见下文）。

所有检查项均由用户自行判断和勾选，`sec` 不自动打分，也不给出买卖建议；在查看检查清单时，若该证券属于 `sec quality` 已支持的市场（沪深北 A 股和美国本土上市美股），会自动在相关检查项下附上由年报按固定规则计算出的事实数值作为参考。

## 用法

```bash
# 查看自选组合实时行情（可按能力圈标签筛选）
sec watch
sec w
sec watch --tag 能力圈内
sec watch --json

# 添加 / 移除证券（支持批量、代码或名称搜索，均支持 --json）
sec watch add 600036 600519 AAPL
sec watch remove 600036

# 投资逻辑（买入理由）与备注
sec watch note                                        # 查看全部自选的投资逻辑与备注
sec watch note SH600519                               # 查看单只证券的投资逻辑与备注
sec watch note SH600519 --thesis "高端白酒品牌壁垒与自由现金流" --note "年报后复核分红"
sec watch note SH600519 "日常跟踪批价"                # 位置参数快捷设置备注
sec watch note SH600519 --clear-note                  # 清空备注（--clear-thesis 清空投资逻辑，--clear 全部清空）

# 能力圈标签
sec watch tag                                         # 汇总全部标签及关联证券
sec watch tag SH600519                                # 查看单只证券标签
sec watch tag SH600519 能力圈内 消费                  # 追加标签（英文大小写不敏感去重）
sec watch tag SH600519 --set 能力圈内 白酒            # 替换全部标签
sec watch tag SH600519 --remove 消费                  # 移除指定标签（简写 -r）
sec watch tag SH600519 --clear                        # 清空全部标签

# 检查清单（企业 / 管理 / 财务 / 市场）
sec watch check --template                            # 查看内置 12 项检查清单模板
sec watch check SH600519                              # 查看检查清单并附带 sec quality 年报事实参考
sec watch check SH600519 --no-quality                 # 仅查看本地清单，不请求质量面板
sec watch check SH600519 --check 1,fin_roe            # 按序号（1..12）或 ID 勾选检查项
sec watch check SH600519 --uncheck 1                  # 取消勾选
sec watch check SH600519 --item 1 --note "商业模式清晰" # 为单项添加判断备注（空字符串清空）
sec watch check SH600519 --reset                      # 重置该证券的全部勾选与单项备注

# 持仓股数（当前快照，允许小数以支持美股零股）
sec watch position                                    # 列出已设置股数的持仓
sec watch position SH600519 100                       # 设置持仓股数
sec watch position AAPL 12.5
sec watch position SH600519 --clear                   # 清除股数，恢复为仅观察

# 看透盈余
sec watch earnings                                    # 年报口径：应占净利润、分红、留存与所有者收益，按币种小计
sec watch earnings --period ttm                       # 最近四个季度的归母净利润
sec watch earnings --tag 能力圈内 --currency CNY      # 只看带标签的持仓，并按同源汇率折成人民币总计
```

所有子命令均支持 `--json`。

## 数据存储与向后兼容

自选数据保存在 `~/.sec/watchlist.json`，跨进程读写通过 `gofrs/flock` 文件锁（`watchlist.json.lock`）加同目录临时文件同步原子替换（`utils.AtomicWrite`），CLI 与 Desktop / `sec web` 的局部修改在同一锁内读改写，不会互相覆盖其他字段：

```json
{
  "version": 1,
  "items": [
    {
      "code": "600519",
      "excode": "SH600519",
      "name": "贵州茅台",
      "added_at": "2026-06-05",
      "exchange": "sse",
      "security_type": "stock",
      "note": "年报后复核分红",
      "thesis": "高端白酒品牌壁垒与自由现金流",
      "tags": ["能力圈内", "消费"],
      "checklist": [
        {
          "id": "business_circle",
          "checked": true,
          "note": "商业模式清晰"
        },
        {
          "id": "fin_roe",
          "checked": true
        }
      ],
      "shares": 100,
      "updated_at": "2026-12-10"
    }
  ]
}
```

- `note`、`thesis`、`tags`、`checklist`、`shares`、`updated_at` 均为可选字段（为空时省略）。没有 `shares` 的证券只是观察，不计入看透盈余；指数不能设置股数。
- 旧版纯数组格式的 `watchlist.json` 和旧版 `desktop/workspace.json` 中的 `watchlist` 在首次访问时自动备份并合并升级为 `version: 1`；不含上述新字段的已有 `version: 1` 文件可直接读取和追加元数据。

## 内置检查清单模板与 `sec quality` 参考映射

清单分类参考《巴菲特法则》的四类框架，具体问题依据《巴菲特致股东的信》、《伯克希尔股东手册》和《聪明的投资者》：

| # | ID | 分类 | 检查问题 | 来源依据 | `sec quality` 事实参考 |
| --- | --- | --- | --- | --- | --- |
| 1 | `business_circle` | 企业 | 业务是否简单易懂，且在自己的能力圈之内？ | 巴菲特 1996 年致股东信 | 定性判断 |
| 2 | `business_history` | 企业 | 是否有持续稳定的经营历史，主业清晰且不依赖频繁转型？ | 巴菲特 1987 年致股东信 | 年报覆盖财年区间与样本年数（不足 10 年标明样本不足） |
| 3 | `business_moat` | 企业 | 是否有持久的竞争优势（护城河），且维持竞争地位所需资本适度？ | 巴菲特 2007 年致股东信 | 累计资本支出 ÷ 归母净利润、最近一年有息负债 ÷ 归母净利润 |
| 4 | `mgmt_allocation` | 管理 | 管理层在资本配置（再投资、分红、回购）上是否理性？ | 巴菲特 1984、1999、2011 年致股东信 | 可比股本年复合变化率、稀释/缩股年份、期内累计回购金额 |
| 5 | `mgmt_candid` | 管理 | 管理层对股东是否坦诚，敢于直面经营失误而非粉饰报表？ | 巴菲特 1989、2000、2002 年致股东信 | 定性判断 |
| 6 | `mgmt_independent` | 管理 | 管理层是否独立思考，抗拒盲目扩张与同业跟风？ | 巴菲特 1989 年致股东信 | 定性判断 |
| 7 | `fin_roe` | 财务 | 是否在不依赖高杠杆的前提下持续取得稳健的净资产收益率（ROE）？ | 巴菲特 1979 年致股东信 | ROE 均值、最低值、`ROE > 15%` 年数、权益乘数均值、资产负债率均值 |
| 8 | `fin_owner_earnings` | 财务 | 会计利润是否有真实经营现金流支撑（现金含量与主业成色）？ | 巴菲特 1986 年致股东信附录 | 累计经营现金流 ÷ 净利润、A 股累计扣非 ÷ 归母净利润 |
| 9 | `fin_margins` | 财务 | 利润率是否长期稳定（定价权与成本控制的代理指标）？ | 巴菲特 1983、2007 年致股东信 | 毛利率均值与标准差（金融企业为 `null` 并附成本收入比）、净利率均值与标准差 |
| 10 | `fin_retention` | 财务 | 留存的每 1 元利润，长期是否至少创造了 1 元市值？ | 巴菲特 1984 年致股东信、《伯克希尔股东手册》 | 每留存 1 元（或美元）对应市值增加倍数、增量 ROE |
| 11 | `mkt_intrinsic_value` | 市场 | 能否基于保守假设估算企业的内在价值区间？ | 《伯克希尔股东手册》、巴菲特 1992 年致股东信 | 可配合 `sec valuation` 查看所有者收益 DCF 与反向 DCF |
| 12 | `mkt_margin_of_safety` | 市场 | 当前价格相比保守估算的内在价值是否留有充足的安全边际？ | 格雷厄姆《聪明的投资者》第 20 章、巴菲特 1992 年致股东信 | 可配合 `sec valuation` 查看收益率与国债对照及历史分位 |

### 参考数据边界

- **市场覆盖**：质量参考指标第一版覆盖沪深北 A 股和美国本土上市美股；港股与美股外国公司在输出中明确说明“暂不支持”，指数与基金说明无企业年报质量指标，清单本身仍可由用户正常勾选。
- **缺失与不适用**：无法计算或不适用（如金融企业的毛利率与现金含量、亏损年份或留存不足 4 年）的指标在 JSON 中为 `null`，并在 `note` 中说明原因，绝不用 `0` 代替；年报少于 10 年时标注 `quality_short: true` 与样本不足提示。

## 看透盈余（`sec watch position` / `sec watch earnings`）

巴菲特在 1990、1991 年致股东信中提出“看透盈余”（Look-Through Earnings）：会计准则只把收到的现金股息计入投资者的利润，忽略了被投公司替股东留存再投资的那部分盈余。他建议个人投资者也计算自己持仓的看透盈余——把组合里每只股票按持股比例应占的底层盈余加总，目标是让组合的看透盈余在十年或更长时间里尽可能增长。

`sec watch earnings` 按这个思路做确定性汇总：

| 项目 | 计算 |
| --- | --- |
| 所有权比例 | 持仓股数 ÷ 公司当前总股本（美股多类股票时按所查这类股票折算） |
| 应占净利润 | 所有权比例 × 公司归母净利润（默认最近年报，`--period ttm` 用最近四个季度） |
| 应占分红 | 持仓股数 × 同一财年税前每股现金分红（按当前股本口径） |
| 应占留存 | 应占净利润 − 应占分红，可为负 |
| 应占所有者收益 | 所有权比例 × 所有者收益（与 `sec valuation` 的 `owner` 口径相同：归母净利润 + 折旧摊销 − 维持性资本支出），给出最近财年和近 3 年均值 |

**为什么用所有权比例，而不是“股数 × 每股收益”**：年报的每股收益基于当时的股本。财年结束后发生过送转或拆股时，用当前股数乘旧的每股收益会成倍高估。所有权比例用当前股数除以当前总股本，再乘以不受拆股影响的公司总盈余，送转、拆股都不会造成误差；财年后注销回购的股份也会如实提高所有权比例。

### 数据来源与口径

| 市场 | 净利润 | 分红 | 所有者收益 | 取数方式 |
| --- | --- | --- | --- | --- |
| 沪深北 A 股 | 东方财富业绩报表（年报）；TTM 由 PE TTM 与总市值反推，与 `sec valuation` 一致 | 东方财富分红送转：该财年已除息的现金分红按之后的送转摊薄到当前股本，加上已公告未除息的方案（明细中标 `*`） | 年报现金流量表，最近 3 年 | 轻量取数：只取最近几个交易日的估值、业绩报表、分红方案和 3 年现金流量表，不请求同行业估值和 10 年估值序列 |
| 美国本土美股 | SEC XBRL 年报（非自然年财年按实际截止日）；TTM 为最近四个季度 | 现金流量表中该财年实际支付的普通股股息；没有股息记录时按 0 计并说明 | SEC XBRL 现金流量表，最近 3 年 | 复用 `sec valuation` 的美股取数（美股没有同行业估值请求），SEC XBRL 在进程内缓存 |
| 港股 | 东方财富港股财报，按报告期汇率折合港元 | 该财年已除净和已宣派的现金分红（港元，除净时的股本口径） | **暂不支持**，输出 `null` 并说明 | 复用 `sec valuation` 的港股取数 |

- **不覆盖的持仓**：基金（不穿透成分股）、美股外国公司和 ADS（ADS 与普通股比例、外币列报暂未处理）、沪深 B 股（股价是美元或港元、利润是人民币，总股本还包含 A 股；市值分别计入 USD、HKD）、港股人民币柜台（如 `HK80700`，请改用港币柜台代码；市值计入 CNY）、取数失败的证券，明细中盈余为 `null` 并说明原因。它们的市值用新浪行情计入“持仓市值”，但不计入盈余，也不计入覆盖市值。有财报但取不到价格的持仓，明细照常显示应占盈余，但不计入持仓市值和分币种汇总，`no_price` 记录这类持仓数。
- **分红缺失**：A 股已停止实施、股东大会未通过、取消或终止的方案不计入；港股以人民币或美元宣派、尚未确定港元金额的待除净分红，该财年的分红和留存为 `null` 并说明，不按 0 计。
- **覆盖率与比率**：每个币种分别给出全部持仓市值、有净利润数据的持仓市值、有所有者收益数据的持仓市值和覆盖率。组合 PE、盈利收益率、所有者收益率只用对应的已覆盖市值作分母；应占净利润不为正时组合 PE 为 `null`。
- **报告期**：每只持仓使用各自最新已披露的报告，逐行输出 `fiscal_year` / `report_end`，组合说明中写明报告期分布，例如“2026 年报 1 只、2025 年报 2 只”。
- **分红与留存**：只在年报口径下按同一财年配对拆分；`--period ttm` 时分红、留存为 `null`，因为现金分红按财年披露，与最近四个季度的利润期间不一致。分红财年与净利润财年不一致时也不拆分。
- **亏损与负留存**：亏损公司的应占净利润、分红超过利润时的应占留存都按负数计入合计，不截断为 0。
- **币种**：默认按 CNY / USD / HKD 原币分别小计，不直接相加。持仓都已是目标币种时不读取汇率，`total.fx` 为 `null`。`--currency CNY|USD|HKD` 时，用 FRED 转载的美联储 H.10 纽约中午买入汇率（USD/CNY、USD/HKD）在**同一观测日**折算出总计，输出汇率、换算公式、来源和观测日；H.10 按周发布，观测日通常比今天早几天。
- **性能**：最多同时读取 4 只持仓，单只失败不影响其他持仓。

### Desktop、`sec web` 与 AI

- Desktop / `sec web` 的「自选」页有「持仓股数」列，可直接编辑或清空，与 `sec watch position` 读写同一个 `~/.sec/watchlist.json`：在 Desktop 改股数后 `sec watch earnings` 立即反映，反过来在 CLI 改完后刷新自选即可看到。
- 至少有一只持仓时，自选页顶部显示「组合看透盈余」摘要（`GET /api/v1/watchlist/lookthrough`，与 `sec watch earnings --json` 结构相同）：分币种的净利润、所有者收益、分红与留存、覆盖率和比率，以及口径说明；没有持仓时不显示。
- `sec ask`、`sec mcp` 和 Desktop 对话可以调用只读工具 `get_portfolio_lookthrough`，输出是精简版（金额保留 2 位小数，明细最多 30 只），回答里的数字走同一套数字核对，不给调仓或买卖建议，见 [MCP](mcp.md)。注意：模型调用这个工具时，持仓股数、持仓市值和应占盈余会发给所配置的模型服务商或 MCP 客户端；其他 AI 工具只涉及公开数据。

### 不做的事

- 不记录交易流水、成本价，不自动按送转、拆股调整股数：**股数是用户维护的当前快照，拆股、送转或加减仓后需要用 `sec watch position` 手动更新**。
- 不估算个人红利税和资本利得税：所有金额都是**公司层面的税前口径**。
- 不打分，不给买卖建议。

### JSON 输出

`sec watch position --json` 输出 `results`（`ex_code`、`name`、`security_type`、`shares`、`updated_at`）、`watch_only` 和 `note`；指定代码时输出单个对象。

`sec watch earnings --json` 输出：

- `period`、`tag`、`notes`（口径说明）、`fiscal_years`（报告期分布）、`disclaimer`；
- `rows`：逐只明细，`shares`、`price`、`trade_date`、`market_value`、`total_shares`、`ownership`（小数）、`fiscal_year`、`report_end`、`net_profit`、`look_profit`、`dividend_per_share`、`dividend_pending`、`look_dividend`、`look_retained`、`owner_year`、`owner_earnings`、`look_owner`、`owner_average`、`owner_average_for`、`look_owner_average`、`source`、`notes`；
- `buckets`：分币种小计，`market_value`、`no_price`、`profit_covered_market_value`、`profit_coverage`（%）、`look_profit`、`pe`、`earnings_yield`（%）、`dividend_covered_market_value`、`look_dividend`、`look_retained`、`payout_ratio`（%）、`owner_covered_market_value`、`owner_coverage`、`look_owner`、`owner_yield`、`owner_average_covered_market_value`、`look_owner_average`、`owner_average_yield`；
- `total`：只在指定 `--currency` 时有值，含 `currency`、`rates`（`from`、`to`、`rate`、`formula`）、`fx`（来源、价格类型、观测日、`usd_cny`、`usd_hkd`；持仓都已是目标币种时为 `null`）、折算后的 `bucket` 和 `note`。

无法计算的值为 `null`，原因写在对应行的 `notes` 中，不用 0 代替。

### 手工复算

逐行数值可以用 `sec valuation --json` 核对：`ownership` = `shares` ÷ `shares`（valuation 的总股本），`net_profit` 是 `annuals[0].profit`（TTM 时是 `profit_ttm`，截止日为 `profit_ttm_end`），`owner_earnings` 是 `dcf.base_years[0].owner_earnings`。例如持有 100 股贵州茅台：100 ÷ 1,250,081,601 × 82,320,067,101.68 = 6,585.18 元；2025 财年每股分红 51.98123 元，应占分红 = 100 × 51.98123 = 5,198.12 元。
