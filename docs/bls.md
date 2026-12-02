# BLS：美国劳工统计局

BLS（Bureau of Labor Statistics）是美国劳工统计局，`provider/bls` 使用其官方 Public Data API。当前实现美国CPI-U（所有城市消费者价格指数）的美国城市平均总指数及核心指数，CES非农工资岗位总数、私人非农平均时薪与每周工时，以及CPS失业率和劳动参与率，独立于CN数据；核心指数剔除食品和能源。

## 使用方式

```sh
# 默认截至UTC上个月，共12个月
sec macro us cpi
sec macro us core-cpi

sec macro us cpi --begin 202501 --end 202609
sec macro us core-cpi --begin 202501 --end 202609 --json
sec macro us cpi --refresh
sec macro us cpi --no-cache

sec macro us payrolls
sec macro us payrolls --begin 202501 --end 202609 --json
sec macro us payrolls --refresh
sec macro us payrolls --no-cache

sec macro us earnings
sec macro us weekly-hours --begin 202501 --end 202609
sec macro us earnings --begin 202501 --end 202609 --json

sec macro us unemployment
sec macro us participation --begin 202501 --end 202609 --json
```

起止月份为 `YYYYMM`，包含端点；表格显示 `YYYY-MM`。仅指定截至月时默认向前共12个月，并按指标历史起点截断；仅指定开始月时截至UTC上个月。CPI最早191301，非农岗位193901，时薪/工时200603，失业率/劳动参与率194801。拒绝无效月份、逆序范围及晚于当前UTC月份的截至月。当前月或上个月可能尚未发布，保留缺失而不估算。

## 官方接口和系列

使用无需注册/密钥的 `POST https://api.bls.gov/publicAPI/v1/timeseries/data/`，请求体包含四个 `seriesid` 以及字符串 `startyear`、`endyear`。依照[BLS v1接口说明](https://www.bls.gov/developers/api_signature.htm)，单批最多十个自然年，历史范围较长时拆批；不让上游静默缩短年份。无需注册接口的每日请求额度有限，[BLS FAQ](https://www.bls.gov/developers/api_faqs.htm)说明未注册用户每日最多25次查询。

| 指标 | 非季调（NSA） | 季调（SA） |
| --- | --- | --- |
| CPI-U总指数 | `CUUR0000SA0` | `CUSR0000SA0` |
| 核心CPI-U（剔除食品和能源） | `CUUR0000SA0L1E` | `CUSR0000SA0L1E` |

上述均为美国城市平均、月度指数，基期为1982—1984=100。[BLS系列编码说明](https://www.bls.gov/cpi/factsheets/cpi-series-ids.htm)解释了消费者类别、季调标识、地区和项目编码；核心指标代码亦可见[BLS研究中的指标表](https://www.bls.gov/opub/mlr/2024/article/assessing-and-improving-the-accuracy-of-the-cpi.htm)。本功能不混入CPI-W、链式CPI、特定城市或仅剔除食品的指数。

每批同时取得四条序列，两个命令在请求年份相同时复用同一缓存。为计算首月增速，会额外取得前一年数据；取回后仅展示请求月份，计算基期则在JSON中单独保留。每批不超过十个自然年，例如需要2016—2026年时拆为2016—2025与2026两个批次。月度点使用 `M01`—`M12`；`M13`年平均不作为月份，也不参与增速计算。

## 指数和增速口径

- 表格并列展示非季调和季调原始指数，保留三位小数。
- 同比（%）=（当月NSA指数 / 上年同月NSA指数 − 1）×100。
- 月环比（%）=（当月SA指数 / 上月SA指数 − 1）×100，未年化。
- 增速为基于返回指数的计算值，表格保留两位小数，JSON保留计算精度；不将其冒充BLS单独发布的四舍五入增速。
- 仅使用严格对应的上年同月或上月；缺少当月值、基期值或基期为零时，增速为null，不跨缺口寻找替代月份，也不将两月变化称为单月环比。

各序列起点不同。支持从191301查询，不代表当时四条序列均存在；尚未起始的系列保留缺失。2026-10-27实测1913—1914年：CPI总指数NSA有24个月，其他三条序列返回空数组并带“No Data Available”说明。近期样本包含2024年1月至2026年9月，不承诺所有历史月份均连续。

## 缺失数据、脚注和版本

请求范围内每个月均输出一项。源值 `"-"` 或空字符串转为null，原始文本仍保留；完全未返回的月份对应值对象为null。真实零值保留为0，零基期不执行除法。2025年10月在实测响应中为 `"-"`，附有 `X` 脚注，解释为2025年拨款中断导致数据不可用；该缺口保留，2025年11月的月环比也因基期缺失而为null。

响应必须成功并含全部四条系列（其中个别系列可为空数组）。配额失败、HTTP错误、缺少/重复/未知系列、非法/重复/越界月份、非法指数，以及提示年份被缩短等消息均报错。仅正常保留“No Data Available for Series ...”消息。跨批次任何一批失败，整次命令报错，不输出部分历史。

[BLS季调说明](https://www.bls.gov/cpi/seasonal-adjustment/)指出，年度季调因子更新可能修订最近五年的季调指数。本接口提供当前可见数据，并非按当时信息重建的历史版本；`data_version="latest-available"`，实际逐月公布时间不可得，`published_at=null`。`fetched_at`仅代表抓取时间。长范围结果保留每个批次、当前值及基期值各自的抓取时间，不承诺批次间为同一原子快照；需要核验新发布或年度修订时使用 `--refresh`。

## JSON字段

顶层保留地区US、指标、调查人群、频率、指数基期、请求范围、官方接口来源、版本说明，以及两条所选系列的ID和季调状态。`batches`包含每批起止年、官方消息与UTC抓取时间；请求固定四条系列，参数可据此重现。

每条 `observations` 包含：

| 字段 | 含义 |
| --- | --- |
| `period` | 所属月份，`YYYYMM` |
| `not_seasonally_adjusted` | 当月NSA值对象或null |
| `seasonally_adjusted` | 当月SA值对象或null |
| `yoy_percent` / `mom_percent` | 计算同比 / 季调月环比，单位%或null |
| `yoy_base` / `mom_base` | 同比 / 环比所用严格基期值对象，保留其缺失状态和来源ID |
| `note` | 中文缺失值/基期说明 |

值对象含 `period`、`series_id`、数值 `index`、源字符串 `raw_value`、有效 `footnotes`、官方 `latest` 标识及 `fetched_at`。空脚注对象 `{}` 去除；非空脚注代码与原文保留。`latest`是API在该次响应上的标识，不是该历史月份的首次公布时间。

## 缓存和验证

原始成功响应与抓取时间原子写入 `~/.sec/cache/bls/`，有效期六小时；键包含官方接口地址、四条系列和起止年份。`--refresh`跳过读取并更新缓存，`--no-cache`不读写磁盘。只缓存经过系列和数据校验的响应，损坏、过期或结构异常缓存重新请求，错误不会覆盖已有正常缓存，也不悄悄回退过期值。

## 非农就业

`sec macro us payrolls` 查询BLS CES（Current Employment Statistics）序列 `CES0000000001`：美国总非农就业、所有雇员、季调、月度水平，单位为千个工资岗位。该统计按岗位计数，不是去重后的就业人数；一人有多份工作时可计多个岗位。序列自1939年起，支持 `YYYYMM` 月份查询；默认截至UTC上个月，展示最近12个月。查询每批仍最多十个自然年，并额外查询首月的前一个月用于计算新增。

`employment_thousands` 是BLS当前可见岗位水平；`monthly_change_thousands` 等于当月水平减严格相邻上月水平，不跨越缺口。它是基于当前可见水平计算的净变化，历史季调和年度基准修订可能改变历史值。源值缺失时保留null，真实零值不会当成缺失。脚注 `P` 标记初步估计；没有 `P` 不代表已完成所有后续修订。BLS每月发布的首次、第二次、第三次估计是当月新增岗位修订表，不可从当前水平和 `P` 标记反推出；需要时使用 `--releases`，见下文。

长历史查询的批次重叠一个自然年，例如2016—2025年后请求2025—2026年。每个月的新增只使用同一批响应中的当月水平和上月基期；同批缺少基期时保留null，不借用其他批次的缓存值。重叠年仍按前批次展示，因此跨批次的一月JSON `previous_month` 可能与前一行十二月的展示水平不同，各自保留抓取时间。整段历史不承诺来自同一原子快照。

启用缓存时，除六小时原始响应缓存外，程序在 `~/.sec/cache/bls/payrolls-observed.json` 维护本机实际观测档案。只有完整成功的查询后才记录，按月保存岗位水平、原始值、脚注和API响应抓取时间；刷新后发现水平或脚注变化时追加一条。该抓取时间不是官方发布时间；本机第一次看到某数值不一定是官方初值。`--no-cache`不读写原始响应缓存，也不读写观测档案。损坏档案会报错且不覆盖，避免静默丢失历史记录。该功能只记录运行本程序以来观察到的变化。

档案另存每月 `latest_observed_at`，数值与脚注未变化时仍更新最新观测时间，版本条数不增加；迟到的旧响应或旧缓存不会覆盖更新的观测。旧档案首次读取时，以已有最后版本时间初始化该字段，保留原有版本。已有档案的schema、系列、月份、数值和时间必须有效，`{}`、`null`或缺少必填信息均报错并保留原文件；仅文件不存在时创建新档案。

### 官方首次、第二次、第三次公布值（`--releases`）

```bash
sec macro us payrolls --begin 202501 --end 202610 --releases
sec macro us payrolls --begin 202501 --end 202610 --releases --json
sec macro us payrolls --begin 202501 --end 202610 --releases --standard-json
```

BLS官方[就业修订表](https://www.bls.gov/web/empsit/cesnaicsrev.htm)及[历史版本说明](https://www.bls.gov/web/empsit/cesvininfo.htm)对自动化下载返回403，不作为采集源。`--releases` 改为读取费城联储[实时数据集（RTDSM）](https://www.philadelphiafed.org/surveys-and-data/real-time-data-research/employ)公开发布的 `employ_level_first_second_third.xlsx`：无需密钥，内容是BLS历次《就业形势》报告中各月非农新增（千个岗位，季调）的首次、第二次、第三次公布值，自1964-11起。费城联储按BLS发布时间表从对应月份版本中抽取，而非搜索某值首次出现的版本；其方法见[说明文档](https://www.philadelphiafed.org/-/media/frbp/assets/surveys-and-data/real-time-data/data-files/documentation/documentation_first_second_third_release_values.pdf)。引用时注明BLS为原始发布机构、费城联储RTDSM为整理方（Croushore and Stark, 2001, *Journal of Econometrics* 105）。

每条观测的 `official_releases` 含 `first_release_change_thousands`、`second_release_change_thousands`、`third_release_change_thousands`、档案自身的 `archive_most_recent_change_thousands` 及各自原文。档案的最近值在其更新时生成（`releases_updated`），可能落后于BLS API当前值，不覆盖 `monthly_change_thousands`。档案中的 `#N/A` 保留为null：可能尚未公布，也可能是费城联储按“同质性原则”将2025年政府停摆期受影响的公布（2025-08第二、三次，2025-09、2025-10全部）标为缺失，不用其他版本补值。档案不含具体公布日期，`published_at` 仍为null。

档案缓存于 `~/.sec/cache/bls/payroll-releases.json`，六小时有效，`--refresh` 重新下载，`--no-cache` 不读写。显式请求时下载失败、表头/单位/变量不符或数值无效均直接报错，不以本机观测版本替代。未加 `--releases` 时不下载档案。

`official_vintage_archive_available` 仍为false：它指BLS岗位**水平**的历史版本档案。费城联储另有按月份版本排列的岗位水平矩阵（`employMvMd.xlsx`，1964-12起各月版本），可用于“当时可得”的水平回溯，尚未接入，仍在TODO中。本机观测版本与“本机版本数”仍只是本程序运行以来的观测记录，不是官方修订次数。

本地测试全部使用HTTP模拟。`provider/bls/testdata/philadelphiafed-employ-releases.xlsx` 为2026-12-01从费城联储下载的真实公布值档案（更新于2026-11-09）。`provider/bls/testdata/cpi-2024-2026.json`、`cpi-1913-1914.json` 为2026-10-27从官方v1接口保存的原始响应，四条系列如上，分别请求2024—2026年和1913—1914年。覆盖季调/非季调及核心口径、真实缺失脚注、不跨缺口、年平均过滤、十年分批边界、缓存/刷新/取消/恢复、配额/部分失败及命令输出；不会因运行测试消耗BLS查询额度。

## 平均时薪与每周工时

命令 `sec macro us earnings` 和 `sec macro us weekly-hours` 查询CES私人非农部门全部雇员的月度季调平均数，覆盖全职和兼职雇员，不含政府雇员。

| 命令 | BLS系列 | 水平和月变化的单位 |
| --- | --- | --- |
| `earnings` | `CES0500000003` | 美元/小时，表格保留两位小数 |
| `weekly-hours` | `CES0500000002` | 小时/周，表格保留一位小数 |

按[BLS CES概念说明](https://www.bls.gov/opub/hom/ces/concepts.htm)，平均时薪由工资总额除以支付工时得到，是名义税前平均收入；其变化也会受行业和雇员构成影响，不等同于固定人群的工资涨幅。平均每周工时是支付工时除以相应雇员数，包含全职、兼职及加班等影响。[BLS收入表](https://www.bls.gov/news.release/realer.t01.htm)分别列出名义时薪、周工时与经CPI调整的实际收入；本功能采集上述两条名义时薪/工时系列，不计算实际工资或总劳动成本。

两条系列均自2006年3月起，已通过官方API核验2006—2007年的起始样本。起止范围为包含端点的 `YYYYMM`，拒绝早于200603的开始月。默认截至UTC上个月，共最近12个月；首期或尚未发布月份的缺失基期保留为空。

- `monthly_change` = 当月水平 − 上月水平，单位与该系列水平一致。
- `mom_percent` =（当月水平 / 上月水平 − 1）×100；`yoy_percent` =（当月水平 / 上年同月水平 − 1）×100，均基于同一季调系列计算，未年化。
- 当前值或严格基期缺失时不跨缺口计算；零值保留为0，零基期可以计算水平差，但不计算百分比。表格百分比保留两位，JSON保留计算精度。
- `mom_base`、`yoy_base`保留所属月、系列ID、原始水平、原始文本、P初步标记、脚注及抓取时间。每个请求月份均输出一行；缺失水平为null，表格显示 —。

每次请求同时取得两条系列，两命令在查询年份相同时共享六小时原始响应缓存。为计算同比，查询额外包含前一年；每批最多十个自然年，后续批次重叠一年。每行的当前值和两种基期均使用同一批响应；同批基期缺失时不借用另一批缓存。重叠年按前批次展示，后批次行的基期可能与先前行的展示水平不同，JSON保留各自抓取时间。跨批次任何失败均返回错误，不输出部分结果。

`--refresh`重新采集并更新缓存；`--no-cache`不读写磁盘。本功能不写入非农岗位的本机观测档案。历史结果为当前可见版本，`data_version="latest-available"`；保留P脚注，未标P仍可能修订，实际公布时间为null，官方历史版本档案尚未接入。JSON顶层另含地区、覆盖人群、单位、频率、季调状态与批次元数据；时薪的 `price_basis="current-dollars"`，工时不带价格口径。

`provider/bls/testdata/earnings-hours-2024-2026.json` 与 `earnings-hours-2006-2007.json` 为本次从官方API取得的原始响应，仅供本地模拟测试；生产查询使用API及原始响应缓存，不读取这些样本。测试覆盖实际水平和脚注、系列起点、共享缓存和刷新、缺口与零值、同批修订基期、部分失败、取消及命令输出。

## 失业率与劳动参与率

`sec macro us unemployment` 和 `sec macro us participation` 查询CPS（Current Population Survey，住户调查）美国总体月度季调比率。统计范围为16岁及以上非机构平民人口；与CES岗位统计分别保留调查口径。

| 命令 | BLS系列 | 官方比率的分子/分母 |
| --- | --- | --- |
| `unemployment` | `LNS14000000` | 失业人数 / 平民劳动力 ×100 |
| `participation` | `LNS11300000` | 平民劳动力 / 非机构平民人口 ×100 |

人口及比率定义见[BLS CPS定义](https://www.bls.gov/cps/definitions.htm)。本功能直接保留官方季调比率，不从人数序列重新估算；比率单位为 `%`，表格保留一位小数。两条系列均已核验自1948年1月开始；起止月份为包含端点的 `YYYYMM`，默认截至UTC上个月、最近12个月，最早194801。

变化按百分点计算：`mom_change_pp` = 当月比率 − 上月比率，`yoy_change_pp` = 当月比率 − 上年同月比率。比如4.1%升至4.2%，月度变化为+0.1个百分点。零比率和零基期均有效，不执行除法；缺少当月值或严格基期时，对应变化为null。每个请求月份都输出一项，完全未返回月份与源值 `"-"` 均保留缺失，不跨缺口、不补值。

JSON `observations` 中包含 `rate_percent`、源字符串、脚注、官方latest标记和抓取时间；`mom_base`、`yoy_base`保存严格基期的完整值对象。顶层包括地区、CPS调查名、覆盖人群、分子/分母、季调状态、单位、变化单位、查询范围和批次来源。表格同时显示当月、上月基期、上年同月基期的来源脚注编号，原文见JSON；不将没有脚注解读为“最终值”。

官方样本中的2025年10月为 `"-"`，脚注9说明拨款中断导致数据不可用，因此2025年11月的较上月变化也为空。2026年1月附有脚注12，注明已纳入更新的人口控制。按[BLS 2026年人口控制说明](https://www.bls.gov/web/empsit/cps-pop-control-adjustments.pdf)，该年更新延迟至3月随2月数据发布，并同时修订1月值。程序保留官方当前值与原始脚注，不自行调整历史人口口径；跨期变化可能包含人口控制更新影响。

[CPS季调方法](https://www.bls.gov/cps/seasonal-adjustment-methodology.htm)说明季调历史存在年度修订。结果为 `data_version="latest-available"`，实际公布时间不可得，`published_at=null`；`fetched_at`只是本次响应的抓取时间。官方历次发布快照和完整修订档案尚未接入，历史查询不代表当时已知的数据。

每次请求同时取得上述两条系列，共享六小时原始响应缓存；缓存键与CPI、CES各系列分开，支持 `--refresh` 和 `--no-cache`。同比比较需额外取得前一年，每批最多十个自然年，后批重叠一年作为基期。每行当前值及基期均使用同一响应；不借用别批次缓存补基期，任一批失败整次返回错误。重叠年按前批展示，后批行的基期可能与先前行展示值不同；JSON分别保留抓取时间。比率必须是0—100内的有限值，越界响应在写缓存前拒绝。

`provider/bls/testdata/labor-force-2024-2026.json`、`labor-force-1948-1949.json` 是本次核验的官方API原始样本，仅用于本地HTTP模拟测试。测试覆盖真实缺口和人口控制脚注、系列起点、百分比水平与百分点变化、零值、缓存/刷新、越界拒绝、同批修订基期、三批长历史覆盖、部分失败、取消和CLI输出。
