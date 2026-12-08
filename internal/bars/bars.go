// Package bars turns one stock's daily price rows into backtest bars: halted
// days, price limits from the right base, and the listing window. It also
// reports rows that disagree with themselves, so data gaps surface instead of
// silently skewing a backtest.
package bars

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/limits"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/shopspring/decimal"
)

// Price is one daily row, unadjusted. Spread is the change from the
// reference price as the source publishes it.
type Price struct {
	Date                           time.Time
	Code                           string
	Open, High, Low, Close, Spread decimal.Decimal
	Volume                         int64
}

// Limit is a day's published limit-up and limit-down price (ex-rights,
// ex-dividend and capital-reduction days), keyed by YYYY-MM-DD.
type Limit struct{ Up, Down decimal.Decimal }

// Issue kinds.
const (
	KindSpread  = "spread"  // close − spread differs from the previous close: a missing row, or an ex day absent from the published table
	KindOutside = "outside" // the day's high or low lies outside the computed limits
)

// Issue is a row that disagrees with the rows around it.
type Issue struct {
	Date       time.Time
	Code, Kind string
	Detail     string
}

// ParseFinMind reads a FinMind TaiwanStockPrice response. Prices are decoded
// straight from the JSON text into decimals, never through float64.
func ParseFinMind(body []byte) ([]Price, error) {
	var r struct {
		Data []struct {
			Date   string          `json:"date"`
			Code   string          `json:"stock_id"`
			Volume int64           `json:"Trading_Volume"`
			Open   decimal.Decimal `json:"open"`
			High   decimal.Decimal `json:"max"`
			Low    decimal.Decimal `json:"min"`
			Close  decimal.Decimal `json:"close"`
			Spread decimal.Decimal `json:"spread"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make([]Price, 0, len(r.Data))
	for _, x := range r.Data {
		dt, err := time.Parse(time.DateOnly, x.Date)
		if err != nil {
			return nil, err
		}
		out = append(out, Price{Date: dt, Code: x.Code, Open: x.Open, High: x.High, Low: x.Low, Close: x.Close, Spread: x.Spread, Volume: x.Volume})
	}
	return out, nil
}

// noLimitDays is the listing window without price limits (營業細則 §63).
const noLimitDays = 5

// Build converts one stock's rows, sorted by date, into bars for its listed
// period p. Rows outside it (emerging-market or TPEx trading, or trading
// after delisting) are dropped.
//
//   - A row without an open or a close is halted: no fill is possible at the
//     open. A close it does have still becomes the next day's base.
//   - The limit base is the last positive close; published limits win.
//   - The first noLimitDays rows of an IPO carry zero limits: no limit. A
//     transfer from TPEx (櫃轉市) has none; its base is the last TPEx close.
//     shortcut: counts rows, so a missing row shifts the window; the spread
//     check reports such gaps.
func Build(ps []Price, pub map[string]Limit, p listing.Period) ([]backtest.Bar, []Issue) {
	var (
		bars   []backtest.Bar
		issues []Issue
		base   decimal.Decimal
	)
	for _, x := range ps {
		if !p.To.IsZero() && !x.Date.Before(p.To) {
			break
		}
		if x.Date.Before(p.From) {
			if p.Transfer && x.Close.IsPositive() {
				base = x.Close
			}
			continue
		}
		b := backtest.Bar{Date: x.Date, Code: x.Code, Open: x.Open, Close: x.Close, Volume: x.Volume,
			Halted: !x.Open.IsPositive() || !x.Close.IsPositive()}
		lim, published := pub[x.Date.Format(time.DateOnly)]
		switch {
		case published:
			b.LimitUp, b.LimitDown = lim.Up, lim.Down
		case (p.Transfer || len(bars) >= noLimitDays) && base.IsPositive():
			b.LimitUp, b.LimitDown = limits.Compute(x.Date, base, base)
		}
		if x.Close.IsPositive() {
			if !published && base.IsPositive() && !x.Close.Sub(x.Spread).Equal(base) {
				issues = append(issues, Issue{x.Date, x.Code, KindSpread,
					fmt.Sprintf("close %s − spread %s ≠ previous close %s", x.Close, x.Spread, base)})
			}
			if b.LimitUp.IsPositive() && (x.High.GreaterThan(b.LimitUp) || x.Low.LessThan(b.LimitDown)) {
				issues = append(issues, Issue{x.Date, x.Code, KindOutside,
					fmt.Sprintf("high %s low %s outside %s–%s", x.High, x.Low, b.LimitDown, b.LimitUp)})
			}
			base = x.Close
		}
		bars = append(bars, b)
	}
	return bars, issues
}
