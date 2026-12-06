# 新浪 (sina) 金融接口

`provider/sina` 封装新浪财经公开接口，请求默认携带 `Referer: https://finance.sina.com.cn`（WebSocket 使用 `Origin: https://finance.sina.com.cn`），并按响应头自动将 `GBK` / `GB18030` 解码为 UTF-8。

## 已接入接口一览

| 用途 | 接口地址 / 格式 | 代码位置 | 关联文档 |
| :--- | :--- | :--- | :--- |
| 实时行情（HTTP） | `https://hq.sinajs.cn/list=<keys>`（A 股/指数 `sh600036`、港股 `hk00700`、港股指数 `hkHSI`、美股/指数 `gb_aapl`、场外基金净值 `f_005827`） | `provider/sina/{quote,us_quote,fund_quote}.go` | [行情文档](quote.md) |
| 实时行情（WebSocket） | `wss://hq.sinajs.cn/wskt?list=<keys>` | `provider/sina/quote.go` | [行情文档](quote.md) |
| 股本与财务扩展行（`_i`） | `https://hq.sinajs.cn/list=<code>,<code>_i`（A 股、港股） | `provider/sina/{sina,metrics,hk}.go` | [基础信息文档](basic.md) |
| 证券搜索 | `https://suggest3.sinajs.cn/suggest/type=11,12,15,21,22,23,24,25,26,31,33,41&key=<key>` | `provider/sina/sina.go` | [基础信息文档](basic.md) |
| A 股公司资料 | `https://vip.stock.finance.sina.com.cn/corp/go.php/vCI_CorpInfo/stockid/<exCode>.phtml` | `provider/sina/sina.go` | [基础信息文档](basic.md) |
| A 股分红送配 | `https://vip.stock.finance.sina.com.cn/corp/go.php/vISSUE_ShareBonus/stockid/<code>.phtml` | `provider/sina/sina.go` | [基础信息文档](basic.md) |
| 前复权因子 | A 股/基金 `realstock/company/<lower>/qfq.js`、港股 `stock/hkstock/<5位代码>/qfq.js`、美股 `us_stock/company/reinstatement/<UPPER>_qfq.js` | `provider/sina/adjust.go` | [复权口径](adjust.md) |
| 备用不复权 K 线 | 沪深 `CN_MarketData.getKLineData`（最多 1023 根）、美股日线 `US_MinKService.getDailyK` | `provider/sina/{kline,us_kline}.go` | [K 线文档](kline.md) |
| 外汇报价与日线 | 实时 `hq.sinajs.cn/list=fx_s<pair>`、日线 `NewForexService.getDayKLine` | `provider/sina/forex.go` | [汇率文档](forex.md) |
| 大宗商品期货 | 实时 `hq.sinajs.cn/list=nf_<国内主力>/hf_<外盘>` 及对应日线接口 | `provider/sina/futures.go` | [命令文档](commands.md) |

参考资料：

- [Sina HQ ListAPI](https://uio.cn/zh-cn/posts/hqsinajs/)
- [新浪股票数据实时行情接口 API 如何调用](https://www.juhe.cn/news/index/id/7854)
- [新浪财经实时行情 API](https://github.com/HarrisonXi/AStock/blob/master/%E5%AE%9E%E6%97%B6%E8%A1%8C%E6%83%85API.md)

## A 股实时行情（`hq.sinajs.cn/list=`）

```shell
curl -H "Referer: https://finance.sina.com.cn" 'https://hq.sinajs.cn/list=sh600036'
```

```text
var hq_str_sh600036="招商银行,36.350,35.630,37.610,38.000,35.920,37.610,37.620,256101260,9443438268.000,690801,37.610,286600,37.600,17000,37.590,55400,37.580,12200,37.570,161925,37.620,90600,37.630,50400,37.640,104100,37.650,126000,37.660,2024-09-30,15:00:00,00,";
```

将双引号内的字符串按 `,` 分隔，各列含义如下：

| 列序号（0 起） | 字段含义 | 示例值 |
| :--- | :--- | :--- |
| 0 | 证券简称 | `招商银行` |
| 1 | 今日开盘价 | `36.350` |
| 2 | 昨日收盘价 | `35.630` |
| 3 | 当前价格 | `37.610` |
| 4 | 今日最高价 | `38.000` |
| 5 | 今日最低价 | `35.920` |
| 6 / 7 | 竞买价（买一）/ 竞卖价（卖一） | `37.610` / `37.620` |
| 8 | 成交量（股票单位为股，指数单位为手） | `256101260` |
| 9 | 成交额（元） | `9443438268.000` |
| 10, 11 … 18, 19 | 买一至买五申报量（股）与价格（买五为 `18, 19`） | `690801, 37.610` … `12200, 37.570` |
| 20, 21 … 28, 29 | 卖一至卖五申报量（股）与价格（卖五为 `28, 29`） | `161925, 37.620` … `126000, 37.660` |
| 30 | 交易日期 | `2024-09-30` |
| 31 | 行情时间 | `15:00:00` |
| 32 | 交易状态（`00` 正常，`-2` 未上市，`-3`/`03` 退市，其他非 `00` 为停牌等状态） | `00` |

港股个股（`hk00700`）、港股指数（`hkHSI`，注意指数代码大写且第 11 列成交额单位为千港元，解析时 `× 1000`）、美股（`gb_aapl`）与场外基金净值（`f_005827`）的列顺序与 A 股不同，具体解析见 `provider/sina/{quote,us_quote,fund_quote}.go` 与 [行情文档](quote.md)。

## 扩展股本与财务快照行（`<code>_i`）

在 `hq.sinajs.cn/list=` 请求中追加 `<code>_i`（如 `list=sh601222,sh601222_i` 或 `list=hk00700,hk00700_i`），新浪会一并返回该证券的股本、财务摘要、证券类型与交易币种扩展行。`sina.Info`（`provider/sina/sina.go`）在一次 HTTP 请求中同时拉取行情行与 `_i` 扩展行，供 `sina.Profile`、`sina.QueryCoreMetrics` 和港股概览（`hkstock.Profile`）计算总市值、流通市值等指标。

### A 股 `<code>_i` 关键字段（`parseInfoPartProfileOfAstock`）

示例（`sh688047_i`）：

```text
var hq_str_sh688047_i="A,lxzk,-1.5600,-1.7502,-0.3800,6.9603,66.4645,40100,27964.4729,27964.4729,0,CNY,-6.2535,-7.0182,60.0600,1,-5.2800,1.2496,-1.5128,168.88,83.5,0.2,龙芯中科,K|D|0|40100|4100,149.74|99.82,20250331|-151280445.14,718.7600|91.7230,|,,1/1,EQA,,0.00,132.280|129.790|120.400,半导体,龙芯中科,1,509214702.8";
```

| 列序号（0 起） | 含义与单位 | `sec` 用途与口径说明 |
| :--- | :--- | :--- |
| 0 | 股份类别（`A` 为 A 股，`B` 为 B 股） | `BShare`：B 股股价为美元或港元，而每股净资产与利润为人民币、总股本含 A 股，`calculateCoreMetrics` 对 B 股跳过市值与估值计算 |
| 1 | 拼音首字母 | 如 `lxzk` |
| 5 | 每股净资产（元） | `VPS`：计算 `PB = 有效价格 ÷ VPS` |
| 7 | 总股本（**万股**） | `Cap`：`总市值 = 有效价格 × Cap × 10000` |
| 8 | 流通股本（**万股**） | `TradeCap`：`流通市值 = 有效价格 × TradeCap × 10000` |
| 13 | 近四个季度归母净利润（**亿元**） | `Profit`：大于 0 时计算 `PeTTM = (有效价格 × Cap) ÷ (Profit × 10000)`；注意第 18 列仅是最新报告期累计利润，不能用于 TTM |
| 34 | 所属行业名称 | `Category`（如 `半导体`） |

### 港股 `<code>_i` 关键字段（`parseInfoPartProfileOfHstock`）

示例（`hk00700_i`）：

```text
var hq_str_hk00700_i="EQTY,MAIN,542.266,345.980,2.9127,0,0,9189794319,0,9189794319,0,195076015710.40,51819945047.20,5.69,1,腾讯控股,3.700,0.5,100,腾讯控股,50028.230,209573020603.860,216730058624.020,1216841671768.900,,,0.8788,122.528696,,413.391|473.070|518.000,4.756824,2.589747,51,HKD";
```

| 列序号（0 起） | 含义与单位 | `sec` 用途与口径说明 |
| :--- | :--- | :--- |
| 0 | 港股证券类型 | `HKType`：`EQTY` 股本证券、`TRST` 交易所买卖基金/房托（ETF/REIT，第 27 列为空）、`WRNT` 权证；非 `EQTY` 不请求东方财富公司资料（见 [基础信息文档](basic.md#港股)） |
| 7 | 总股本（**股**） | `Cap`：`总市值 = 有效价格 × Cap` |
| 9 | 流通港股股本（**股**） | `TradeCap`：`流通市值 = 有效价格 × TradeCap` |
| 12 | 最新报告期净利润 | 仅单期值且未标明报表币种，**不用于**计算港股 `PeTTM` |
| 27 | 每股净资产 | 未标明报表币种（人民币报表公司与港元股价币种不同），**不用于**计算港股 `PB`；港股 `PE(TTM)` 与 `PB` 统一取东方财富已换算币种的字段 |
| 32 | 行业编码 | `Category`（数字编码，如 `51`；港股概览实际展示东方财富 F10 的中文行业名称） |
| 33 | 交易币种 | `Currency`：`HKD`、`CNY`（如双柜台 `HK80700`）、`USD` |
