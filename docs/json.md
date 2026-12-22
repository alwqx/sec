# JSON 输出约定

本文说明 `--json` 输出哪些部分是稳定的、怎样算破坏性变更、消费者该怎样读。基本约定（stdout、snake_case、`null`、失败时 stdout 为空）见 [命令文档的脚本调用](commands.md#脚本调用)，宏观统一导出 `--standard-json` 有自己的版本号和字段，见 [统一导出文档](macro-standard.md)。

## 稳定性

稳定的是已有字段的名称、类型、单位和含义，以及顶层结构。

- **兼容变更**：新增字段、新增可选的说明字段（如 `*_note`）。不另行标注，消费者应忽略不认识的字段。
- **破坏性变更**：删除或重命名字段，改变类型、单位、货币、时区或含义，改变顶层结构，把原来总有值的字段改成可能为 `null`。这类变更在 CHANGELOG 对应条目里用 **JSON change:** 标出，并写明新旧行为。
- 字段顺序、缩进和数字的小数位数不属于约定。

## 版本

- `--json` 的每份输出不带版本号。约定的版本就是 sec 的版本（`sec --version`），两个版本之间的破坏性变更在 CHANGELOG 里搜 `JSON change`。
- `--standard-json` 带 `schema_version`，按 [统一导出文档](macro-standard.md) 检查。
- `sec mcp` 输出面向模型的精简信封格式并带 `schema_version`，不直接暴露 `--json` 的结构，见 [sec mcp 文档](mcp.md#输出格式)。

## 怎样读

- 按字段名取值，忽略未知字段；`null` 表示上游缺失或不适用，不能当 0。
- 日期是 `YYYY-MM-DD`；行情时间的时区见 [行情文档](quote.md)。
- 以 `_note` 结尾的字段（如 `source_note`、`shares_note`、`dividends_note`）是口径说明或备用数据提示，非空时应和数值一起展示。财报里标 `*` 的值是推导值，见各命令文档。
- 退出码非 0 时不要解析 stdout。

## 各命令的顶层结构

| 命令 | 顶层字段 | 说明 |
| --- | --- | --- |
| `search` | `results` | 每项 `code`、`ex_code`、`exchange`、`name`、`security_type`（`stock`、`fund` 或 `index`） |
| `watch` | `results` | 每项自选证券的实时行情（`ex_code`、`name`、`price`、`price_is_yclose`、`change`、`change_pct`、`high`、`low`）及已记录的可选字段（`note`、`thesis`、`tags`、`checklist_checked`、`checklist_total`）；`watch add` 输出 `added`、`not_found`、`total`；`watch remove` 输出 `removed`、`remaining`；`watch note` 输出 `results`（无参数）或单对象 `{ex_code, name, thesis, note, tags, updated_at}`；`watch tag` 输出 `results`（无参数汇总）或 `{ex_code, name, tags}`；`watch check` 输出 `{categories, items, disclaimer}`（`--template`）或单只证券清单 `{ex_code, name, checked_count, total_count, quality_supported, quality_short, quality_note, items, disclaimer}`（参考指标无法计算时 `value` 为 `null` 并附 `note`）；`watch position` 输出 `results`、`watch_only`、`note` 或单对象 `{ex_code, name, security_type, shares, updated_at}`；`watch earnings` 输出 `{period, tag, rows, buckets, total, fiscal_years, notes, disclaimer}`，字段见 [自选文档](watch.md#json-输出) |
| `quote` | `results`、`notes` | 每项一只证券的行情，搜到同一只证券的关键字合并为一项，说明在 `notes`（没有时是空数组）；`nav` 为 `true` 时价格是基金单位净值，`time` 为空，开高低、`volume`、`amount` 为 `null` |
| `info`（A 股、港股） | `ex_code`、`name`、`history_name`、`listing_date` 等公司字段 | 一个对象，不在 `results` 里；`description` 是公司简介，目前只有港股有；`sw_industry` 是 A 股今天的申万 2021 行业（`levels` 从一级到三级），港股或查询失败时为 `null`，失败原因在 `sw_industry_note`；`gics` 是由申万（A 股）或东方财富所属行业（港股）映射的 GICS 一级（`sector`、`from`、`source_code`、`source_name`），映射不到时为 `null` |
| `info`（可转债、可交换债） | `ex_code`、`code`、`name`、`exchangeable`、`status`、`listing_date`、`delist_date`、`stock_ex_code`、`stock_name`、`sw_industry` 等 | 一个对象；`sw_industry` 为正股（可交换债为标的股票）今天的申万 2021 行业，无法查到时为 `null`，原因在 `sw_industry_note` |
| `industry list` | `scheme`、`version`、`source`、`data_date`、`since`、`results` | 每项 `code`、`name`、`level`、`parent_code`；`-s gics` 只有 `scheme` 和 `results`，每项 `code`、`name`、`en_name` |
| `industry members` | `scheme`、`date`、`industry`、`path`、`excluded`、`include_cb`、`bond_count`、`note`、`results` | 每项 `security`、`ex_code`、`name`、`code`、`industry_name`、`start_date`；申万查询今天时，快照之前就有记录的股票有 `listed`；加 `--include-cb` 时额外输出 `type`（`stock`/`cb`/`eb`）、`private`、`underlying`、`underlying_name`、`listing_date`、`delist_date` |
| `industry show` | `security`、`ex_code`、`name`、`date`、`bond`、`results` | 查可转债/可交换债时带 `bond`（类型、状态、上市/退市日期、正股）；`results` 每项一套口径：`assignment` 没有归属时为 `null`，原因在 `note`；`assignment.legacy` 是申万旧版代码，`assignment.unknown_code` 是代码表里没有的代码；A 股最后一项是 `scheme` 为 `gics` 的 GICS 一级，`gics` 写明映射来源。港股、美股输出 `market`（`hk`/`us`）、`security`、`ex_code`、`name`、`sic`/`sic_description`（美股）或 `industry`（港股）、`gics`（映射不到时为 `null`，原因在 `note`） |
| `industry members -s gics` | `scheme`、`sector`、`date`、`markets`、`counts`、`notes`、`results` | 每项 `market`（`a`/`hk`/`us`）、`security`、`ex_code`、`name`、`source_code`、`source`（映射来源的行业） |
| `info`（基金） | `ex_code`、`name`、`full_name`、`type`、`nav`、`returns`、`etf` 等 | 一个对象，见[基础信息文档](basic.md#基金)；货币基金的 `nav` 等为 `null`，用 `yield_10k`、`yield_7d`；场内 ETF 额外输出 `etf`（`category`/`category_label`、`category_source`、以及股票型 ETF 的 `exposure`：含 `source` 持仓加权或指数推断、报告期、覆盖权重、主行业及申万一二级暴露向量；跨境 ETF 的 `exposure.scheme` 为 `gics`，`level1` 是 GICS 一级暴露向量） |
| `info`（美股） | `ex_code`、`ticker`、`company`、`quote`、`gics` | `company` 或 `quote` 取不到时为 `null`；`gics` 是由 SIC 映射的 GICS 一级，映射不到时为 `null`，原因在 `gics_note` |
| `kline`、`quote-history` | `ex_code`、`name`、`freq`、`fq`、`source_note`、`results` | `results` 每项一根 K 线 |
| `financials`（A 股） | `ex_code`、`name`、`results` | |
| `financials`（美股） | `ex_code`、`ticker`、`name`、`cik`、`standard`、`quarterly`、`statements` | 结构和 A 股不同 |
| `financials`（港股） | `ex_code`、`code`、`name`、`org_type`、`fiscal_year_end`、`currency`、`currency_name`、`standard`、`statements` | 结构和 A 股、美股不同，每张报表有 `lines`、`periods` 和 `ttm`，见[命令说明](commands.md) |
| `annual-report`（`--mda` / `--summary` / `--plan`） | `--mda`：`ex_code`、`name`（直接传 PDF 链接时省略这两项）、`document_id`、`source_url`、`as_of`、`report_year`、`title`、`page_count`、`mda`、`outlook`、`plan`、`targets`、`notes`、`disclaimer`；`--summary`：`llm.AnnualReportSummary`（含 `section_title`、`start_page`、`end_page`、`sections`、`text`、`check`、`notes`、`disclaimer` 等）；`--plan`：`code`、`name`、`currency`、`requested_years`、`short`、`comparisons`、`next_plan`、`notes`、`disclaimer` | 一个对象；无法计算的完成率或差额为 `null`，原因在 `note`／`notes`，见 [A 股年报摘要与经营计划对照](annual-report.md) |
| `quality` | `code`、`name`、`currency`、`years`、`summaries`、`retention`、`shares`、`peers`、`peers_note`、`notes`、`disclaimer` | 一个对象；无法计算的指标为 `null`，原因在 `note`／`notes`／`peers_note`，`--peers=false` 时不输出 `peers`，见[质量面板](quality.md) |
| `valuation` | `code`、`currency`、`name`、`trade_date`、`price`、`pe`、`pb`、`ps` 等 | 一个对象；`peers`、`dividends` 取不到时为 `null`，原因在对应的 `_note`；`yields` 是收益率与 10 年期国债收益率对照，利差历史 `yields.history` 只在 `-m yield` 时计算 |
| `simulate` | `ex_code`、`name`、`currency`、`result` | `result` 是持有模拟结果：`order`、`options`、`summary`、`years`、`ledger`、`curve`、`reference`、`warnings`，见[模拟投资文档](simulate.md#json) |
| `announcements` | `results`、`page`、`total`、`total_pages` | |
| `filings` | `ticker`、`company`、`results`、`truncated` | |
| `insider` | `ex_code`、`name`、`results`、`truncated` | |
| `ipo list`、`bond`、`bond-history`、`commodity` | `results` | |
| `metal` | `inst`、`name`、`unit`、`results` | |
| `fx` 各子命令 | `provider`、`timezone`、`observations`、`notes` 等 | 用 `observations`，不用 `results` |
| `macro us`、`macro cn` 各指标 | `region`、`indicator`、`frequency`、`unit` 等 | 各指标不同，见对应文档 |

## 已知的不一致

下面这些是历史原因留下的，改动都属于破坏性变更，暂时保留。新命令不要再这样写。

- **证券代码的字段名**：多数命令是 `ex_code`（如 `SH600519`），`valuation` 是 `code`，值的格式和 `ex_code` 相同。
- **A 股、港股和美股结构不同**：`info`、`financials` 的港股、美股输出是另一套结构，见上表。
- **成交量和成交额**：`sec quote --json` 的 `volume` 是成交量（股或份）、`amount` 是成交额；Desktop 的行情接口沿用内部结构的字段名，`volume` 是成交额、`turnover` 是成交量，两者正好相反。基金净值没有成交时，两边都是 `null`。
- **列表字段**：`fx` 用 `observations`，其他命令用 `results`。
