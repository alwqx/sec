package backtest

import (
	"errors"
	"fmt"
	"math"
	"sort"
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
	Tax      string `json:"tax"`      // 红利税，目前只支持 none（税前）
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
	Date        string  `json:"date"`
	Type        string  `json:"type"`         // buy / dividend / bonus / split / reinvest
	Shares      int64   `json:"shares"`       // 股数变化
	SharesAfter int64   `json:"shares_after"` // 这笔之后的持股数
	Price       float64 `json:"price"`        // 成交价，分红、送转为 0
	Amount      float64 `json:"amount"`       // 买入、再投入是成交额，分红是入账金额
	Fee         float64 `json:"fee"`
	CashAfter   float64 `json:"cash_after"` // 这笔之后的现金
	Note        string  `json:"note"`
	Source      string  `json:"source"`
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
	Year        string  `json:"year"`
	BeginEquity float64 `json:"begin_equity"`
	EndEquity   float64 `json:"end_equity"`
	Return      float64 `json:"return"` // 单位 %
	Dividends   float64 `json:"dividends"`
	BonusShares int64   `json:"bonus_shares"` // 送转、拆合股带来的股数变化，不含再投入买入的股数
	EndShares   int64   `json:"end_shares"`
	EndClose    float64 `json:"end_close"`
}

// HoldSummary 是持有模拟的汇总。总收益 = Dividends + PriceGain − Fees。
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
}

// HoldResult 是一次持有模拟的结果。Reference 由调用方按等比前复权价格计算，引擎不填写。
type HoldResult struct {
	Order     Order        `json:"order"`
	Options   HoldOptions  `json:"options"`
	Summary   HoldSummary  `json:"summary"`
	Years     []HoldYear   `json:"years"`
	Ledger    []HoldEvent  `json:"ledger"`
	Curve     []HoldPoint  `json:"curve"`
	Reference *Performance `json:"reference"`
	Warnings  []string     `json:"warnings"`
}

// TaxNone 是税前口径。
const TaxNone = "none"

// ValidateHold 检查买入和参数，不需要行情，命令行可以在联网之前报错。
func ValidateHold(order Order, opts HoldOptions) error {
	fees := opts.Fees
	fees.Cash = DefaultConfig().Cash
	if err := fees.Validate(); err != nil {
		return err
	}
	if opts.Tax != "" && opts.Tax != TaxNone {
		return fmt.Errorf("红利税目前只支持 none（税前），不支持 %q", opts.Tax)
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

// actionNote 返回除权除息的文字，如 10 派 3.5 送 3 转 2。
func actionNote(a Action) string {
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
		text = strings.TrimSpace(text + fmt.Sprintf(" 1 股拆为 %s 股", trimFloat(a.Split)))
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
	if opts.Tax == "" {
		opts.Tax = TaxNone
	}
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
	result.Ledger = append(result.Ledger, HoldEvent{first.Date, HoldBuy, shares, shares, round(price*1000) / 1000, round(amount), buyFee, round(cash), note, ""})

	next := sort.Search(len(sorted), func(k int) bool { return sorted[k].ExDate > first.Date })
	fees, dividends, reinvested := buyFee, 0.0, 0.0
	pool, pending := 0.0, false // 等待再投入的分红现金
	lastClose := first.Close
	for i := start; i < len(bars); i++ {
		bar := bars[i]
		if i > start {
			// 同一天的现金分红都按除权前的股数计算，再依次送转、拆合股。
			base := shares
			for ; next < len(sorted) && sorted[next].ExDate <= bar.Date; next++ {
				a := sorted[next]
				if a.Cash > 0 && base > 0 {
					value := round(float64(base) * a.Cash)
					cash += value
					dividends += value
					pool += value
					pending = opts.Reinvest
					result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldDividend, 0, shares, 0, value, 0, round(cash), dividendNote(a, bar.Date), a.Source})
				}
				if ratio := a.Bonus + a.Transfer; ratio > 0 && shares > 0 {
					after := floorShares(float64(shares) * (1 + ratio))
					result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldBonus, after - shares, after, 0, 0, 0, round(cash), dividendNote(a, bar.Date), a.Source})
					shares = after
				}
				if a.Split > 0 && a.Split != 1 && shares > 0 {
					after := floorShares(float64(shares) * a.Split)
					result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldSplit, after - shares, after, 0, 0, 0, round(cash), dividendNote(a, bar.Date), a.Source})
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
				result.Ledger = append(result.Ledger, HoldEvent{bar.Date, HoldReinvest, n, shares, round(buyPrice*1000) / 1000, round(value), f, round(cash), "", ""})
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
	result.Years = holdYears(result.Curve, result.Ledger, invested)
	return result, nil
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
func holdYears(curve []HoldPoint, ledger []HoldEvent, invested float64) []HoldYear {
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
		}
		year.Dividends = round(year.Dividends)
		years = append(years, year)
		begin = p.Equity
	}
	return years
}

// HoldReference 用复权收盘价计算从 begin（含）起买入持有的表现，作为持有模拟的对照：
// 资产 = 投入 × 收盘价 ÷ 第一天收盘价，没有费用和取整。prices 的 Equity 是复权收盘价，按日期升序；begin 之后没有价格时返回 nil。
func HoldReference(prices []Point, begin string, invested float64) *Performance {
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
	if len(curve) == 0 || invested <= 0 {
		return nil
	}
	p := performance(curve, invested, func(p Point) float64 { return p.Equity })
	p.FinalEquity = round(p.FinalEquity)
	return &p
}
