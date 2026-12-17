package macro

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"time"

	"github.com/alwqx/sec/keqiang"
	"github.com/alwqx/sec/macroservice"
	"github.com/alwqx/sec/provider/cnexchange"
	"github.com/alwqx/sec/provider/federalreserve"
	"github.com/alwqx/sec/provider/fred"
	"github.com/alwqx/sec/provider/nea"
	"github.com/alwqx/sec/provider/pbc"
	"github.com/spf13/cobra"
)

// ErrInvalidQuery 表示请求的指标、区间或选项无效；与 macroservice.ErrInvalidQuery 是同一个哨兵，
// 服务层返回的参数错误同样满足 errors.Is(err, ErrInvalidQuery)。
var ErrInvalidQuery = macroservice.ErrInvalidQuery

// Category 是宏观指标的主题分类，顺序即展示顺序。
type Category struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// OptionValue 是单选选项的一个取值。
type OptionValue struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Option 是影响统一导出内容的命令参数；Values 为空时是开关。
type Option struct {
	Flag   string        `json:"flag"`
	Label  string        `json:"label"`
	Values []OptionValue `json:"values,omitempty"`
}

// Indicator 是一个宏观命令的展示信息。Period 是 --begin、--end 的格式：month、quarter 或 date。
// DefaultBegin 用于命令默认窗口经常没有观测的事件型指标，页面首次打开时使用。
// LatestEnd 是历史已封存指标的最后日期 YYYYMMDD，快捷区间从这里往前推算，而不是今天。
type Indicator struct {
	Region       string   `json:"region"`
	Command      string   `json:"command"`
	Title        string   `json:"title"`
	Category     string   `json:"category"`
	Period       string   `json:"period"`
	Options      []Option `json:"options,omitempty"`
	DefaultBegin string   `json:"default_begin,omitempty"`
	LatestEnd    string   `json:"latest_end,omitempty"`
	// EarliestBegin 是所有选项都有数据的最早所属期，更早时命令报错；桌面端快捷区间与 AI 工具的默认窗口不早于它，end 更早时报参数错误。
	// 固定资产投资各分项的覆盖起点见 nbs.InvestmentRequest.Validate，取最晚的房地产开发 202510。
	EarliestBegin string `json:"earliest_begin,omitempty"`
	// MaxDays 是日度/事件指标单次查询允许的最大天数跨度（含首尾日差），如中债国债收益率要求跨度严格小于 1 年（<= 364 天）。
	MaxDays int `json:"max_days,omitempty"`
}

var categories = []Category{
	{"growth", "增长与产出"}, {"prices", "价格"}, {"labor", "就业"}, {"consumption", "消费与收入"}, {"investment", "投资与房地产"},
	{"business", "企业"}, {"money", "货币与信贷"}, {"rates", "利率与收益率"}, {"fiscal", "财政与国债"}, {"trade", "对外贸易"}, {"market", "股票市场"},
}

var sectorOption = Option{"sector", "部门", []OptionValue{{"total", "工业总量"}, {"manufacturing", "制造业"}}}
var tradeComponentOption = Option{"component", "分类", []OptionValue{{"total", "合计"}, {"goods", "商品"}, {"services", "服务"}}}

var indicators = []Indicator{
	{"cn", "gdp", "实际GDP", "growth", "quarter", nil, "", "", "1992Q1", 0},
	{"cn", "industrial", "规模以上工业增加值", "growth", "month", nil, "", "", "199001", 0},
	{"cn", "pmi", "制造业PMI", "growth", "month", nil, "", "", "200501", 0},
	{"cn", "nonmanufacturing-pmi", "非制造业PMI", "growth", "month", nil, "", "", "200701", 0},
	{"cn", "rail-freight", "铁路货运量", "growth", "month", nil, "", "", "200501", 0},
	// 发电量 1989—1995 年只有零星月份、1996 年整年缺失，199702 起逐月连续（1 月合并到 2 月累计）。
	{"cn", "power-generation", "发电量", "growth", "month", nil, "", "", "199702", 0},
	// 全社会用电量来自国家能源局官网静态栏目列表，最早可稳定追溯至 201111（1 月不单独发布，201512/201710/202305/202605 列表缺失）。
	{"cn", "electricity-consumption", "全社会用电量", "growth", "month", []Option{{Flag: "sectors", Label: "分产业与居民"}}, "", "", nea.EarliestMonth, 0},
	// 克强指数合成视图：贷款结构表自 202001 起，贷款余额同比需要上年同月，合成值最早 202101。
	{"cn", "keqiang", "克强指数", "growth", "month", []Option{{"power-proxy", "用电量口径", []OptionValue{{keqiang.PowerConsumption, "全社会用电量"}, {keqiang.PowerGeneration, "发电量"}}}}, "", "", keqiang.EarliestMonth, 0},
	{"cn", "cpi", "CPI", "prices", "month", nil, "", "", "198701", 0},
	{"cn", "core-cpi", "核心CPI", "prices", "month", nil, "", "", "202101", 0},
	{"cn", "ppi", "PPI", "prices", "month", nil, "", "", "199610", 0},
	{"cn", "unemployment", "城镇调查失业率", "labor", "month", []Option{{Flag: "age-groups", Label: "年龄分组"}}, "", "", "201801", 0},
	{"cn", "retail", "社会消费品零售总额", "consumption", "month", nil, "", "", "200001", 0},
	{"cn", "household", "居民收入与消费", "consumption", "quarter", nil, "", "", "2013Q1", 0},
	{"cn", "investment", "固定资产投资", "investment", "month", []Option{{"sector", "分项", []OptionValue{{"total", "总量"}, {"manufacturing", "制造业"}, {"infrastructure", "基建"}, {"real-estate", "房地产开发"}}}}, "", "", "202510", 0},
	{"cn", "property", "房地产", "investment", "month", []Option{{"component", "指标", []OptionValue{{"all", "全部"}, {"sales-area", "销售面积"}, {"sales-value", "销售额"}, {"starts-area", "新开工面积"}}}}, "", "", "200001", 0},
	{"cn", "enterprise", "工业企业经营", "business", "month", []Option{{"metric", "指标", []OptionValue{{"all", "全部"}, {"profit", "利润"}, {"inventory", "存货"}, {"finished-goods", "产成品存货"}, {"receivables", "应收账款"}}}}, "", "", "199901", 0},
	{"cn", "money", "M1、M2", "money", "month", nil, "", "", "202001", 0},
	{"cn", "financing", "社会融资规模", "money", "month", nil, "", "", "201701", 0},
	{"cn", "loans", "人民币贷款", "money", "month", nil, "", "", pbc.LoansEarliestMonth, 0},
	{"cn", "deposits", "住户存款", "money", "month", nil, "", "", "202101", 0},
	{"cn", "lpr", "LPR", "rates", "month", nil, "", "", "201908", 0},
	{"cn", "reverse-repo", "七天逆回购政策利率", "rates", "date", nil, "20240722", "", "20240722", 0},
	{"cn", "reverse-repo-history", "七天逆回购中标利率历史", "rates", "date", nil, "", pbc.ReverseRepoHistoryVerifiedThrough, "20150122", 0},
	{"cn", "rrr", "存款准备金率调整", "rates", "date", nil, pbc.RRRCoverageStart, "", pbc.RRRCoverageStart, 0},
	{"cn", "treasury", "中债国债收益率", "rates", "date", nil, "", "", "20060301", 364},
	{"cn", "fiscal", "财政收支", "fiscal", "month", []Option{{"budget", "预算", []OptionValue{{"all", "全部"}, {"general", "一般公共预算"}, {"fund", "政府性基金"}}}}, "", "", "201501", 0},
	{"cn", "trade", "货物贸易", "trade", "month", []Option{{"partners-currency", "伙伴币种", []OptionValue{{"usd", "美元"}, {"cny", "人民币"}}}}, "", "", "201501", 0},
	{"cn", "services-trade", "服务贸易", "trade", "month", nil, "", "", "201601", 0},
	{"cn", "market-cap-gdp", "股票总市值/GDP", "market", "month", nil, "", "", cnexchange.EarliestMonth, 0},

	{"us", "gdp", "实际GDP", "growth", "quarter", nil, "", "", "1947Q1", 0},
	{"us", "industrial-production", "工业生产", "growth", "month", []Option{sectorOption}, "", "", "197201", 0},
	{"us", "capacity-utilization", "产能利用率", "growth", "month", []Option{sectorOption}, "", "", "197201", 0},
	{"us", "cpi", "CPI", "prices", "month", nil, "", "", "191301", 0},
	{"us", "core-cpi", "核心CPI", "prices", "month", nil, "", "", "195701", 0},
	{"us", "pce", "PCE价格指数", "prices", "month", nil, "", "", "195901", 0},
	{"us", "core-pce", "核心PCE价格指数", "prices", "month", nil, "", "", "195901", 0},
	{"us", "payrolls", "非农就业", "labor", "month", nil, "", "", "193901", 0},
	{"us", "unemployment", "失业率", "labor", "month", nil, "", "", "194801", 0},
	{"us", "participation", "劳动参与率", "labor", "month", nil, "", "", "194801", 0},
	{"us", "earnings", "平均时薪", "labor", "month", nil, "", "", "200603", 0},
	{"us", "weekly-hours", "平均每周工时", "labor", "month", nil, "", "", "200603", 0},
	{"us", "initial-claims", "初请失业金", "labor", "date", nil, "", "", "19670107", 0},
	{"us", "continued-claims", "续请失业金", "labor", "date", nil, "", "", "19670107", 0},
	{"us", "real-pce", "实际个人消费支出", "consumption", "month", []Option{{"component", "分项", []OptionValue{{"total", "总量"}, {"goods", "商品"}, {"durable-goods", "耐用品"}, {"nondurable-goods", "非耐用品"}, {"services", "服务"}}}}, "", "", "200701", 0},
	{"us", "real-income", "实际可支配个人收入", "consumption", "month", nil, "", "", "195901", 0},
	{"us", "equipment-investment", "设备投资", "investment", "quarter", []Option{{"price-basis", "价格口径", []OptionValue{{"real", "实际"}, {"nominal", "名义"}}}}, "", "", "2007Q1", 0},
	{"us", "housing-starts", "住宅开工与建筑许可", "investment", "month", []Option{{"component", "分类", []OptionValue{{"housing-starts", "住宅开工"}, {"building-permits", "建筑许可"}}}}, "", "", "196001", 0},
	{"us", "housing", "新房与成屋销售", "investment", "month", []Option{{"component", "分类", []OptionValue{{"all", "全部"}, {"new-sales", "新房"}, {"existing-sales", "成屋"}}}}, "", "", "196301", 0},
	{"us", "house-price", "FHFA房价指数", "investment", "quarter", nil, "", "", "1975Q1", 0},
	{"us", "corporate-profits", "企业税前利润", "business", "quarter", nil, "", "", "1947Q1", 0},
	{"us", "business-inventories", "商业库存", "business", "month", nil, "", "", "199201", 0},
	{"us", "new-orders", "制造业新订单", "business", "month", nil, "", "", "199202", 0},
	{"us", "money", "M2", "money", "month", nil, "", "", "195901", 0},
	{"us", "bank-credit", "商业银行信贷", "money", "month", nil, "", "", "194701", 0},
	{"us", "lending-standards", "贷款标准", "money", "quarter", nil, "", "", "1990Q2", 0},
	{"us", "debt-service", "家庭偿债比率", "money", "quarter", nil, "", "", "2005Q1", 0},
	{"us", "target-rate", "联邦基金目标区间", "rates", "date", nil, "20081216", "", federalreserve.EarliestDate, 0},
	{"us", "effr", "有效联邦基金利率", "rates", "date", nil, "", "", "20000703", 0},
	{"us", "treasury", "美债收益率", "rates", "date", nil, "", "", "19900102", 0},
	{"us", "fiscal", "财政收支", "fiscal", "month", nil, "", "", "198010", 0},
	{"us", "debt", "国债记账发行与赎回", "fiscal", "date", nil, "", "", "20051003", 0},
	{"us", "debt-cash", "国债现金发行与赎回", "fiscal", "date", nil, "", "", "20051003", 0},
	{"us", "auctions", "国债拍卖", "fiscal", "date", []Option{{"date-basis", "日期口径", []OptionValue{{"issue", "发行日"}, {"auction", "拍卖日"}}}}, "", "", "19980727", 0},
	{"us", "trade", "名义进出口", "trade", "month", []Option{tradeComponentOption}, "", "", "199201", 0},
	{"us", "real-trade", "实际进出口", "trade", "quarter", []Option{tradeComponentOption}, "", "", "1947Q1", 0},
	{"us", "market-cap-gdp", "非金融企业股票市值/GDP", "market", "quarter", nil, "", "", fred.EquityGDPEarliest, 0},
}

// Categories 返回全部主题分类。
func Categories() []Category { return slices.Clone(categories) }

// Indicators 返回全部宏观指标，按分类和展示顺序排列。
func Indicators() []Indicator { return slices.Clone(indicators) }

// applyCategoryGroups 让 --help 按主题分类列出 parent 下的指标命令。
func applyCategoryGroups(parent *cobra.Command, region string) {
	for _, category := range categories {
		parent.AddGroup(&cobra.Group{ID: category.ID, Title: category.Title + ":"})
	}
	for _, indicator := range indicators {
		if indicator.Region != region {
			continue
		}
		for _, command := range parent.Commands() {
			if command.Name() == indicator.Command {
				command.GroupID = indicator.Category
			}
		}
	}
}

var quarterPattern = regexp.MustCompile(`^\d{4}Q[1-4]$`)

// validPeriod 校验 --begin、--end 的格式；覆盖范围由各命令校验。
func validPeriod(period, value string) bool {
	layout := "20060102"
	switch period {
	case "quarter":
		return quarterPattern.MatchString(value)
	case "month":
		layout = "200601"
	}
	parsed, err := time.Parse(layout, value)
	return err == nil && parsed.Format(layout) == value
}

// ExportQuery 是一次统一导出查询，只接受指标清单内的指标和选项。
type ExportQuery struct {
	Region, Command string
	Begin, End      string
	Options         map[string]string
	Refresh         bool
	// Summary 为 true 时附加各序列的前值与近期变化（--summary）。
	Summary bool
}

// Export 返回指标的统一格式 JSON（与命令的 --standard-json 输出一致）。已迁移到 macroservice 的指标直接调用服务层，
// 其余指标仍在进程内运行命令的 --standard-json。
func Export(ctx context.Context, query ExportQuery) ([]byte, error) {
	index := slices.IndexFunc(indicators, func(item Indicator) bool {
		return item.Region == query.Region && item.Command == query.Command
	})
	if index < 0 {
		return nil, fmt.Errorf("%w: 未知指标 %s %s", ErrInvalidQuery, query.Region, query.Command)
	}
	for _, value := range []string{query.Begin, query.End} {
		if value != "" && !validPeriod(indicators[index].Period, value) {
			return nil, fmt.Errorf("%w: 所属期 %q 格式无效", ErrInvalidQuery, value)
		}
	}
	if query.Begin != "" && query.End != "" && query.Begin > query.End {
		return nil, fmt.Errorf("%w: 开始不能晚于结束", ErrInvalidQuery)
	}
	// options 只保留清单内且取值合法的选项，开关取值为 "true"。
	options := map[string]string{}
	for _, option := range indicators[index].Options {
		value := query.Options[option.Flag]
		switch {
		case value == "":
		case len(option.Values) == 0:
			if value != "true" {
				return nil, fmt.Errorf("%w: 选项 %s 的取值 %q 无效", ErrInvalidQuery, option.Flag, value)
			}
			options[option.Flag] = value
		case slices.ContainsFunc(option.Values, func(item OptionValue) bool { return item.Value == value }):
			options[option.Flag] = value
		default:
			return nil, fmt.Errorf("%w: 选项 %s 的取值 %q 无效", ErrInvalidQuery, option.Flag, value)
		}
	}
	query.Options = options
	if macroservice.Supports(query.Region, query.Command) {
		return exportService(ctx, query)
	}
	return exportCommand(ctx, query, indicators[index].Options)
}

// exportService 通过服务层取数，输出与 writeDataset 相同的 JSON。
func exportService(ctx context.Context, query ExportQuery) ([]byte, error) {
	begin := query.Begin
	if query.Summary && begin == "" {
		// 与命令的 --summary 一致：日度、周度指标放宽默认开始日期，覆盖近期变化窗口。
		if widened, ok := summaryBegin(query.Region, query.Command, query.End, time.Now().In(time.FixedZone("CST", 8*60*60))); ok {
			begin = widened
		}
	}
	dataset, err := macroservice.Dataset(ctx, macroservice.Query{
		Region: query.Region, Command: query.Command, Options: query.Options,
		Common: macroservice.Common{Begin: begin, End: query.End, Refresh: query.Refresh},
	})
	if err != nil {
		return nil, err
	}
	if query.Summary {
		dataset.WithSummary()
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(dataset); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// exportCommand 在进程内运行指标命令的 --standard-json；query.Options 已按清单校验。
func exportCommand(ctx context.Context, query ExportQuery, listed []Option) ([]byte, error) {
	args := []string{query.Region, query.Command, "--standard-json"}
	if query.Summary {
		args = append(args, "--summary")
	}
	if query.Begin != "" {
		args = append(args, "--begin="+query.Begin)
	}
	if query.End != "" {
		args = append(args, "--end="+query.End)
	}
	for _, option := range listed {
		value, ok := query.Options[option.Flag]
		switch {
		case !ok:
		case len(option.Values) == 0:
			args = append(args, "--"+option.Flag)
		default:
			args = append(args, "--"+option.Flag+"="+value)
		}
	}
	root := NewMacroCLI()
	if query.Refresh {
		// 部分命令没有缓存，也就没有 --refresh。
		if command, _, err := root.Find(args[:2]); err == nil && command.Flags().Lookup("refresh") != nil {
			args = append(args, "--refresh")
		}
	}
	var out bytes.Buffer
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SilenceUsage, root.SilenceErrors = true, true
	if err := root.ExecuteContext(ctx); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
