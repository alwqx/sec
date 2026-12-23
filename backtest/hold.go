package backtest

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 持有模拟：某天买入一只证券后一直持有，按不复权价格估值，现金分红、送股、转增和拆合股逐笔记账。
// 和 Run 的信号回测是两套模型：Run 用复权价格，看不到分红和股数的变化。口径见 docs/simulate.md。

// Action 是一次除权除息。金额和比例都是每股、税前，如 10 派 3.5 送 3 转 2 是 Cash 0.35、Bonus 0.3、Transfer 0.2。
type Action struct {
	ExDate   string  `json:"ex_date"`  // 除权除息日 YYYY-MM-DD
	Cash     float64 `json:"cash"`     // 每股现金分红
	Bonus    float64 `json:"bonus"`    // 每股送股（未分配利润）
	Transfer float64 `json:"transfer"` // 每股转增（资本公积）
	Split    float64 `json:"split"`    // 拆合股比例，1 股变几股；0 表示没有拆合股
	Source   string  `json:"source"`   // eastmoney / sina / factor
	// Note 是流水里的说明，为空时按金额和比例生成。港股按每股港币写方案和标注（折算值、以股代息）。
	Note string `json:"note,omitempty"`
}

// Order 是一次买入。Shares 和 Cash 至少有一个大于 0；两个都给时买 Shares 股，Cash 是总投入，差额留作现金。
type Order struct {
	Date   string  `json:"date"`    // 买入日 YYYY-MM-DD，不是交易日时顺延到下一个交易日
	Shares int64   `json:"shares"`  // 买入股数，须为整手
	Cash   float64 `json:"cash"`    // 投入现金
	Price  float64 `json:"price"`   // 实际成交价；0 表示按收盘价（AtOpen 时按开盘价）加滑点
	AtOpen bool    `json:"at_open"` // 没有给成交价时按开盘价成交
}

// HoldOptions 是持有模拟的参数。Fees 的 Cash 字段不使用。
type HoldOptions struct {
	Fees     Config `json:"fees"`
	Reinvest bool   `json:"reinvest"` // 现金分红到账当天按收盘价整手再买入
	Tax      string `json:"tax"`      // 红利税：none（税前）、cn（A 股差别化红利税）或固定税率如 0.1
	Lot      int64  `json:"lot"`      // 一手的股数，0 表示 100
}

// 流水的类型。
const (
	HoldBuy      = "buy"
	HoldDividend = "dividend"
	HoldBonus    = "bonus"
	HoldSplit    = "split"
	HoldReinvest = "reinvest"
)

// HoldEvent 是一笔流水。
type HoldEvent struct {
	Date        string   `json:"date"`
	Type        string   `json:"type"`         // buy / dividend / bonus / split / reinvest
	Shares      int64    `json:"shares"`       // 股数变化
	SharesAfter int64    `json:"shares_after"` // 这笔之后的持股数
	Price       float64  `json:"price"`        // 成交价，分红、送转为 0
	Amount      float64  `json:"amount"`       // 买入、再投入是成交额，分红是税前金额
	Fee         float64  `json:"fee"`
	Tax         *float64 `json:"tax,omitempty"` // 红利税：扣税时分红和送转流水都有（免税为 0），其他流水和税前口径没有
	CashAfter   float64  `json:"cash_after"`    // 这笔之后的现金，已扣红利税
	Note        string   `json:"note"`
	Source      string   `json:"source"`
}

// HoldPoint 是一个交易日收盘时的资产。
type HoldPoint struct {
	Date         string  `json:"date"`
	Equity       float64 `json:"equity"`
	Shares       int64   `json:"shares"`
	Cash         float64 `json:"cash"`
	Close        float64 `json:"close"`         // 不复权收盘价，停牌时沿用上一个收盘价
	DividendsCum float64 `json:"dividends_cum"` // 累计现金分红（税前）
}

// HoldYear 是一个自然年的汇总。第一年的年初资产是投入金额。
type HoldYear struct {
	Year        string   `json:"year"`
	BeginEquity float64  `json:"begin_equity"`
	EndEquity   float64  `json:"end_equity"`
	Return      float64  `json:"return"` // 单位 %
	Dividends   float64  `json:"dividends"`
	BonusShares int64    `json:"bonus_shares"` // 送转、拆合股带来的股数变化，不含再投入买入的股数
	EndShares   int64    `json:"end_shares"`
	EndClose    float64  `json:"end_close"`
	Tax         *float64 `json:"tax,omitempty"` // 当年分红和送股的红利税，扣税时总有（免税为 0），税前口径没有
}

// HoldSummary 是持有模拟的汇总。总收益 = Dividends + PriceGain − Fees − TaxPaid。
type HoldSummary struct {
	Performance
	Begin            string  `json:"begin"` // 实际买入日
	End              string  `json:"end"`   // 最后一个交易日
	BuyPrice         float64 `json:"buy_price"`
	Invested         float64 `json:"invested"` // 总投入：只给股数时是成交额加费用，给了现金时是现金
	InitialShares    int64   `json:"initial_shares"`
	FinalShares      int64   `json:"final_shares"`
	FinalClose       float64 `json:"final_close"`
	FinalCash        float64 `json:"final_cash"`
	Dividends        float64 `json:"dividends"`         // 累计现金分红（税前）
	Reinvested       float64 `json:"reinvested"`        // 再投入的成交额
	Fees             float64 `json:"fees"`              // 买入和再投入的费用
	PriceGain        float64 `json:"price_gain"`        // 持仓市值变化 = 期末市值 − 买入成交额 − 再投入成交额
	YieldOnCost      float64 `json:"yield_on_cost"`     // 成本股息率 = 最近 12 个月现金分红 ÷ 总投入，单位 %
	SellFee          float64 `json:"sell_fee"`          // 期末一次性卖出的佣金和印花税
	LiquidationValue float64 `json:"liquidation_value"` // 期末一次性卖出后的现金，只用于展示
	Tax              string  `json:"tax"`
	// 下面三项只在扣红利税（Tax 不是 none）时输出。
	DividendsAfterTax *float64 `json:"dividends_after_tax,omitempty"` // 累计现金分红（税后）= Dividends − 现金分红的税
	TaxPaid           *float64 `json:"tax_paid,omitempty"`            // 总税额，包括送股按面值计的税
	TaxNote           string   `json:"tax_note,omitempty"`            // 税制说明
}

// HoldResult 是一次持有模拟的结果。Reference 和 ReferenceCurve 由调用方按等比前复权价格计算，引擎不填写。
type HoldResult struct {
	Order     Order        `json:"order"`
	Options   HoldOptions  `json:"options"`
	Summary   HoldSummary  `json:"summary"`
	Years     []HoldYear   `json:"years"`
	Ledger    []HoldEvent  `json:"ledger"`
	Curve     []HoldPoint  `json:"curve"`
	Reference *Performance `json:"reference"`
	// ReferenceCurve 是对照的每日资产，取不到复权价格时为空。
	ReferenceCurve []ReferencePoint `json:"reference_curve,omitempty"`
	Warnings       []string         `json:"warnings"`
}

// 红利税制。固定税率用小数表示，如 0.1。
const (
	TaxNone = "none" // 税前，不扣税
	TaxCN   = "cn"   // A 股差别化红利税
)

// ParseTax 解析红利税制，返回规范写法和固定税率：none / cn 的税率为 0，空字符串按 none 处理。
func ParseTax(text string) (string, float64, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	switch text {
	case "", TaxNone:
		return TaxNone, 0, nil
	case TaxCN:
		return TaxCN, 0, nil
	}
	rate, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(rate) || math.Signbit(rate) || rate >= 1 {
		return "", 0, fmt.Errorf("红利税只能是 none、cn 或 0 到 1 之间的固定税率（如 0.1 表示 10%%）: %q", text)
	}
	return strconv.FormatFloat(rate, 'f', -1, 64), rate, nil
}

// taxRule 计算一笔分红的税率：cn 按买入批次到卖出日的持有期分档，固定税率只对现金分红扣税。
type taxRule struct {
	kind string  // none / cn / fixed
	rate float64 // 固定税率
	sell string  // cn 按这一天卖出计算持有期
}

// addMonths 加 n 个月，月末不够时取当月最后一天（如 1 月 31 日加 1 个月是 2 月 28 日或 29 日）。
func addMonths(t time.Time, n int) time.Time {
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1)
}

// cnRate 返回 A 股差别化红利税率。持股期限从取得日算到卖出日的前一天：
// 卖出日不晚于取得日加 1 个月是 1 个月以内（含 1 个月），20%；不晚于加 1 年是 1 个月到 1 年（含 1 年），10%；之后免税。
// 如 2025-03-10 买入，2026-03-10 卖出持有正好 1 年，10%；2026-03-11 卖出超过 1 年，免税。
func cnRate(acquired, sell string) float64 {
	from, err1 := time.Parse(time.DateOnly, acquired)
	to, err2 := time.Parse(time.DateOnly, sell)
	if err1 != nil || err2 != nil {
		return 0.2
	}
	switch {
	case !to.After(addMonths(from, 1)):
		return 0.2
	case !to.After(addMonths(from, 12)):
		return 0.1
	}
	return 0
}

// cnBracket 是税率对应的持有期文字。
func cnBracket(rate float64) string {
	switch rate {
	case 0.2:
		return "持有 1 个月以内 20%"
	case 0.1:
		return "持有 1 个月到 1 年 10%"
	}
	return "持有超过 1 年免税"
}

// taxLot 是一批取得日相同的股份：买入、再投入各是一批，送转、拆合股得到的股份并入原来的批次。
type taxLot struct {
	date   string
	shares int64
}

// scaleLots 把送转、拆合股后的总股数分到各批次：每批按比例向下取整，取整剩下的股数按先进先出并入最早的一批。
func scaleLots(lots []taxLot, ratio float64, total int64) {
	sum := int64(0)
	for i := range lots {
		lots[i].shares = floorShares(float64(lots[i].shares) * ratio)
		sum += lots[i].shares
	}
	if len(lots) > 0 {
		lots[0].shares += total - sum
	}
}

// taxOn 计算每股 perShare 元应税金额在各批次上的税额，没有扣税时返回 0。
// 第二个返回值是 cn 的说明，如「红利税：持有 1 个月到 1 年 10%」；有几批时按税率档位合并列出。
func (r taxRule) taxOn(lots []taxLot, perShare float64) (float64, string) {
	switch r.kind {
	case "fixed":
		total := int64(0)
		for _, l := range lots {
			total += l.shares
		}
		return round(float64(total) * perShare * r.rate), ""
	case TaxCN:
		// 按税率档位合并批次，持有多年、多次再投入时说明也不会太长。
		type group struct {
			lots, shares int64
			first, last  string
		}
		tax := 0.0
		groups := map[float64]*group{}
		for _, l := range lots {
			if l.shares <= 0 {
				continue
			}
			rate := cnRate(l.date, r.sell)
			tax += float64(l.shares) * perShare * rate
			g := groups[rate]
			if g == nil {
				g = &group{first: l.date}
				groups[rate] = g
			}
			g.lots++
			g.shares += l.shares
			g.last = l.date
		}
		parts := []string{}
		for _, rate := range []float64{0, 0.1, 0.2} {
			g := groups[rate]
			switch {
			case g == nil:
			case len(groups) == 1 && g.lots == 1:
				// 只有一批时只写持有期。
				parts = append(parts, cnBracket(rate))
			case g.lots == 1:
				parts = append(parts, fmt.Sprintf("%s 取得的 %d 股%s", g.first, g.shares, cnBracket(rate)))
			default:
				parts = append(parts, fmt.Sprintf("%s 至 %s 取得的 %d 批共 %d 股%s", g.first, g.last, g.lots, g.shares, cnBracket(rate)))
			}
		}
		return round(tax), "红利税：" + strings.Join(parts, "，")
	}
	return 0, ""
}

// taxNote 是税制的文字说明，税前口径返回空字符串。
func taxNote(tax string, rate float64, sell string) string {
	switch tax {
	case TaxNone:
		return ""
	case TaxCN:
		return fmt.Sprintf("A 股差别化红利税：按 %s 全部卖出计算每批股份的持有期（再投入买入的股份从再投入日算，送转股份随原股份），持有超过 1 年免税，1 个月到 1 年 10%%，1 个月以内 20%%；送股按面值 1 元计税，转增不计税；税额在分红入账时从现金里扣", sell)
	}
	return fmt.Sprintf("固定税率 %s%%：每笔现金分红入账时扣税，送转不计税", trimFloat(rate*100))
}

// ValidateHold 检查买入和参数，不需要行情，命令行可以在联网之前报错。
func ValidateHold(order Order, opts HoldOptions) error {
	fees := opts.Fees
	fees.Cash = DefaultConfig().Cash
	if err := fees.Validate(); err != nil {
		return err
	}
	if _, _, err := ParseTax(opts.Tax); err != nil {
		return err
	}
	size := opts.Lot
	if size == 0 {
		size = lot
	}
	if _, err := time.Parse(time.DateOnly, order.Date); err != nil {
		return fmt.Errorf("买入日须为 YYYY-MM-DD: %q", order.Date)
	}
	switch {
	case size < 0:
		return errors.New("每手股数不能为负数")
	case order.Shares < 0 || order.Cash < 0 || order.Price < 0 || math.IsNaN(order.Cash) || math.IsNaN(order.Price):
		return errors.New("股数、现金和成交价不能为负数")
	case order.Shares == 0 && order.Cash == 0:
		return errors.New("股数和现金至少给一个")
	case order.Shares%size != 0:
		return fmt.Errorf("买入股数须为 %d 股的整数倍", size)
	case order.Cash > 1e10:
		return errors.New("投入现金不能超过 100 亿元")
	}
	return nil
}

// tradable 判断当天能否成交：有成交量、价格为正。
func tradable(bar Bar, atOpen bool) bool {
	return bar.Volume > 0 && bar.Close > 0 && (!atOpen || bar.Open > 0)
}

// floorShares 对送转后的股数向下取整，加一点余量去掉浮点误差（1000 × 1.3 可能算成 1299.9999）。
func floorShares(value float64) int64 {
	return int64(math.Floor(value + 1e-6))
}

// splitNote 返回拆合股或份额折算的文字。
func splitNote(ratio float64) string {
	if ratio < 1 {
		return fmt.Sprintf("1 股合为 %s 股", trimFloat(ratio))
	}
	return fmt.Sprintf("1 股拆为 %s 股", trimFloat(ratio))
}

// actionNote 返回除权除息的文字。Note 不为空时直接使用（港股）；A 股分红送转按「10 派 3.5 送 3 转 2」显示；
// 差价复权因子反推的事件（沪深基金、美股，Source == "factor"）按每股派现与拆合股显示，不写币种单位。
func actionNote(a Action) string {
	if a.Note != "" {
		if a.Split > 0 && a.Split != 1 {
			return a.Note + "，" + splitNote(a.Split)
		}
		return a.Note
	}
	if a.Source == "factor" {
		parts := []string{}
		if a.Cash > 0 {
			parts = append(parts, "每股派 "+trimFloat(a.Cash))
		}
		if a.Split > 0 && a.Split != 1 {
			parts = append(parts, splitNote(a.Split))
		}
		return strings.Join(parts, "，")
	}
	parts := []string{}
	if a.Cash > 0 {
		parts = append(parts, fmt.Sprintf("派 %s 元", trimFloat(a.Cash*10)))
	}
	if a.Bonus > 0 {
		parts = append(parts, "送 "+trimFloat(a.Bonus*10))
	}
	if a.Transfer > 0 {
		parts = append(parts, "转 "+trimFloat(a.Transfer*10))
	}
	text := ""
	if len(parts) > 0 {
		text = "10 " + strings.Join(parts, " ")
	}
	if a.Split > 0 && a.Split != 1 {
		text = strings.TrimSpace(text + " " + splitNote(a.Split))
	}
	return text
}

func trimFloat(value float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", value), "0"), ".")
}

// Hold 模拟买入后一直持有。bars 是不复权日线，按日期升序；actions 是除权除息，顺序不限。
// 每个交易日先结算除权除息日在上一个交易日之后、不晚于当天的事件（停牌期间的除权在复牌日结算），
// 权益按上一个交易日收盘时的持股数计算，所以买入日当天除权的拿不到；再投入按当天收盘价整手买入，当天停牌时顺延。
func Hold(bars []Bar, actions []Action, order Order, opts HoldOptions) (*HoldResult, error) {
	if err := ValidateHold(order, opts); err != nil {
		return nil, err
	}
	if opts.Lot == 0 {
		opts.Lot = lot
	}
	tax, taxRate, _ := ParseTax(opts.Tax)
	opts.Tax = tax
	if len(bars) == 0 {
		return nil, ErrNoBars
	}
	cfg := opts.Fees
	start := -1
	for i, bar := range bars {
		if bar.Date >= order.Date && tradable(bar, order.AtOpen && order.Price == 0) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("%s 之后没有可以成交的交易日", order.Date)
	}
	first := bars[start]
	price := order.Price
	if price == 0 {
		base := first.Close
		if order.AtOpen {
			base = first.Open
		}
		price = base * (1 + cfg.Slippage)
	}
	shares := order.Shares
	if shares == 0 {
		if shares = buyLots(order.Cash, price, cfg, opts.Lot); shares == 0 {
			return nil, fmt.Errorf("投入现金 %.2f 元不够买 %d 股（成交价 %.3f）", order.Cash, opts.Lot, price)
		}
	}
	amount := float64(shares) * price
	buyFee := fee(amount, cfg, false)
	invested := round(amount + buyFee)
	cash := 0.0
	if order.Cash > 0 {
		if amount+buyFee > order.Cash+1e-9 {
			return nil, fmt.Errorf("投入现金 %.2f 元不够买 %d 股，需要 %.2f 元（成交价 %.3f，含费用 %.2f）", order.Cash, shares, invested, price, buyFee)
		}
		invested = order.Cash
		cash = order.Cash - amount - buyFee
	}
	result := &HoldResult{Order: order, Options: opts, Years: []HoldYear{}, Ledger: []HoldEvent{}, Curve: make([]HoldPoint, 0, len(bars)-start), Warnings: []string{}}
	sorted := append([]Action(nil), actions...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ExDate < sorted[j].ExDate })
	note := ""
	if first.Date != order.Date {
		note = fmt.Sprintf("%s 不能成交，顺延到 %s", order.Date, first.Date)
		// 顺延期间的除权除息还没有持股，拿不到，在流水里说明。
		skipped := []string{}
		for _, a := range sorted {
			if a.ExDate > order.Date && a.ExDate <= first.Date {
				skipped = append(skipped, a.ExDate)
			}
		}
		if len(skipped) > 0 {
			note += fmt.Sprintf("，期间 %s 的除权除息不计入", strings.Join(skipped, "、"))
		}
	}
	result.Ledger = append(result.Ledger, HoldEvent{first.Date, HoldBuy, shares, shares, round(price*1000) / 1000, round(amount), buyFee, nil, round(cash), note, ""})
	rule := taxRule{kind: tax, rate: taxRate, sell: bars[len(bars)-1].Date}
	if tax != TaxNone && tax != TaxCN {
		rule.kind = "fixed"
	}
	lots := []taxLot{{first.Date, shares}}
	taxed := tax != TaxNone
	// taxOf 是流水里的税额：扣税时分红和送转都写（免税为 0），税前口径不写。
	taxOf := func(v float64) *float64 {
		if !taxed {
			return nil
		}
		return &v
	}

	next := sort.Search(len(sorted), func(k int) bool { return sorted[k].ExDate > first.Date })
	fees, dividends, reinvested, taxCash, taxPaid := buyFee, 0.0, 0.0, 0.0, 0.0
	pool, pending := 0.0, false // 等待再投入的分红现金
	// syncPool 让待再投入的金额不超过账上现金：送股税把现金扣成负数后，后面的分红先补上欠的税，余下的再投入。
	// 税前口径下现金总是不少于 pool（买入剩下的零头 + pool），不受影响。
	syncPool := func() { pool = math.Min(pool, math.Max(0, cash)) }
	lastClose := first.Close
	for i := start; i < len(bars); i++ {
		bar := bars[i]
		if i > start {
			// 同一除权日的现金分红都按除权前的股数计算，再依次送转、拆合股（同日拆股和分红按先分红后拆股处理）；
			// 停牌期间跨越多个不同除权日时，按除权日先后依次更新持股基数。
			base := shares
			baseLots := append([]taxLot(nil), lots...)
			prevExDate := ""
			for ; next < len(sorted) && sorted[next].ExDate <= bar.Date; next++ {
				a := sorted[next]
				if prevExDate != "" && a.ExDate != prevExDate {
					base = shares
					baseLots = append([]taxLot(nil), lots...)
				}
				prevExDate = a.ExDate
				if a.Cash > 0 && base > 0 {
					value := round(float64(base) * a.Cash)
					t, why := rule.taxOn(baseLots, a.Cash)
					cash += value - t
					dividends += value
					taxCash += t
					taxPaid += t
					pool += value - t
					syncPool()
					pending = opts.Reinvest
					result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldDividend, 0, shares, 0, value, 0, taxOf(t), round(cash), joinNote(dividendNote(a, bar.Date), why), a.Source})
				}
				if ratio := a.Bonus + a.Transfer; ratio > 0 && shares > 0 {
					after := floorShares(float64(shares) * (1 + ratio))
					t, why := 0.0, ""
					if a.Bonus > 0 && rule.kind == TaxCN {
						// 送股按面值 1 元计税，转增不计税。用 lots 而不是 baseLots：送股按当时的持股计算，
						// 同一天前面的送转、拆合股已经改变了股数（现金分红按除权前的持股，所以用 baseLots）。
						t, why = rule.taxOn(lots, a.Bonus)
						why = strings.Replace(why, "红利税：", "送股按面值 1 元计税：", 1)
						cash -= t
						taxPaid += t
						pool = math.Max(0, pool-t)
						syncPool()
						if t > 0 && cash < -1e-9 {
							result.Warnings = append(result.Warnings, fmt.Sprintf("%s 送股税 %.2f 元超过账上现金，现金记为 %.2f 元，相当于需要另行补缴（实际在卖出时从卖出款中扣）", bar.Date, t, round(cash)))
						}
					}
					result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldBonus, after - shares, after, 0, 0, 0, taxOf(t), round(cash), joinNote(dividendNote(a, bar.Date), why), a.Source})
					scaleLots(lots, 1+ratio, after)
					shares = after
				}
				if a.Split > 0 && a.Split != 1 && shares > 0 {
					after := floorShares(float64(shares) * a.Split)
					result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldSplit, after - shares, after, 0, 0, 0, nil, round(cash), dividendNote(a, bar.Date), a.Source})
					scaleLots(lots, a.Split, after)
					shares = after
				}
			}
		}
		if pending && tradable(bar, false) {
			buyPrice := bar.Close * (1 + cfg.Slippage)
			if n := buyLots(pool, buyPrice, cfg, opts.Lot); n > 0 {
				value := float64(n) * buyPrice
				f := fee(value, cfg, false)
				cash -= value + f
				pool -= value + f
				fees += f
				reinvested += value
				shares += n
				lots = append(lots, taxLot{bar.Date, n})
				result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldReinvest, n, shares, round(buyPrice*1000) / 1000, round(value), f, nil, round(cash), "", ""})
			}
			pending = false
		}
		if bar.Close > 0 {
			lastClose = bar.Close
		}
		result.Curve = append(result.Curve, HoldPoint{bar.Date, round(cash + float64(shares)*lastClose), shares, round(cash), lastClose, round(dividends)})
	}

	last := result.Curve[len(result.Curve)-1]
	points := make([]Point, len(result.Curve))
	for i, p := range result.Curve {
		points[i] = Point{Date: p.Date, Equity: p.Equity}
	}
	s := HoldSummary{
		Performance: performance(points, invested, func(p Point) float64 { return p.Equity }),
		Begin:       first.Date, End: last.Date, BuyPrice: round(price*1000) / 1000, Invested: round(invested),
		InitialShares: order.Shares, FinalShares: shares, FinalClose: lastClose, FinalCash: round(cash),
		Dividends: round(dividends), Reinvested: round(reinvested), Fees: round(fees), Tax: opts.Tax,
	}
	if tax != TaxNone {
		after, paid := round(dividends-taxCash), round(taxPaid)
		s.DividendsAfterTax, s.TaxPaid = &after, &paid
		s.TaxNote = taxNote(tax, taxRate, last.Date)
	}
	if s.InitialShares == 0 {
		s.InitialShares = result.Ledger[0].Shares
	}
	s.PriceGain = round(float64(shares)*lastClose - amount - reinvested)
	if since := yearBefore(last.Date); since != "" && invested > 0 {
		recent := 0.0
		for _, e := range result.Ledger {
			if e.Type == HoldDividend && e.Date > since {
				recent += e.Amount
			}
		}
		s.YieldOnCost = recent / invested * 100
	}
	sellAmount := float64(shares) * lastClose * (1 - cfg.Slippage)
	if shares > 0 {
		s.SellFee = fee(sellAmount, cfg, true)
	}
	s.LiquidationValue = round(cash + sellAmount - s.SellFee)
	result.Summary = s
	result.Years = holdYears(result.Curve, result.Ledger, invested, taxed)
	return result, nil
}

// joinNote 把税的说明接在事件说明后面。
func joinNote(note, extra string) string {
	if extra == "" {
		return note
	}
	return note + "；" + extra
}

func dividendNote(a Action, settled string) string {
	note := actionNote(a)
	if a.ExDate != settled {
		note += fmt.Sprintf("（除权日 %s 停牌，复牌日结算）", a.ExDate)
	}
	return note
}

// yearBefore 返回一年前的日期；日期无效时返回空字符串。
func yearBefore(date string) string {
	value, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return ""
	}
	return value.AddDate(-1, 0, 0).Format(time.DateOnly)
}

// holdYears 按自然年汇总：年初资产是上一年最后一个交易日的资产，第一年是投入金额。
func holdYears(curve []HoldPoint, ledger []HoldEvent, invested float64, taxed bool) []HoldYear {
	years := []HoldYear{}
	begin := invested
	for i, p := range curve {
		if i+1 < len(curve) && curve[i+1].Date[:4] == p.Date[:4] {
			continue
		}
		year := HoldYear{Year: p.Date[:4], BeginEquity: round(begin), EndEquity: p.Equity, EndShares: p.Shares, EndClose: p.Close}
		if begin > 0 {
			year.Return = (p.Equity/begin - 1) * 100
		}
		tax := 0.0
		for _, e := range ledger {
			if e.Date[:4] != year.Year {
				continue
			}
			switch e.Type {
			case HoldDividend:
				year.Dividends += e.Amount
			case HoldBonus, HoldSplit:
				year.BonusShares += e.Shares
			}
			if e.Tax != nil {
				tax += *e.Tax
			}
		}
		year.Dividends = round(year.Dividends)
		if taxed {
			tax = round(tax)
			year.Tax = &tax
		}
		years = append(years, year)
		begin = p.Equity
	}
	return years
}

// ReferencePoint 是等比复权对照的每日资产。
type ReferencePoint struct {
	Date   string  `json:"date"`
	Equity float64 `json:"equity"`
}

// referenceCurve 是从 begin（含）起买入持有的资产：投入 × 收盘价 ÷ 第一天收盘价，没有费用和取整。
func referenceCurve(prices []Point, begin string, invested float64) []Point {
	curve := []Point{}
	base := 0.0
	for _, p := range prices {
		if p.Date < begin || p.Equity <= 0 {
			continue
		}
		if base == 0 {
			base = p.Equity
		}
		curve = append(curve, Point{Date: p.Date, Equity: invested * p.Equity / base})
	}
	return curve
}

// HoldReference 用复权收盘价计算从 begin（含）起买入持有的表现，作为持有模拟的对照：
// 资产 = 投入 × 收盘价 ÷ 第一天收盘价，没有费用和取整。prices 的 Equity 是复权收盘价，按日期升序；begin 之后没有价格时返回 nil。
func HoldReference(prices []Point, begin string, invested float64) *Performance {
	curve := referenceCurve(prices, begin, invested)
	if len(curve) == 0 || invested <= 0 {
		return nil
	}
	p := performance(curve, invested, func(p Point) float64 { return p.Equity })
	p.FinalEquity = round(p.FinalEquity)
	return &p
}

// HoldReferenceCurve 是 HoldReference 的每日资产（保留两位小数），供图表叠加对照线；没有价格时返回 nil。
func HoldReferenceCurve(prices []Point, begin string, invested float64) []ReferencePoint {
	curve := referenceCurve(prices, begin, invested)
	if len(curve) == 0 || invested <= 0 {
		return nil
	}
	points := make([]ReferencePoint, len(curve))
	for i, p := range curve {
		points[i] = ReferencePoint{Date: p.Date, Equity: round(p.Equity)}
	}
	return points
}
