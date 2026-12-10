// Package official reconciles the project's own computations with the TWSE
// OpenAPI tables captured by the daily snapshot.
package official

import (
	"cmp"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/holmeslin/twse-daily-radar/internal/limits"
	"github.com/shopspring/decimal"
)

// ExRight is one ex-rights or ex-dividend day: the opening reference price
// TWSE published (TWT84U) against one computed from the previous close and
// the notice (TWT48U_ALL).
type ExRight struct {
	Date                        time.Time
	Code, Kind                  string
	PrevClose, Cash, StockRatio decimal.Decimal
	SubRatio, SubPrice          decimal.Decimal
	Own, Published, Diff        decimal.Decimal
	Match                       bool // |Diff| below one tick
}

// ExRights 把同一次快照的預告表與漲跌停表配對。表的交易日由 ParseLimits 推定
// （最新的 LastTradingDay 之後的下一個交易日）。
//
// 自算參考價 =（前一日收盤價 − 現金股利）÷（1 + 配股比例）。
// 現金增資認購不調整參考價：FinMind 2011–2026 年有認購的 714 個除權日，
// 沒有一筆公告參考價把認購算進去。認購欄位照樣輸出，哪天官方改做法會顯示為不吻合。
// shortcut: StockDividendRatio is read as new shares per share; confirm the
// unit on the first stock-dividend row the snapshots capture.
func ExRights(notice, limitsTable []byte, h calendar.Holidays) ([]ExRight, error) {
	today, ls, err := ParseLimits(limitsTable, h)
	if err != nil {
		return nil, err
	}
	byCode := map[string]LimitRow{}
	for _, l := range ls {
		byCode[l.Code] = l
	}
	ns, err := decode(notice)
	if err != nil {
		return nil, err
	}

	var out []ExRight
	for i, x := range ns {
		c := newCols(x, i, "Code")
		d := c.date("Date")
		if c.err != nil {
			return nil, c.err
		}
		l, ok := byCode[c.code]
		if !d.Equal(today) || !ok {
			continue
		}
		r := ExRight{Date: today, Code: c.code, Kind: c.str("Exdividend"), PrevClose: l.PrevClose, Published: l.Ref,
			Cash: c.dec("CashDividend"), StockRatio: c.dec("StockDividendRatio"),
			SubRatio: c.dec("SubscriptionRatio"), SubPrice: c.dec("SubscriptionPricePerShare")}
		if c.err != nil {
			return nil, c.err
		}
		one := decimal.NewFromInt(1)
		r.Own = r.PrevClose.Sub(r.Cash).DivRound(one.Add(r.StockRatio), 4)
		r.Diff = r.Own.Sub(r.Published)
		r.Match = r.Diff.Abs().LessThan(limits.Tick(r.Published, today))
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b ExRight) int { return cmp.Compare(a.Code, b.Code) })
	return out, nil
}
