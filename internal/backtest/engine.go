// Package backtest is a daily, long-only, whole-lot backtest engine.
//
// Timing: a rule decides at the close of day t, seeing only data known by
// then (through View); orders fill at the open of day t+1. Money is decimal.
package backtest

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/shopspring/decimal"
)

// ErrLookAhead means a rule asked for data not yet known at the close.
var ErrLookAhead = errors.New("look-ahead: data not yet known at the close")

const lot = 1000 // shares per board lot

// Bar is one stock on one trading day. Limits come from the data, not from
// a formula here. A halted bar (停牌 or 處置) has no tradable prices.
type Bar struct {
	Date               time.Time
	Code               string
	Open, Close        decimal.Decimal
	LimitUp, LimitDown decimal.Decimal // both zero: no limit (first days after listing)
	Volume             int64
	Halted             bool
}

// Fact is a value published later than the period it describes, such as
// monthly revenue. It becomes visible at the close of KnownAt.
type Fact struct {
	Code, Name string
	KnownAt    time.Time
	Value      decimal.Decimal
}

// Action is a corporate action applied to holdings at the open of ExDate:
// Cash per share, and Ratio new shares per old share (zero means none).
type Action struct {
	Code   string
	ExDate time.Time
	Cash   decimal.Decimal
	Ratio  decimal.Decimal
}

// Data is everything a run may see. Delisted maps a code to its last
// trading day.
type Data struct {
	Days     []time.Time
	Bars     []Bar
	Delisted map[string]time.Time
	Facts    []Fact
	Actions  []Action
}

// Market is validated, indexed Data.
type Market struct {
	days    []time.Time
	bars    []map[string]Bar
	codes   [][]string
	lastDay map[string]int
	facts   map[[2]string][]Fact
	actions map[int][]Action
}

// NewMarket validates and indexes data. A listed stock with no bar on a
// trading day is an error: halted days must be supplied as Halted bars, so a
// gap always means broken data, never a silent no-trade.
func NewMarket(d Data) (*Market, error) {
	idx := make(map[int64]int, len(d.Days))
	for i, dt := range d.Days {
		if i > 0 && !dt.After(d.Days[i-1]) {
			return nil, fmt.Errorf("days not strictly ascending at %s", dt.Format(time.DateOnly))
		}
		idx[dt.Unix()] = i
	}
	dayOf := func(dt time.Time, what string) (int, error) {
		i, ok := idx[dt.Unix()]
		if !ok {
			return 0, fmt.Errorf("%s on %s: not a trading day", what, dt.Format(time.DateOnly))
		}
		return i, nil
	}

	m := &Market{
		days:    d.Days,
		bars:    make([]map[string]Bar, len(d.Days)),
		codes:   make([][]string, len(d.Days)),
		lastDay: map[string]int{},
		facts:   map[[2]string][]Fact{},
		actions: map[int][]Action{},
	}
	for i := range m.bars {
		m.bars[i] = map[string]Bar{}
	}
	first := map[string]int{}
	for _, b := range d.Bars {
		t, err := dayOf(b.Date, "bar "+b.Code)
		if err != nil {
			return nil, err
		}
		// A tradable bar needs real prices. Sources write listed-but-untraded
		// days as 0; by owner decision (2026-12-08) the parser turns those into
		// Halted bars, so they defer orders and count toward buy expiry.
		noLimit := b.LimitUp.IsZero() && b.LimitDown.IsZero()
		if !b.Halted && (!b.Open.IsPositive() || !b.Close.IsPositive() || !noLimit && (!b.LimitUp.IsPositive() || !b.LimitDown.IsPositive())) {
			return nil, fmt.Errorf("bar %s on %s: non-positive price on a tradable bar", b.Code, b.Date.Format(time.DateOnly))
		}
		if _, dup := m.bars[t][b.Code]; dup {
			return nil, fmt.Errorf("duplicate bar %s on %s", b.Code, b.Date.Format(time.DateOnly))
		}
		m.bars[t][b.Code] = b
		if f, ok := first[b.Code]; !ok || t < f {
			first[b.Code] = t
		}
	}
	for code, dt := range d.Delisted {
		t, err := dayOf(dt, "delisting "+code)
		if err != nil {
			return nil, err
		}
		m.lastDay[code] = t
	}
	for code, f := range first {
		end, delisted := m.lastDay[code]
		if !delisted {
			end = len(d.Days) - 1
		}
		for t := f; t < len(d.Days); t++ {
			_, ok := m.bars[t][code]
			if t <= end && !ok {
				return nil, fmt.Errorf("missing bar %s on %s", code, d.Days[t].Format(time.DateOnly))
			}
			if t > end && ok {
				return nil, fmt.Errorf("bar %s on %s after delisting", code, d.Days[t].Format(time.DateOnly))
			}
		}
	}
	for t := range m.bars {
		m.codes[t] = slices.Sorted(maps.Keys(m.bars[t]))
	}
	for _, f := range d.Facts {
		k := [2]string{f.Code, f.Name}
		m.facts[k] = append(m.facts[k], f)
	}
	for _, fs := range m.facts {
		slices.SortStableFunc(fs, func(a, b Fact) int { return a.KnownAt.Compare(b.KnownAt) })
	}
	for _, a := range d.Actions {
		t, err := dayOf(a.ExDate, "action "+a.Code)
		if err != nil {
			return nil, err
		}
		m.actions[t] = append(m.actions[t], a)
	}
	return m, nil
}

// View is the market as known at the close of one day. Any request for a
// later day is recorded, and Run fails even if the rule ignores the error.
type View struct {
	m   *Market
	t   int
	err error
}

func (v *View) Today() int      { return v.t }
func (v *View) Date() time.Time { return v.m.days[v.t] }

// Codes lists the stocks with a bar today, sorted.
func (v *View) Codes() []string { return slices.Clone(v.m.codes[v.t]) }

func (v *View) Bar(code string, day int) (Bar, error) {
	if day > v.t {
		v.err = fmt.Errorf("%w: bar %s for day %d requested at day %d", ErrLookAhead, code, day, v.t)
		return Bar{}, v.err
	}
	if day < 0 {
		return Bar{}, fmt.Errorf("bar %s: day %d before the first day", code, day)
	}
	b, ok := v.m.bars[day][code]
	if !ok {
		return Bar{}, fmt.Errorf("no bar %s on day %d", code, day)
	}
	return b, nil
}

// Fact returns the latest value published by today's close.
func (v *View) Fact(code, name string) (decimal.Decimal, bool) {
	fs := v.m.facts[[2]string{code, name}]
	now := v.Date()
	for i := len(fs) - 1; i >= 0; i-- {
		if !fs[i].KnownAt.After(now) {
			return fs[i].Value, true
		}
	}
	return decimal.Zero, false
}

// Rule decides at the close. Entries are ranked best first.
type Rule interface {
	Entries(v *View) ([]string, error)
	Exit(v *View, p Position) (bool, error)
}

// Position is an open holding. EntryPrice is per share as bought; after a
// split, Shares changes but EntryPrice does not.
type Position struct {
	Code       string
	Shares     int64
	EntryDate  time.Time
	EntryPrice decimal.Decimal
	Dividends  decimal.Decimal

	entryDay   int
	commission decimal.Decimal
	last       decimal.Decimal // last traded price, for marking and delisting
	exit       string          // pending exit reason; "" while held
}

// Reasons an order did not fill, and why a position was closed.
const (
	ReasonLimitUp    = "limit-up"
	ReasonLimitDown  = "limit-down"
	ReasonHalted     = "halted"
	ReasonNotTrading = "not-trading"
	ReasonNoFunds    = "insufficient-funds"

	ExitRule     = "rule"
	ExitMaxHold  = "max-hold"
	ExitDelisted = "delisted"
)

type Trade struct {
	Code                  string
	Shares                int64
	EntryDate, ExitDate   time.Time
	EntryPrice, ExitPrice decimal.Decimal
	Commission, Tax       decimal.Decimal // both legs
	Dividends             decimal.Decimal
	Reason                string
}

// Unfilled is an order that could not fill on Date. Expired marks the last
// failed attempt of a buy that was then dropped.
type Unfilled struct {
	Date    time.Time
	Code    string
	Side    string
	Reason  string
	Expired bool
}

type Result struct {
	Equity   []decimal.Decimal // at each close
	Trades   []Trade
	Open     []Position // still held at the end, sorted by code
	Unfilled []Unfilled
}

type Config struct {
	Capital        decimal.Decimal
	PositionBudget decimal.Decimal // fixed per position, not a share of equity (owner decision 2026-12-08)
	MaxPositions   int
	MaxHold        int // trading sessions held before a forced exit; 0 disables
	BuyRetryDays   int // a buy is dropped after this many failed opens

	CommissionRate, MinCommission, TaxRate decimal.Decimal
	// RoundFee rounds commission and tax to whole dollars. Floor, by owner
	// decision 2026-12-08; no official rounding rule was found.
	RoundFee func(decimal.Decimal) decimal.Decimal
	// DelistFees charges commission and tax when a delisted holding is
	// settled at its last traded price (owner decision 2026-12-08).
	DelistFees bool
}

// DefaultConfig is the agreed setup: NT$10M, 10 positions of NT$1M each,
// posted commission 0.1425% (minimum NT$20), securities tax 0.3% on sells.
func DefaultConfig() Config {
	return Config{
		Capital:        decimal.NewFromInt(10_000_000),
		PositionBudget: decimal.NewFromInt(1_000_000),
		MaxPositions:   10,
		BuyRetryDays:   3,
		CommissionRate: decimal.RequireFromString("0.001425"),
		MinCommission:  decimal.NewFromInt(20),
		TaxRate:        decimal.RequireFromString("0.003"),
		RoundFee:       decimal.Decimal.Floor,
		DelistFees:     true,
	}
}

func (c Config) commission(value decimal.Decimal) decimal.Decimal {
	return decimal.Max(c.RoundFee(value.Mul(c.CommissionRate)), c.MinCommission)
}

func (c Config) tax(value decimal.Decimal) decimal.Decimal {
	return c.RoundFee(value.Mul(c.TaxRate))
}

type order struct {
	code     string
	attempts int
}

// Run executes rule r over market m. It stops with an error if the rule
// errs or looked ahead.
func Run(m *Market, r Rule, c Config) (Result, error) {
	return run(m, r, c, 0, len(m.days)-1)
}

// RunWindow 只在 w 的交易日內進出場與計算淨值，規則仍看得到 w 之前的歷史（暖機用）。
// Equity 從 w 的第一天開始。
// shortcut: 窗末還在手上的部位不賣，留在 Open、以最後成交價計價；滾動驗證若要窗與窗接續持股再另做。
func RunWindow(m *Market, r Rule, c Config, w Window) (Result, error) {
	lo, _ := slices.BinarySearchFunc(m.days, w.From, time.Time.Compare)
	hi, found := slices.BinarySearchFunc(m.days, w.To, time.Time.Compare)
	if !found {
		hi--
	}
	if lo > hi {
		return Result{}, fmt.Errorf("window %s–%s holds no trading day", w.From.Format(time.DateOnly), w.To.Format(time.DateOnly))
	}
	return run(m, r, c, lo, hi)
}

func run(m *Market, r Rule, c Config, lo, hi int) (Result, error) {
	var res Result
	cash := c.Capital
	held := map[string]*Position{}
	var buys []order

	sell := func(p *Position, price decimal.Decimal, date time.Time, reason string, fees bool) {
		value := price.Mul(decimal.NewFromInt(p.Shares))
		comm, tax := decimal.Zero, decimal.Zero
		if fees {
			comm, tax = c.commission(value), c.tax(value)
		}
		cash = cash.Add(value).Sub(comm).Sub(tax)
		res.Trades = append(res.Trades, Trade{
			Code: p.Code, Shares: p.Shares, EntryDate: p.EntryDate, ExitDate: date,
			EntryPrice: p.EntryPrice, ExitPrice: price, Commission: p.commission.Add(comm), Tax: tax,
			Dividends: p.Dividends, Reason: reason,
		})
		delete(held, p.Code)
	}

	for t := lo; t <= hi; t++ {
		date := m.days[t]
		// Open: corporate actions, delistings, sells, then buys.
		for _, a := range m.actions[t] {
			p := held[a.Code]
			if p == nil {
				continue
			}
			div := a.Cash.Mul(decimal.NewFromInt(p.Shares))
			cash, p.Dividends = cash.Add(div), p.Dividends.Add(div)
			p.last = p.last.Sub(a.Cash)
			if !a.Ratio.IsZero() {
				p.Shares = decimal.NewFromInt(p.Shares).Mul(a.Ratio).Floor().IntPart() // fractional shares dropped
				p.last = p.last.Div(a.Ratio)
			}
		}
		for _, code := range slices.Sorted(maps.Keys(held)) {
			if last, ok := m.lastDay[code]; ok && t > last {
				sell(held[code], held[code].last, date, ExitDelisted, c.DelistFees)
			}
		}
		for _, code := range slices.Sorted(maps.Keys(held)) {
			p := held[code]
			if p.exit == "" {
				continue
			}
			b := m.bars[t][code]
			if why := blocked(b, false); why != "" {
				res.Unfilled = append(res.Unfilled, Unfilled{Date: date, Code: code, Side: "sell", Reason: why})
				continue
			}
			sell(p, b.Open, date, p.exit, true)
		}
		var keep []order
		for _, o := range buys {
			b, ok := m.bars[t][o.code]
			if !ok {
				res.Unfilled = append(res.Unfilled, Unfilled{Date: date, Code: o.code, Side: "buy", Reason: ReasonNotTrading})
				continue
			}
			if why := blocked(b, true); why != "" {
				o.attempts++
				expired := o.attempts >= c.BuyRetryDays
				res.Unfilled = append(res.Unfilled, Unfilled{Date: date, Code: o.code, Side: "buy", Reason: why, Expired: expired})
				if !expired {
					keep = append(keep, o)
				}
				continue
			}
			budget := decimal.Min(c.PositionBudget, cash)
			lotValue := b.Open.Mul(decimal.NewFromInt(lot))
			lots := budget.Div(lotValue).Floor().IntPart()
			for lots > 0 {
				v := lotValue.Mul(decimal.NewFromInt(lots))
				if v.Add(c.commission(v)).LessThanOrEqual(budget) {
					break
				}
				lots--
			}
			if lots == 0 {
				res.Unfilled = append(res.Unfilled, Unfilled{Date: date, Code: o.code, Side: "buy", Reason: ReasonNoFunds})
				continue
			}
			value := lotValue.Mul(decimal.NewFromInt(lots))
			comm := c.commission(value)
			cash = cash.Sub(value).Sub(comm)
			held[o.code] = &Position{
				Code: o.code, Shares: lots * lot, EntryDate: date, EntryPrice: b.Open,
				entryDay: t, commission: comm, last: b.Open,
			}
		}
		buys = keep

		// Close: mark to market at the last traded price.
		equity := cash
		for _, code := range slices.Sorted(maps.Keys(held)) {
			p := held[code]
			if b, ok := m.bars[t][code]; ok && !b.Halted {
				p.last = b.Close
			}
			equity = equity.Add(p.last.Mul(decimal.NewFromInt(p.Shares)))
		}
		res.Equity = append(res.Equity, equity)

		// Decide for tomorrow's open, seeing only what is known now.
		v := &View{m: m, t: t}
		for _, code := range slices.Sorted(maps.Keys(held)) {
			p := held[code]
			if p.exit != "" {
				continue
			}
			if c.MaxHold > 0 && t-p.entryDay+1 >= c.MaxHold {
				p.exit = ExitMaxHold
				continue
			}
			out, err := r.Exit(v, *p)
			if err != nil {
				return res, fmt.Errorf("%s exit %s: %w", date.Format(time.DateOnly), code, err)
			}
			if out {
				p.exit = ExitRule
			}
		}
		if free := c.MaxPositions - len(held) - len(buys); free > 0 {
			codes, err := r.Entries(v)
			if err != nil {
				return res, fmt.Errorf("%s entries: %w", date.Format(time.DateOnly), err)
			}
			pending := map[string]bool{}
			for _, o := range buys {
				pending[o.code] = true
			}
			for _, code := range codes {
				if free == 0 {
					break
				}
				if held[code] != nil || pending[code] {
					continue
				}
				buys, pending[code] = append(buys, order{code: code}), true
				free--
			}
		}
		if v.err != nil {
			return res, v.err
		}
	}
	for _, code := range slices.Sorted(maps.Keys(held)) {
		res.Open = append(res.Open, *held[code])
	}
	return res, nil
}

// blocked says why an order cannot fill at this open: not trading (zero
// bar), halted, or the open sits at the limit that stops this side.
func blocked(b Bar, buy bool) string {
	switch {
	case b.Code == "":
		return ReasonNotTrading
	case b.Halted:
		return ReasonHalted
	case buy && b.Open.Equal(b.LimitUp):
		return ReasonLimitUp
	case !buy && b.Open.Equal(b.LimitDown):
		return ReasonLimitDown
	}
	return ""
}
