# sec watch — 自选组合、投资逻辑与检查清单

## 概述

`sec watch` 管理 CLI 与 Desktop / `sec web` 共享的自选组合（`~/.sec/watchlist.json`）。除查看实时行情与增删证券外，每只自选证券还可以记录**投资逻辑（买入理由）**、**日常备注**、**能力圈标签**和一份按“**企业 / 管理 / 财务 / 市场**”四类组织的**检查清单**，帮助按“生意”而非短期价格做判断。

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
```

所有子命令均支持 `--json`。

## 数据存储与向后兼容

自选数据保存在 `~/.sec/watchlist.json`，跨进程读写通过 `gofrs/flock` 文件锁（`watchlist.json.lock`）加同目录临时文件同步原子替换（`AtomicWrite`），CLI 与 Desktop / `sec web` 的局部修改在同一锁内读改写，不会互相覆盖其他字段：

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
      "updated_at": "2026-12-10"
    }
  ]
}
```

- `note`、`thesis`、`tags`、`checklist`、`updated_at` 均为可选字段（为空时省略）。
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
