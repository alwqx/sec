package macro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alwqx/sec/crossasset"
	"github.com/alwqx/sec/provider/bond"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/forex"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/history"
	"github.com/alwqx/sec/provider/macrodata"
	"github.com/alwqx/sec/provider/metal"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/types"
	"github.com/alwqx/sec/utils"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

// 联合观察的资产和宏观序列数量上限，控制查询量和表格宽度。
const (
	maxCrossAssets = 4
	maxCrossMacros = 4
	// crossAssetMaxDays 是单次对齐的最大自然日跨度。
	crossAssetMaxDays = 3 * 366
	// crossAssetLookbackDays 是宏观序列在对齐开始日之前多取的天数，让第一行也能找到已公布的最新一期。
	crossAssetLookbackDays = 400
	// crossAssetAssetLookbackDays 是资产在开始日之前多取的天数：收盘晚于锚或遇对方市场节假日时，第一行也有值。
	crossAssetAssetLookbackDays = 30
	// crossEventLeadDays 是事件型序列在结束日之后多取的天数：所属期是生效日，公告早于生效，已公告未生效的事件也要取回。
	crossEventLeadDays = 60
)

// eventIndicators 是所属期为生效日、公告早于生效的事件型指标：从最早可用期开始取（低频调整可能多年不变），
// 结束期放宽到对齐结束日之后，完全靠 available_at 判断何时可得。futureEnd 表示命令接受晚于今天的结束日；
// 不接受时取到 UTC 今天，公告当天、次日才生效的调整可能尚未收录。
var eventIndicators = map[string]struct{ futureEnd bool }{
	"cn/reverse-repo": {futureEnd: true},
	"us/target-rate":  {futureEnd: false},
}

// multiEventIndicators 是同一所属期可能有多条数值（多个适用范围或多笔证券）的指标，不能作为单一序列对齐。
var multiEventIndicators = map[string]string{
	"cn/rrr":      "存款准备金率调整同一生效日可能有多个适用范围（如全面降准与特定机构），同一序列没有唯一值",
	"us/auctions": "国债拍卖同一日有多笔不同证券，同一序列没有唯一值",
}

// AssetKinds 是可参与对齐的资产类型和写法，供 CLI、MCP 与 Desktop 提示。
var AssetKinds = []string{"stock:<代码>（沪深、港股、美股，如 stock:SH600519、stock:$AAPL）", "fx:USD/CNY|USD/HKD（纽约 12:00 汇率）", "gold:Au99.99|Ag99.99（上海金交所）", "bond:<期限>（美债收益率，如 bond:10y）"}

var bondTenors = map[string]func(*bond.BondYieldItem) (float64, string){
	"1m":  func(i *bond.BondYieldItem) (float64, string) { return i.BC1Month, "1m" },
	"3m":  func(i *bond.BondYieldItem) (float64, string) { return i.BC3Month, "3m" },
	"6m":  func(i *bond.BondYieldItem) (float64, string) { return i.BC6Month, "6m" },
	"1y":  func(i *bond.BondYieldItem) (float64, string) { return i.BC1Year, "1y" },
	"2y":  func(i *bond.BondYieldItem) (float64, string) { return i.BC2Year, "2y" },
	"3y":  func(i *bond.BondYieldItem) (float64, string) { return i.BC3Year, "3y" },
	"5y":  func(i *bond.BondYieldItem) (float64, string) { return i.BC5Year, "5y" },
	"7y":  func(i *bond.BondYieldItem) (float64, string) { return i.BC7Year, "7y" },
	"10y": func(i *bond.BondYieldItem) (float64, string) { return i.BC10Year, "10y" },
	"20y": func(i *bond.BondYieldItem) (float64, string) { return i.BC20Year, "20y" },
	"30y": func(i *bond.BondYieldItem) (float64, string) { return i.BC30Year, "30y" },
}

// CrossAssetQuery 是一次联合观察：Assets 第一个是锚，行即其交易日；Macros 写作 region/command[:series_id]。
// Begin、End 为 YYYYMMDD，为空时取北京时间今天往前一年。
type CrossAssetQuery struct {
	Assets  []string
	Macros  []string
	Begin   string
	End     string
	Refresh bool
}

// errInvalidCross 是跨资产查询的参数错误；errors.Is(err, ErrInvalidQuery) 为真，调用方按参数错误处理。
type errInvalidCross struct{ msg string }

func (e *errInvalidCross) Error() string        { return "无效的跨资产查询: " + e.msg }
func (e *errInvalidCross) Is(target error) bool { return target == ErrInvalidQuery }

func invalidCross(format string, args ...any) error {
	return &errInvalidCross{msg: fmt.Sprintf(format, args...)}
}

type assetSpec struct{ kind, symbol string }

type macroSpec struct{ region, command, seriesID string }

func (m macroSpec) id() string {
	id := m.region + "/" + m.command
	if m.seriesID != "" {
		id += ":" + m.seriesID
	}
	return id
}

func parseAssetSpec(text string) (assetSpec, error) {
	kind, symbol, ok := strings.Cut(strings.TrimSpace(text), ":")
	kind, symbol = strings.ToLower(strings.TrimSpace(kind)), strings.TrimSpace(symbol)
	if !ok || symbol == "" {
		return assetSpec{}, invalidCross("资产写法 %q 无效，应为 类型:代码，可选：%s", text, strings.Join(AssetKinds, "；"))
	}
	switch kind {
	case "stock":
	case "fx":
		symbol = strings.ToUpper(symbol)
		if err := forex.ValidatePairs([]string{symbol}, forex.FREDPairs); err != nil {
			return assetSpec{}, invalidCross("%v（纽约 12:00 汇率）", err)
		}
	case "gold":
		inst, err := metal.FindInstrument(symbol)
		if err != nil {
			return assetSpec{}, invalidCross("%v", err)
		}
		symbol = inst.ID
	case "bond":
		symbol = strings.ToLower(symbol)
		if _, ok := bondTenors[symbol]; !ok {
			return assetSpec{}, invalidCross("不支持美债期限 %s，可选 1m、3m、6m、1y、2y、3y、5y、7y、10y、20y、30y", symbol)
		}
	default:
		return assetSpec{}, invalidCross("不支持资产类型 %s，可选：%s", kind, strings.Join(AssetKinds, "；"))
	}
	return assetSpec{kind: kind, symbol: symbol}, nil
}

func parseMacroSpec(text string) (macroSpec, error) {
	text = strings.TrimSpace(text)
	head, seriesID, _ := strings.Cut(text, ":")
	region, command, ok := strings.Cut(head, "/")
	spec := macroSpec{region: strings.ToLower(strings.TrimSpace(region)), command: strings.ToLower(strings.TrimSpace(command)), seriesID: strings.TrimSpace(seriesID)}
	if !ok || !slices.ContainsFunc(indicators, func(item Indicator) bool { return item.Region == spec.region && item.Command == spec.command }) {
		return macroSpec{}, invalidCross("宏观序列写法 %q 无效，应为 region/command[:series_id]，如 us/effr、cn/money:cn.m2.pbc-m2.yoy_percent（指标见 sec macro list）", text)
	}
	if reason, multi := multiEventIndicators[spec.region+"/"+spec.command]; multi {
		return macroSpec{}, invalidCross("%s/%s 不支持跨资产对齐：%s；请用 sec macro %s %s 查看全部事件", spec.region, spec.command, reason, spec.region, spec.command)
	}
	return spec, nil
}

func validDay(value string) bool {
	parsed, err := time.Parse("20060102", value)
	return err == nil && parsed.Format("20060102") == value
}

// crossAssetNow 便于测试固定今天。
var crossAssetNow = time.Now

func (q *CrossAssetQuery) normalize() (begin, end time.Time, assets []assetSpec, macros []macroSpec, err error) {
	if len(q.Assets) == 0 {
		return begin, end, nil, nil, invalidCross("至少指定一个资产，第一个资产是对齐的锚")
	}
	if len(q.Assets) > maxCrossAssets || len(q.Macros) > maxCrossMacros {
		return begin, end, nil, nil, invalidCross("最多 %d 个资产、%d 条宏观序列", maxCrossAssets, maxCrossMacros)
	}
	seen := map[string]bool{}
	for _, text := range q.Assets {
		spec, err := parseAssetSpec(text)
		if err != nil {
			return begin, end, nil, nil, err
		}
		if key := spec.kind + ":" + spec.symbol; seen[key] {
			return begin, end, nil, nil, invalidCross("资产重复：%s", key)
		} else {
			seen[key] = true
		}
		assets = append(assets, spec)
	}
	for _, text := range q.Macros {
		spec, err := parseMacroSpec(text)
		if err != nil {
			return begin, end, nil, nil, err
		}
		if seen[spec.id()] {
			return begin, end, nil, nil, invalidCross("宏观序列重复：%s", spec.id())
		}
		seen[spec.id()] = true
		macros = append(macros, spec)
	}
	today := crossAssetNow().In(forex.Beijing)
	if q.End == "" {
		q.End = today.Format("20060102")
	}
	if !validDay(q.End) {
		return begin, end, nil, nil, invalidCross("结束日期 %q 无效，请使用 YYYYMMDD", q.End)
	}
	end, _ = time.Parse("20060102", q.End)
	if q.Begin == "" {
		begin = end.AddDate(-1, 0, 0)
		// 默认区间不超过所选指标的单次跨度上限（如中债国债收益率 364 天），避免默认查询就报错。
		for _, spec := range macros {
			if item := indicatorOf(spec); item.MaxDays > 0 {
				if limit := end.AddDate(0, 0, -item.MaxDays); begin.Before(limit) {
					begin = limit
				}
			}
		}
		q.Begin = begin.Format("20060102")
	}
	if !validDay(q.Begin) {
		return begin, end, nil, nil, invalidCross("开始日期 %q 无效，请使用 YYYYMMDD", q.Begin)
	}
	begin, _ = time.Parse("20060102", q.Begin)
	switch {
	case begin.After(end):
		return begin, end, nil, nil, invalidCross("开始日期不能晚于结束日期")
	case q.End > today.Format("20060102"):
		return begin, end, nil, nil, invalidCross("结束日期不能晚于北京时间今天")
	case end.Sub(begin) > crossAssetMaxDays*24*time.Hour:
		return begin, end, nil, nil, invalidCross("区间最长约 3 年，请缩短")
	}
	return begin, end, assets, macros, nil
}

// 便于测试替换的取数函数；crossMacroExport 为 nil 时用 Export（直接赋值会形成包初始化循环）。
var (
	crossAssetFetch  = fetchAsset
	crossMacroExport func(context.Context, ExportQuery) ([]byte, error)
)

// CrossAsset 取数并按可得时刻对齐：资产和宏观序列并发查询，任一失败时返回带名称的错误。
func CrossAsset(ctx context.Context, q CrossAssetQuery) (*crossasset.Result, error) {
	begin, end, assets, macros, err := q.normalize()
	if err != nil {
		return nil, err
	}
	req := crossasset.Request{Begin: begin.Format(time.DateOnly), End: end.Format(time.DateOnly), Assets: make([]crossasset.Asset, len(assets)), Macros: make([]crossasset.MacroSeries, len(macros))}
	errs := make([]error, len(assets)+len(macros))
	var wg sync.WaitGroup
	fetch, export := crossAssetFetch, crossMacroExport
	if export == nil {
		export = Export
	}
	for i, spec := range assets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = utils.Recover(ctx, "cross-asset "+spec.kind+":"+spec.symbol, func() error {
				asset, err := fetch(ctx, spec, begin.AddDate(0, 0, -crossAssetAssetLookbackDays), end, q.Refresh)
				if err != nil {
					return fmt.Errorf("资产 %s:%s 查询失败：%w", spec.kind, spec.symbol, err)
				}
				req.Assets[i] = asset
				return nil
			})
		}()
	}
	for i, spec := range macros {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[len(assets)+i] = utils.Recover(ctx, "cross-asset "+spec.id(), func() error {
				series, err := fetchMacro(ctx, export, spec, begin, end, q.Refresh)
				if err != nil {
					return fmt.Errorf("宏观序列 %s 查询失败：%w", spec.id(), err)
				}
				req.Macros[i] = series
				return nil
			})
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, asset := range req.Assets {
		if ids[asset.ID] {
			return nil, invalidCross("资产重复：%s（不同写法指向同一证券）", asset.ID)
		}
		ids[asset.ID] = true
	}
	req.Now = crossAssetNow()
	if len(req.Assets[0].Points) == 0 {
		return nil, invalidCross("锚资产 %s 在 %s 至 %s 没有数据，换一个区间或资产", req.Assets[0].ID, req.Begin, req.End)
	}
	result, err := crossasset.Align(req)
	if errors.Is(err, crossasset.ErrAmbiguousSeries) {
		return nil, invalidCross("%v", err)
	}
	if err == nil && len(result.Rows) == 0 {
		// 锚资产多取了回看数据，区间内没有已收盘的交易日（节假日、停牌或只有盘中未收盘的当日）时同样报错。
		return nil, invalidCross("锚资产 %s 在 %s 至 %s 没有已收盘的交易日，换一个区间或资产", req.Assets[0].ID, req.Begin, req.End)
	}
	return result, err
}

func indicatorOf(spec macroSpec) Indicator {
	index := slices.IndexFunc(indicators, func(item Indicator) bool { return item.Region == spec.region && item.Command == spec.command })
	return indicators[index]
}

// macroWindow 把对齐区间换算成指标的所属期格式，并向前多取 crossAssetLookbackDays；受指标最早所属期和最大跨度约束。
// 事件型指标从最早可用期开始取，结束期放宽到结束日之后（见 eventIndicators）；now 用于不接受未来结束日的命令。
func macroWindow(item Indicator, begin, end, now time.Time) (string, string, error) {
	from := begin.AddDate(0, 0, -crossAssetLookbackDays)
	event, isEvent := eventIndicators[item.Region+"/"+item.Command]
	if isEvent {
		from = time.Time{}
		if event.futureEnd {
			end = end.AddDate(0, 0, crossEventLeadDays)
		} else {
			today := now.UTC()
			end = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
		}
	}
	if item.MaxDays > 0 {
		limit := end.AddDate(0, 0, -item.MaxDays)
		if begin.Before(limit) {
			return "", "", invalidCross("%s %s 单次最多查询 %d 天，请缩短对齐区间", item.Region, item.Command, item.MaxDays)
		}
		if from.Before(limit) {
			from = limit
		}
	}
	format := func(t time.Time) string {
		switch item.Period {
		case "month":
			return t.Format("200601")
		case "quarter":
			return fmt.Sprintf("%dQ%d", t.Year(), (int(t.Month())-1)/3+1)
		}
		return t.Format("20060102")
	}
	b, e := format(from), format(end)
	if item.LatestEnd != "" {
		latest := item.LatestEnd
		if item.Period == "month" && len(latest) >= 6 {
			latest = latest[:6]
		}
		if e > latest && item.Period != "quarter" {
			e = latest
		}
	}
	if item.EarliestBegin != "" && b < item.EarliestBegin {
		b = item.EarliestBegin
	}
	if b > e {
		return "", "", invalidCross("%s %s 在对齐区间内没有数据", item.Region, item.Command)
	}
	return b, e, nil
}

func fetchMacro(ctx context.Context, export func(context.Context, ExportQuery) ([]byte, error), spec macroSpec, begin, end time.Time, refresh bool) (crossasset.MacroSeries, error) {
	b, e, err := macroWindow(indicatorOf(spec), begin, end, crossAssetNow())
	if err != nil {
		return crossasset.MacroSeries{}, err
	}
	raw, err := export(ctx, ExportQuery{Region: spec.region, Command: spec.command, Begin: b, End: e, Refresh: refresh})
	if err != nil {
		return crossasset.MacroSeries{}, err
	}
	var d macrodata.Dataset
	if err := json.Unmarshal(raw, &d); err != nil {
		return crossasset.MacroSeries{}, fmt.Errorf("解析统一导出失败：%w", err)
	}
	if len(d.Series) == 0 {
		return crossasset.MacroSeries{}, fmt.Errorf("没有序列")
	}
	series := d.Series[0]
	if spec.seriesID != "" {
		i := slices.IndexFunc(d.Series, func(s macrodata.Series) bool { return s.ID == spec.seriesID })
		if i < 0 {
			ids := make([]string, 0, len(d.Series))
			for _, s := range d.Series {
				ids = append(ids, s.ID)
			}
			return crossasset.MacroSeries{}, invalidCross("%s 没有序列 %s，可选：%s", spec.region+"/"+spec.command, spec.seriesID, strings.Join(ids, "、"))
		}
		series = d.Series[i]
	}
	return crossasset.MacroSeries{ID: spec.id(), Region: spec.region, Command: spec.command, Series: series, Observations: d.Observations}, nil
}

func cacheDir(parts ...string) string {
	dir, err := utils.SecDir(parts...)
	if err != nil {
		slog.Warn("创建缓存目录失败，降级为无缓存模式", "error", err)
		return ""
	}
	return dir
}

// fetchAsset 取一条资产日序列。股票取等比前复权日收盘价（不可用时退回按金额前复权），汇率取 FRED 纽约 12:00 买入价，
// 黄金取上海金交所日收盘价，美债取财政部平价收益率。缺失值不填 0，直接跳过该日。
func fetchAsset(ctx context.Context, spec assetSpec, begin, end time.Time, refresh bool) (crossasset.Asset, error) {
	switch spec.kind {
	case "stock":
		return fetchStock(ctx, spec.symbol, begin, end)
	case "fx":
		client := fred.NewClient(cacheDir("cache", "fx", "fred"))
		client.Refresh = refresh
		result, err := client.ForexHistory(ctx, &forex.Request{Pairs: []string{spec.symbol}, Begin: begin.Format("20060102"), End: end.Format("20060102")})
		if err != nil {
			return crossasset.Asset{}, err
		}
		asset := crossasset.Asset{ID: "fx:" + spec.symbol, Label: spec.symbol + " 纽约 12:00", Kind: "fx", Unit: strings.Split(spec.symbol, "/")[1] + "/" + strings.Split(spec.symbol, "/")[0],
			Source: "美联储 H.10（经 FRED）", Market: crossasset.MarketUSFXNoon,
			Note: "纽约中午电汇买入汇率，不是人民币中间价或中国市场收盘价；作为市场价格按纽约 12:00 观测计，H.10 实际按周汇总发布，经本数据源当时未必能取得"}
		for _, o := range result.Observations {
			if o.Value != nil {
				asset.Points = append(asset.Points, crossasset.Point{Date: dashDate(o.Date), Value: *o.Value})
			}
		}
		return asset, nil
	case "gold":
		resp, err := metal.Query(ctx, &metal.QueryReq{Inst: spec.symbol, Start: begin.Format(utils.LayoutYYMMDD), End: end.Format(utils.LayoutYYMMDD), Fresh: refresh})
		if err != nil {
			return crossasset.Asset{}, err
		}
		asset := crossasset.Asset{ID: "gold:" + resp.Instrument.ID, Label: resp.Instrument.Name + " " + resp.Instrument.ID, Kind: "gold", Unit: resp.Instrument.Unit,
			Source: "上海黄金交易所", Market: crossasset.MarketSGE}
		for _, item := range resp.Data {
			if item.Close > 0 {
				asset.Points = append(asset.Points, crossasset.Point{Date: item.DateTime.Format(time.DateOnly), Value: item.Close})
			}
		}
		return asset, nil
	case "bond":
		resp, err := bond.QueryBond(ctx, &bond.QueryBondReq{Start: begin.Format(utils.LayoutYYMMDD), End: end.Format(utils.LayoutYYMMDD), CacheDir: cacheDir("cache", "bond"), Refresh: refresh})
		if err != nil {
			return crossasset.Asset{}, err
		}
		asset := crossasset.Asset{ID: "bond:" + spec.symbol, Label: "美债 " + strings.ToUpper(spec.symbol) + " 收益率", Kind: "bond", Unit: "percent",
			Source: "美国财政部平价收益率曲线", Market: crossasset.MarketUSBond}
		for _, item := range resp.Data {
			value, key := bondTenors[spec.symbol](item)
			if !item.MissingTenors[key] {
				asset.Points = append(asset.Points, crossasset.Point{Date: item.DateTime.Format(time.DateOnly), Value: value})
			}
		}
		return asset, nil
	}
	return crossasset.Asset{}, invalidCross("不支持资产类型 %s", spec.kind)
}

func dashDate(date string) string {
	if len(date) == 8 {
		return date[:4] + "-" + date[4:6] + "-" + date[6:]
	}
	return date
}

func stockMarket(sec *sina.BasicSecurity) (string, error) {
	switch sec.ExChange {
	case "sh", "sz":
		return crossasset.MarketCN, nil
	case types.ExChangeHKex:
		return crossasset.MarketHK, nil
	case types.ExChangeNasdaq, types.ExChangeNyse:
		return crossasset.MarketUS, nil
	}
	return "", invalidCross("%s（%s）不支持，只支持沪深、港股和美股", sec.ExCode, sec.Name)
}

func fetchStock(ctx context.Context, code string, begin, end time.Time) (crossasset.Asset, error) {
	secs, err := sina.Resolve(ctx, code)
	if err != nil {
		return crossasset.Asset{}, fmt.Errorf("搜索证券失败：%w", err)
	}
	if len(secs) == 0 {
		return crossasset.Asset{}, invalidCross("没有找到证券 %s", code)
	}
	sec := secs[0]
	marketID, err := stockMarket(sec)
	if err != nil {
		return crossasset.Asset{}, err
	}
	marketCode, err := history.Market(sec)
	if err != nil {
		return crossasset.Asset{}, invalidCross("%v", err)
	}
	req := &eastmoney.GetQuoteHistoryReq{Code: sec.Code, MarketCode: marketCode, FQT: eastmoney.QuoteFQTRatio, Freq: eastmoney.FreqDay,
		Begin: begin.Format(eastmoney.TimeYYMMDD), End: end.Format(eastmoney.TimeYYMMDD)}
	got, fallback, err := history.GetPreferRatio(ctx, req, req.Begin)
	if err != nil {
		return crossasset.Asset{}, err
	}
	note := "等比前复权日收盘价"
	if fallback != "" {
		note = "按金额前复权日收盘价（等比复权不可用：" + fallback + "）"
	}
	note += "；历史价格水平会随之后的分红送转重算，不是当时的成交价，与宏观修订值一样不是 point-in-time"
	if got.Note != "" {
		note += "；" + got.Note
	}
	asset := crossasset.Asset{ID: "stock:" + sec.ExCode, Label: sec.Name + " " + sec.ExCode, Kind: "stock", Unit: "price", Source: "东方财富日 K 线", Market: marketID, Note: note}
	for _, q := range got.Quotes {
		if q != nil && !math.IsNaN(q.Close) {
			asset.Points = append(asset.Points, crossasset.Point{Date: q.Date.Format(time.DateOnly), Value: q.Close})
		}
	}
	return asset, nil
}

func newCrossAssetCLI() *cobra.Command {
	command := &cobra.Command{
		Use:   "cross-asset",
		Short: "跨资产联合观察：宏观按公布时点对齐到股票、汇率、黄金、美债的交易日",
		Long: `把宏观数据和汇率、股票、黄金、美债日序列对齐到同一条时间轴：第一个资产是锚，每行是它的一个交易日，
所有值都取锚市场当日收盘（或定盘）时刻已经知道的最新值。跨时区按绝对时刻比较，例如纽约 12:00 汇率是北京时间次日 0:00，
晚于当日 A 股收盘，A 股当日行取前一天的定盘价。

宏观数据按公布时点（available_at）而不是所属期对齐：公布当日收盘前不可得的，从下一交易日生效；
只知道公布日不知道时刻的，保守按公布日当地 23:59:59 计；公布日未知的观测不参与对齐并写明原因。
宏观数值是当前可见修订值，不是公布当时的版本（point_in_time=false）。

资产写法：` + strings.Join(AssetKinds, "；") + `
宏观写法：region/command[:series_id]，series_id 省略时取第一条序列；指标见 sec macro list。`,
		Example: `  sec macro cross-asset --asset stock:SH510300 --asset fx:USD/CNY --macro cn/money:cn.m2.pbc-m2.yoy_percent --begin 20260101
  sec macro cross-asset --asset bond:10y --asset gold:Au99.99 --macro us/effr --macro us/target-rate --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := CrossAssetQuery{}
			q.Assets, _ = cmd.Flags().GetStringArray("asset")
			q.Macros, _ = cmd.Flags().GetStringArray("macro")
			q.Begin, _ = cmd.Flags().GetString("begin")
			q.End, _ = cmd.Flags().GetString("end")
			q.Refresh, _ = cmd.Flags().GetBool("refresh")
			result, err := CrossAsset(cmd.Context(), q)
			if err != nil {
				return err
			}
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				encoder := json.NewEncoder(cmd.OutOrStdout())
				encoder.SetIndent("", "  ")
				return encoder.Encode(result)
			}
			printCrossAsset(cmd.OutOrStdout(), result)
			return nil
		},
	}
	command.Flags().StringArray("asset", nil, "资产，可重复，第一个是锚（最多 4 个）")
	command.Flags().StringArray("macro", nil, "宏观序列，可重复（最多 4 条）")
	command.Flags().StringP("begin", "b", "", "开始日期 YYYYMMDD，默认结束日期前一年")
	command.Flags().StringP("end", "e", "", "结束日期 YYYYMMDD，默认北京时间今天")
	command.Flags().Bool("json", false, "输出对齐结果 JSON（含每期宏观公布时点、生效日和排除原因）")
	command.Flags().Bool("refresh", false, "重新采集并更新缓存")
	return command
}

func crossNumber(v *float64) string {
	if v == nil {
		return "—"
	}
	return formatNumber(*v, false)
}

func printCrossAsset(out io.Writer, r *crossasset.Result) {
	header := []string{"日期"}
	for _, a := range r.Assets {
		header = append(header, a.Label)
	}
	for _, m := range r.Macros {
		header = append(header, m.ID)
	}
	table := tablewriter.NewWriter(out)
	table.SetAutoFormatHeaders(false)
	table.SetHeader(header)
	for _, row := range r.Rows {
		line := []string{row.Date}
		for _, cell := range row.Assets {
			text := crossNumber(cell.Value)
			if cell.Value != nil && cell.Date != row.Date {
				text += "（" + cell.Date + "）"
			}
			line = append(line, text)
		}
		for _, cell := range row.Macros {
			text := crossNumber(cell.Value)
			if cell.Value != nil {
				text += "（" + periodText(cell.Period) + "）"
			}
			line = append(line, text)
		}
		table.Append(line)
	}
	table.Render()
	for _, m := range r.Macros {
		fmt.Fprintf(out, "\n%s：%d 期按公布时点对齐，%d 期未参与\n", m.ID, m.AlignedCount, m.ExcludedCount)
		if m.PublicationBasis != "" {
			fmt.Fprintf(out, "  公布日依据：%s\n", m.PublicationBasis)
		}
		for _, reason := range m.ExcludedReasons {
			fmt.Fprintf(out, "  未参与：%s\n", reason)
		}
	}
	fmt.Fprintln(out, "\n说明：")
	for _, note := range r.Notes {
		fmt.Fprintf(out, "- %s\n", note)
	}
	for _, a := range r.Assets {
		if a.Note != "" {
			fmt.Fprintf(out, "- %s：%s\n", a.Label, a.Note)
		}
	}
}

func periodText(period string) string {
	if len(period) == 6 && period[4] != 'Q' {
		return period[:4] + "-" + period[4:]
	}
	if len(period) == 8 {
		return dashDate(period)
	}
	return period
}
