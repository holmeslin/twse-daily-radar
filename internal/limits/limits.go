// Package limits computes daily price limits for Taiwan common stocks
// (TWSE 營業細則 §62/§63, TPEx 業務規則 §55), from the limit base.
//
// The base is the 開盤競價基準 on normal days. On ex-rights, ex-dividend and
// capital-reduction days the exchange uses the unrounded computed base, and a
// cash capital increase can give different up and down bases (§67); callers
// pass those in. Where the exchange publishes the limits itself (TWT84U,
// FinMind's ex-rights and capital-reduction tables), prefer the published ones.
package limits

import (
	"time"

	"github.com/shopspring/decimal"
)

var (
	tenPctFrom   = time.Date(2015, 6, 1, 0, 0, 0, 0, time.UTC)
	fiveTickTill = time.Date(2027, 7, 5, 0, 0, 0, 0, time.UTC) // >=1000 band dropped from this day
)

// Tick returns the tick size for price p on day d. Bands are lower-inclusive.
// shortcut: only the table in force since 2005-03-01; the project's data
// starts in 2011, so earlier dates are not supported.
func Tick(p decimal.Decimal, d time.Time) decimal.Decimal {
	switch {
	case p.GreaterThanOrEqual(decimal.NewFromInt(1000)) && d.Before(fiveTickTill):
		return decimal.NewFromInt(5)
	case p.GreaterThanOrEqual(decimal.NewFromInt(500)):
		return decimal.NewFromInt(1)
	case p.GreaterThanOrEqual(decimal.NewFromInt(100)):
		return decimal.RequireFromString("0.5")
	case p.GreaterThanOrEqual(decimal.NewFromInt(50)):
		return decimal.RequireFromString("0.1")
	case p.GreaterThanOrEqual(decimal.NewFromInt(10)):
		return decimal.RequireFromString("0.05")
	}
	return decimal.RequireFromString("0.01")
}

// Compute returns the limit-up and limit-down prices for day d: base times
// (1 ± 7%) before 2015-06-01 and (1 ± 10%) from then on, rounded to the tick
// of the raw limit price, down for limit-up and up for limit-down.
// shortcut: the sub-tick clause (base under 0.10) is not implemented; no
// common stock in the data trades that low.
func Compute(d time.Time, upBase, downBase decimal.Decimal) (up, down decimal.Decimal) {
	pct := decimal.RequireFromString("0.07")
	if !d.Before(tenPctFrom) {
		pct = decimal.RequireFromString("0.10")
	}
	one := decimal.NewFromInt(1)
	rawUp := upBase.Mul(one.Add(pct))
	t := Tick(rawUp, d)
	up = rawUp.Div(t).Floor().Mul(t)

	rawDown := downBase.Mul(one.Sub(pct))
	t = Tick(rawDown, d)
	down = decimal.Max(rawDown.Div(t).Ceil().Mul(t), decimal.RequireFromString("0.01"))
	return up, down
}
