package backtest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// ---- helpers -------------------------------------------------------------

func day(i int) time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i) }

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func days(n int) []time.Time {
	out := make([]time.Time, n)
	for i := range out {
		out[i] = day(i)
	}
	return out
}

// bar builds a normal bar with limits far away.
func bar(i int, code, open, close string) Bar {
	return Bar{Date: day(i), Code: code, Open: d(open), Close: d(close), LimitUp: d("99999"), LimitDown: d("0.01"), Volume: 1000}
}

// flat returns n normal bars for code at one price.
func flat(n int, code, price string) []Bar {
	var out []Bar
	for i := 0; i < n; i++ {
		out = append(out, bar(i, code, price, price))
	}
	return out
}

func set(bars []Bar, b Bar) []Bar {
	for i := range bars {
		if bars[i].Code == b.Code && bars[i].Date.Equal(b.Date) {
			bars[i] = b
			return bars
		}
	}
	return append(bars, b)
}

// scripted buys and exits on fixed signal days (signal at close, fill next open).
type scripted struct {
	buy, exit map[int][]string
}

func (s scripted) Entries(v *View) ([]string, error) { return s.buy[v.Today()], nil }

func (s scripted) Exit(v *View, p Position) (bool, error) {
	for _, c := range s.exit[v.Today()] {
		if c == p.Code {
			return true, nil
		}
	}
	return false, nil
}

func mustRun(t *testing.T, data Data, r Rule, c Config) Result {
	t.Helper()
	m, err := NewMarket(data)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(m, r, c)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func eq(t *testing.T, name string, got, want decimal.Decimal) {
	t.Helper()
	if !got.Equal(want) {
		t.Errorf("%s = %s, want %s", name, got, want)
	}
}

// ---- accounting ----------------------------------------------------------

// Signal at the close of day 0 fills at the open of day 1; exit signal at
// the close of day 2 fills at the open of day 3. All numbers by hand:
//
//	buy  9 lots @101 = 909,000; commission floor(1,295.325) = 1,295
//	sell 9 lots @110 = 990,000; commission floor(1,410.75) = 1,410; tax floor(2,970) = 2,970
//	cash 10,000,000 - 909,000 - 1,295 + 990,000 - 1,410 - 2,970 = 10,075,325
func TestFillsAtNextOpenWithFeesAndTax(t *testing.T) {
	bars := flat(5, "A", "100")
	bars = set(bars, bar(1, "A", "101", "105"))
	bars = set(bars, bar(3, "A", "110", "110"))
	res := mustRun(t, Data{Days: days(5), Bars: bars},
		scripted{buy: map[int][]string{0: {"A"}}, exit: map[int][]string{2: {"A"}}}, DefaultConfig())

	if len(res.Trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(res.Trades))
	}
	tr := res.Trades[0]
	if tr.Shares != 9000 || !tr.EntryDate.Equal(day(1)) || !tr.ExitDate.Equal(day(3)) {
		t.Errorf("trade = %+v", tr)
	}
	eq(t, "entry", tr.EntryPrice, d("101"))
	eq(t, "exit", tr.ExitPrice, d("110"))
	eq(t, "commission", tr.Commission, d("2705"))
	eq(t, "tax", tr.Tax, d("2970"))
	// Day 1 close marks 9,000 shares at 105: 10,000,000 - 910,295 + 945,000.
	eq(t, "equity day1", res.Equity[1], d("10034705"))
	eq(t, "equity end", res.Equity[4], d("10075325"))
}

func TestMinimumCommissionIsTwentyDollars(t *testing.T) {
	c := DefaultConfig()
	c.PositionBudget = d("15000")
	res := mustRun(t, Data{Days: days(4), Bars: flat(4, "A", "10")},
		scripted{buy: map[int][]string{0: {"A"}}, exit: map[int][]string{1: {"A"}}}, c)
	// 1 lot = 10,000: commission floor(14.25) = 14 -> 20 on each leg; tax 30 on the sell only.
	eq(t, "commission", res.Trades[0].Commission, d("40"))
	eq(t, "tax", res.Trades[0].Tax, d("30"))
}

func TestLotAboveBudgetIsSkippedAndRecorded(t *testing.T) {
	res := mustRun(t, Data{Days: days(3), Bars: flat(3, "A", "2000")},
		scripted{buy: map[int][]string{0: {"A"}}}, DefaultConfig())
	if len(res.Trades) != 0 || len(res.Open) != 0 {
		t.Fatalf("bought a lot costing 2,000,000 with a 1,000,000 budget")
	}
	if len(res.Unfilled) != 1 || res.Unfilled[0].Reason != ReasonNoFunds {
		t.Fatalf("unfilled = %+v, want one %q", res.Unfilled, ReasonNoFunds)
	}
}

func TestMaxPositionsTakesTopRankedSignals(t *testing.T) {
	c := DefaultConfig()
	c.MaxPositions = 2
	var bars []Bar
	for _, code := range []string{"A", "B", "C"} {
		bars = append(bars, flat(3, code, "10")...)
	}
	res := mustRun(t, Data{Days: days(3), Bars: bars}, scripted{buy: map[int][]string{0: {"C", "A", "B"}}}, c)
	if len(res.Open) != 2 || res.Open[0].Code != "A" || res.Open[1].Code != "C" {
		t.Fatalf("open = %+v, want C and A (sorted by code)", res.Open)
	}
}

// 上市首五日沒有漲跌幅限制，bar 以 0 表示，照常成交。
func TestZeroLimitsMeanNoLimit(t *testing.T) {
	bars := flat(3, "A", "10")
	b := bar(1, "A", "12", "12")
	b.LimitUp, b.LimitDown = decimal.Zero, decimal.Zero
	bars = set(bars, b)
	res := mustRun(t, Data{Days: days(3), Bars: bars}, scripted{buy: map[int][]string{0: {"A"}}}, DefaultConfig())
	if len(res.Open) != 1 || !res.Open[0].EntryDate.Equal(day(1)) {
		t.Fatalf("open = %+v, want bought on day 1", res.Open)
	}
}

// ---- fills that cannot happen --------------------------------------------

func TestLimitUpAtOpenDefersBuy(t *testing.T) {
	bars := flat(4, "A", "10")
	b := bar(1, "A", "11", "11")
	b.LimitUp = d("11")
	bars = set(bars, b)
	res := mustRun(t, Data{Days: days(4), Bars: bars}, scripted{buy: map[int][]string{0: {"A"}}}, DefaultConfig())
	if len(res.Open) != 1 || !res.Open[0].EntryDate.Equal(day(2)) {
		t.Fatalf("open = %+v, want bought on day 2", res.Open)
	}
	if len(res.Unfilled) != 1 || res.Unfilled[0].Reason != ReasonLimitUp {
		t.Fatalf("unfilled = %+v", res.Unfilled)
	}
}

func TestBuyExpiresAfterThreeFailedDays(t *testing.T) {
	bars := flat(6, "A", "10")
	for i := 1; i <= 3; i++ {
		b := bar(i, "A", "11", "11")
		b.LimitUp = d("11")
		bars = set(bars, b)
	}
	res := mustRun(t, Data{Days: days(6), Bars: bars}, scripted{buy: map[int][]string{0: {"A"}}}, DefaultConfig())
	if len(res.Open) != 0 {
		t.Fatalf("bought on day 4 after the order should have expired: %+v", res.Open)
	}
	last := res.Unfilled[len(res.Unfilled)-1]
	if len(res.Unfilled) != 3 || last.Reason != ReasonLimitUp || !last.Expired {
		t.Fatalf("unfilled = %+v, want 3 limit-up with the last expired", res.Unfilled)
	}
}

func TestLimitDownAtOpenDefersSell(t *testing.T) {
	bars := flat(5, "A", "10")
	b := bar(3, "A", "9", "9")
	b.LimitDown = d("9")
	bars = set(bars, b)
	res := mustRun(t, Data{Days: days(5), Bars: bars},
		scripted{buy: map[int][]string{0: {"A"}}, exit: map[int][]string{2: {"A"}}}, DefaultConfig())
	if len(res.Trades) != 1 || !res.Trades[0].ExitDate.Equal(day(4)) {
		t.Fatalf("trades = %+v, want sold on day 4", res.Trades)
	}
}

func TestHaltedHoldingIsMarkedAtLastTradeAndSoldWhenNormal(t *testing.T) {
	bars := flat(6, "A", "10")
	bars = set(bars, bar(2, "A", "12", "12"))
	for _, i := range []int{3, 4} {
		bars = set(bars, Bar{Date: day(i), Code: "A", Halted: true})
	}
	res := mustRun(t, Data{Days: days(6), Bars: bars},
		scripted{buy: map[int][]string{0: {"A"}}, exit: map[int][]string{3: {"A"}}}, DefaultConfig())
	// Halted on days 3-4: no trades, so equity stays marked at the day-2 close of 12.
	eq(t, "equity while halted", res.Equity[4], res.Equity[2])
	if len(res.Trades) != 1 || !res.Trades[0].ExitDate.Equal(day(5)) {
		t.Fatalf("exit = %s, want day 5 (first normal open)", res.Trades[0].ExitDate)
	}
}

func TestDelistedHoldingSettlesAtLastTradeAndIsFlagged(t *testing.T) {
	bars := flat(3, "A", "10")
	bars = set(bars, bar(2, "A", "8", "7"))
	bars = append(bars, flat(5, "B", "10")...) // keeps the calendar going
	res := mustRun(t, Data{Days: days(5), Bars: bars, Delisted: map[string]time.Time{"A": day(2)}},
		scripted{buy: map[int][]string{0: {"A"}}}, DefaultConfig())
	if len(res.Trades) != 1 {
		t.Fatalf("trades = %+v", res.Trades)
	}
	tr := res.Trades[0]
	if tr.Reason != ExitDelisted || !tr.ExitDate.Equal(day(3)) {
		t.Errorf("trade = %+v, want delisted on day 3", tr)
	}
	eq(t, "exit price", tr.ExitPrice, d("7"))
}

// ---- corporate actions on holdings ----------------------------------------

func TestCashDividendCreditsHolding(t *testing.T) {
	bars := flat(4, "A", "100")
	res := mustRun(t, Data{Days: days(4), Bars: bars, Actions: []Action{{Code: "A", ExDate: day(2), Cash: d("5")}}},
		scripted{buy: map[int][]string{0: {"A"}}}, DefaultConfig())
	p := res.Open[0]
	eq(t, "dividends", p.Dividends, decimal.NewFromInt(p.Shares).Mul(d("5")))
	// Equity does not jump on the ex-date: price unchanged here, so it rises by the dividend.
	eq(t, "equity change", res.Equity[2].Sub(res.Equity[1]), p.Dividends)
}

func TestSplitMultipliesShares(t *testing.T) {
	bars := flat(4, "A", "100")
	for i := 2; i < 4; i++ {
		bars = set(bars, bar(i, "A", "25", "25"))
	}
	res := mustRun(t, Data{Days: days(4), Bars: bars, Actions: []Action{{Code: "A", ExDate: day(2), Ratio: d("4")}}},
		scripted{buy: map[int][]string{0: {"A"}}}, DefaultConfig())
	if res.Open[0].Shares != 9000*4 {
		t.Fatalf("shares = %d, want 36000", res.Open[0].Shares)
	}
	eq(t, "equity across split", res.Equity[2], res.Equity[1])
}

// ---- data integrity and point-in-time ------------------------------------

func TestMissingBarIsAnError(t *testing.T) {
	bars := flat(3, "A", "10")
	bars = bars[:1]
	bars = append(bars, bar(2, "A", "10", "10")) // day 1 missing, no halt status
	if _, err := NewMarket(Data{Days: days(3), Bars: bars}); err == nil {
		t.Fatal("a listed stock with a missing bar must be rejected")
	}
}

// FinMind writes no-trade days as price 0. Such a bar must not reach the
// engine as tradable: a buy would divide by zero and a holding would be
// marked at 0.
func TestZeroPriceBarIsAnError(t *testing.T) {
	bars := flat(3, "A", "10")
	bars = set(bars, bar(1, "A", "0", "0"))
	if _, err := NewMarket(Data{Days: days(3), Bars: bars}); err == nil {
		t.Fatal("a non-halted bar with zero prices must be rejected")
	}
}

// MaxHold counts sessions held at the close: entered at the open of day 1,
// held on days 1, 2, 3, so the forced exit fills at the open of day 4.
func TestMaxHoldExitsAfterExactlyNSessions(t *testing.T) {
	c := DefaultConfig()
	c.MaxHold = 3
	res := mustRun(t, Data{Days: days(6), Bars: flat(6, "A", "10")}, scripted{buy: map[int][]string{0: {"A"}}}, c)
	if len(res.Trades) != 1 || !res.Trades[0].ExitDate.Equal(day(4)) || res.Trades[0].Reason != ExitMaxHold {
		t.Fatalf("trades = %+v, want one max-hold exit on day 4", res.Trades)
	}
}

type peeker struct{}

func (peeker) Entries(v *View) ([]string, error) {
	b, _ := v.Bar("A", v.Today()+1) // error swallowed on purpose
	if b.Open.GreaterThan(d("10")) {
		return []string{"A"}, nil
	}
	return nil, nil
}
func (peeker) Exit(*View, Position) (bool, error) { return false, nil }

func TestLookAheadFailsTheRunEvenIfTheRuleIgnoresTheError(t *testing.T) {
	m, err := NewMarket(Data{Days: days(3), Bars: flat(3, "A", "10")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(m, peeker{}, DefaultConfig()); !errors.Is(err, ErrLookAhead) {
		t.Fatalf("err = %v, want ErrLookAhead", err)
	}
}

// factWatcher records the revenue value it can see at each close.
type factWatcher struct{ seen map[int]string }

func (w factWatcher) Entries(v *View) ([]string, error) {
	if val, ok := v.Fact("A", "revenue"); ok {
		w.seen[v.Today()] = val.String()
	}
	return nil, nil
}
func (factWatcher) Exit(*View, Position) (bool, error) { return false, nil }

// Revenue for a month is published later (by the 10th of the next month).
// The rule must see the old value until the publication date.
func TestFactIsInvisibleBeforeItIsPublished(t *testing.T) {
	w := factWatcher{seen: map[int]string{}}
	mustRun(t, Data{Days: days(6), Bars: flat(6, "A", "10"), Facts: []Fact{
		{Code: "A", Name: "revenue", KnownAt: day(1), Value: d("100")},
		{Code: "A", Name: "revenue", KnownAt: day(4), Value: d("200")},
	}}, w, DefaultConfig())
	want := map[int]string{1: "100", 2: "100", 3: "100", 4: "200", 5: "200"}
	if !reflect.DeepEqual(w.seen, want) {
		t.Fatalf("seen = %v, want %v", w.seen, want)
	}
}
