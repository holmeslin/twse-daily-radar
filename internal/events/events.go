// Package events parses FinMind's corporate-event tables (one stock per
// response) into published limits, corporate actions and point-in-time
// facts for the backtest. Field names follow the FinMind documentation.
package events

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/limits"
	"github.com/shopspring/decimal"
)

// ExRight is one row of 除權除息結果表 (TaiwanStockDividendResult).
type ExRight struct {
	Date                                  time.Time
	Code, Kind                            string // Kind: 權、息、權息
	Before, Reference, Dividend, Up, Down decimal.Decimal
}

// Action is the adjustment implied by the published reference price, for
// ex-days the dividend policy table lacks: 息 pays the price drop in cash,
// 權 and 權息 become a share ratio that keeps the holding's value.
func (x ExRight) Action() backtest.Action {
	if x.Kind == "息" {
		return backtest.Action{Code: x.Code, ExDate: x.Date, Cash: x.Before.Sub(x.Reference)}
	}
	return backtest.Action{Code: x.Code, ExDate: x.Date, Ratio: x.Before.Div(x.Reference)}
}

// ParseDividendResult reads a TaiwanStockDividendResult response.
func ParseDividendResult(body []byte) ([]ExRight, error) {
	var r struct {
		Data []struct {
			Date      date            `json:"date"`
			Code      string          `json:"stock_id"`
			Before    decimal.Decimal `json:"before_price"`
			Dividend  decimal.Decimal `json:"stock_and_cache_dividend"`
			Kind      string          `json:"stock_or_cache_dividend"`
			Up        decimal.Decimal `json:"max_price"`
			Down      decimal.Decimal `json:"min_price"`
			Reference decimal.Decimal `json:"reference_price"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make([]ExRight, 0, len(r.Data))
	for _, x := range r.Data {
		out = append(out, ExRight{Date: x.Date.Time, Code: x.Code, Kind: x.Kind, Before: x.Before,
			Reference: x.Reference, Dividend: x.Dividend, Up: x.Up, Down: x.Down})
	}
	return out, nil
}

// Reduction is one row of 減資恢復買賣參考價格 (TaiwanStockCapitalReductionReferencePrice).
// Date is the day trading resumes.
type Reduction struct {
	Date                 time.Time
	Code, Reason         string
	LastClose, Reference decimal.Decimal
	Up, Down             decimal.Decimal
}

// Action models the reduction as a share-count change that keeps a holding's
// value at the reference price: Ratio = last close / reference.
// shortcut: a cash refund is folded into the ratio instead of paid as cash,
// so value matches but cash timing does not; split it out if the official
// reduction ratio and refund per share become available.
func (x Reduction) Action() backtest.Action {
	return backtest.Action{Code: x.Code, ExDate: x.Date, Ratio: x.LastClose.Div(x.Reference)}
}

// ParseCapitalReduction reads a TaiwanStockCapitalReductionReferencePrice response.
func ParseCapitalReduction(body []byte) ([]Reduction, error) {
	var r struct {
		Data []struct {
			Date      date            `json:"date"`
			Code      string          `json:"stock_id"`
			LastClose decimal.Decimal `json:"ClosingPriceonTheLastTradingDay"`
			Reference decimal.Decimal `json:"PostReductionReferencePrice"`
			Up        decimal.Decimal `json:"LimitUp"`
			Down      decimal.Decimal `json:"LimitDown"`
			Reason    string          `json:"ReasonforCapitalReduction"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make([]Reduction, 0, len(r.Data))
	for _, x := range r.Data {
		if !x.Reference.IsPositive() {
			return nil, fmt.Errorf("capital reduction %s on %s: reference %s", x.Code, x.Date.Format(time.DateOnly), x.Reference)
		}
		out = append(out, Reduction{Date: x.Date.Time, Code: x.Code, Reason: x.Reason, LastClose: x.LastClose,
			Reference: x.Reference, Up: x.Up, Down: x.Down})
	}
	return out, nil
}

// parValue converts a stock dividend in NT$ per share into new shares.
// shortcut: assumes the standard NT$10 par; no-par and other-par stocks
// (some KY and innovation-board issues) need their own par value.
var parValue = decimal.NewFromInt(10)

// Split is a par-value change, split or reverse split (TaiwanStockSplitPrice):
// trading resumes on Date with Ratio new shares per old share.
type Split struct {
	Date     time.Time
	Code     string
	Ratio    decimal.Decimal
	Up, Down decimal.Decimal
}

func (x Split) Action() backtest.Action {
	return backtest.Action{Code: x.Code, ExDate: x.Date, Ratio: x.Ratio}
}

// ParseSplit reads a TaiwanStockSplitPrice response. The reference price is
// rounded to a tick, so the ratio is the fraction p/q with the smallest q ≤ 10
// for which before ÷ (p/q) lies within one tick of the reference price
// (par 10 → 4 is 5/2, a 7-for-1 reverse split is 1/7); none is an error.
func ParseSplit(body []byte) ([]Split, error) {
	var r struct {
		Data []struct {
			Date   date            `json:"date"`
			Code   string          `json:"stock_id"`
			Before decimal.Decimal `json:"before_price"`
			After  decimal.Decimal `json:"after_price"`
			Up     decimal.Decimal `json:"max_price"`
			Down   decimal.Decimal `json:"min_price"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make([]Split, 0, len(r.Data))
	for _, x := range r.Data {
		day := x.Date.Format(time.DateOnly)
		if !x.Before.IsPositive() || !x.After.IsPositive() {
			return nil, fmt.Errorf("split %s %s: non-positive price", x.Code, day)
		}
		raw, tick := x.Before.Div(x.After), limits.Tick(x.After, x.Date.Time)
		var ratio decimal.Decimal
		for q := int64(1); q <= 10 && ratio.IsZero(); q++ {
			dq := decimal.NewFromInt(q)
			if p := raw.Mul(dq).Round(0); p.IsPositive() && within(x.Before, p.Div(dq), x.After, tick) {
				ratio = p.Div(dq)
			} else if p := x.After.Div(x.Before).Mul(dq).Round(0); p.IsPositive() && within(x.Before, dq.Div(p), x.After, tick) {
				ratio = dq.Div(p) // reverse split
			}
		}
		if ratio.IsZero() {
			return nil, fmt.Errorf("split %s %s: no small fraction matches %s ÷ %s within a tick", x.Code, day, x.Before, x.After)
		}
		out = append(out, Split{Date: x.Date.Time, Code: x.Code, Ratio: ratio, Up: x.Up, Down: x.Down})
	}
	return out, nil
}

// within reports whether before ÷ ratio rounds to after: they differ by at most one tick.
func within(before, ratio, after, tick decimal.Decimal) bool {
	return before.Div(ratio).Sub(after).Abs().LessThanOrEqual(tick)
}

// ParseDividend reads a TaiwanStockDividend (股利政策表) response into actions,
// one per ex date, sorted by date: cash per share on the 除息交易日 and the
// share multiplier 1 + stock dividend / par on the 除權交易日.
func ParseDividend(body []byte) ([]backtest.Action, error) {
	var r struct {
		Data []struct {
			Code          string          `json:"stock_id"`
			StockEarnings decimal.Decimal `json:"StockEarningsDistribution"`
			StockSurplus  decimal.Decimal `json:"StockStatutorySurplus"`
			StockExDate   string          `json:"StockExDividendTradingDate"`
			CashEarnings  decimal.Decimal `json:"CashEarningsDistribution"`
			CashSurplus   decimal.Decimal `json:"CashStatutorySurplus"`
			CashExDate    string          `json:"CashExDividendTradingDate"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	byDate := map[time.Time]*backtest.Action{}
	at := func(code, s string) (*backtest.Action, error) {
		day, err := time.Parse(time.DateOnly, s)
		if err != nil {
			return nil, fmt.Errorf("dividend %s: %w", code, err)
		}
		if byDate[day] == nil {
			byDate[day] = &backtest.Action{Code: code, ExDate: day}
		}
		return byDate[day], nil
	}
	for _, x := range r.Data {
		if cash := x.CashEarnings.Add(x.CashSurplus); cash.IsPositive() && x.CashExDate != "" {
			a, err := at(x.Code, x.CashExDate)
			if err != nil {
				return nil, err
			}
			a.Cash = a.Cash.Add(cash)
		}
		if stock := x.StockEarnings.Add(x.StockSurplus); stock.IsPositive() && x.StockExDate != "" {
			a, err := at(x.Code, x.StockExDate)
			if err != nil {
				return nil, err
			}
			if a.Ratio.IsZero() {
				a.Ratio = decimal.NewFromInt(1)
			}
			a.Ratio = a.Ratio.Add(stock.Div(parValue))
		}
	}
	out := make([]backtest.Action, 0, len(byDate))
	for _, a := range byDate {
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b backtest.Action) int { return a.ExDate.Compare(b.ExDate) })
	return out, nil
}

// NameRevenue is the fact name for monthly revenue (NT$).
const NameRevenue = "revenue"

// ParseRevenue reads a TaiwanStockMonthRevenue response into facts known at
// the first trading day after the legal deadline: the 10th of the next month,
// moved to the next trading day if it is not one. Months whose deadline lies
// beyond cal are left out.
// shortcut: trading days stand in for business days; FinMind keeps one value
// per month, so a later correction replaces the first filing (look-ahead,
// registered as a known deviation).
func ParseRevenue(body []byte, cal []time.Time) ([]backtest.Fact, error) {
	var r struct {
		Data []struct {
			Code    string          `json:"stock_id"`
			Revenue decimal.Decimal `json:"revenue"`
			Month   int             `json:"revenue_month"`
			Year    int             `json:"revenue_year"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	var out []backtest.Fact
	for _, x := range r.Data {
		deadline := time.Date(x.Year, time.Month(x.Month)+1, 10, 0, 0, 0, 0, time.UTC)
		i, _ := slices.BinarySearchFunc(cal, deadline, func(a, b time.Time) int { return a.Compare(b) })
		// cal[i] is the deadline or the next trading day after it; known one day later.
		if i+1 >= len(cal) {
			continue
		}
		out = append(out, backtest.Fact{Code: x.Code, Name: NameRevenue, KnownAt: cal[i+1], Value: x.Revenue})
	}
	return out, nil
}

// NextTradingDay returns day if it is in the sorted calendar, else the first
// trading day after it (an event scheduled on a typhoon closure takes effect
// at the next open); false when cal ends before day.
func NextTradingDay(cal []time.Time, day time.Time) (time.Time, bool) {
	i, _ := slices.BinarySearchFunc(cal, day, func(a, b time.Time) int { return a.Compare(b) })
	if i >= len(cal) {
		return time.Time{}, false
	}
	return cal[i], true
}

// date decodes FinMind's YYYY-MM-DD strings.
type date struct{ time.Time }

func (d *date) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t, err := time.Parse(time.DateOnly, s)
	d.Time = t
	return err
}
