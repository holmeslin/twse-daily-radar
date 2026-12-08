// Package adjust computes total-return adjusted prices from raw bars and
// corporate actions, the project's own instead of a third party's.
package adjust

import (
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/shopspring/decimal"
)

// Forward returns each bar's close times the product, over every action up
// to and including that day, of previous close / reference price, where
// reference = (previous close − cash) / ratio. Only past events enter a day's
// value, so a rule can use it without looking ahead; ratios between two days
// are total returns with dividends reinvested. Halted bars without a close
// get zero. bs is one stock's bars in date order.
func Forward(bs []backtest.Bar, acts []backtest.Action) []decimal.Decimal {
	byDay := map[time.Time][]backtest.Action{}
	for _, a := range acts {
		byDay[a.ExDate] = append(byDay[a.ExDate], a)
	}
	f := decimal.NewFromInt(1)
	var prev decimal.Decimal
	out := make([]decimal.Decimal, len(bs))
	for i, b := range bs {
		for _, a := range byDay[b.Date] {
			if !prev.IsPositive() {
				continue // no close before the action: nothing to adjust yet
			}
			ref := prev.Sub(a.Cash)
			if a.Ratio.IsPositive() {
				ref = ref.Div(a.Ratio)
			}
			f = f.Mul(prev).Div(ref)
			prev = ref
		}
		if b.Close.IsPositive() {
			out[i] = b.Close.Mul(f)
			prev = b.Close
		}
	}
	return out
}
