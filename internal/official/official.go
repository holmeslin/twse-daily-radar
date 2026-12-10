// Package official reconciles the project's own computations with the TWSE
// OpenAPI tables captured by the daily snapshot.
package official

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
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

// ExRights 把同一次快照的預告表與漲跌停表配對。TWT84U 沒有日期，只有每檔的
// LastTradingDay；表的交易日是其中最新一天之後的下一個交易日（跳過週末與休市日，
// 停牌股的日期會停在很久以前，所以取最大值）。
//
// 自算參考價 =（前一日收盤價 − 現金股利）÷（1 + 配股比例）。
// 現金增資認購不調整參考價：FinMind 2011–2026 年有認購的 714 個除權日，
// 沒有一筆公告參考價把認購算進去。認購欄位照樣輸出，哪天官方改做法會顯示為不吻合。
// shortcut: StockDividendRatio is read as new shares per share; confirm the
// unit on the first stock-dividend row the snapshots capture.
func ExRights(notice, limitsTable []byte, h calendar.Holidays) ([]ExRight, error) {
	var ns []struct {
		Date, Code, Exdividend                                                         string
		StockDividendRatio, SubscriptionRatio, SubscriptionPricePerShare, CashDividend string
	}
	var ls []struct{ Code, TodayOpeningRefPrice, PreviousDayPrice, LastTradingDay string }
	if err := json.Unmarshal(notice, &ns); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(limitsTable, &ls); err != nil {
		return nil, err
	}
	if len(ls) == 0 {
		return nil, fmt.Errorf("empty limits table")
	}
	var prev time.Time
	for _, x := range ls {
		d, err := roc(x.LastTradingDay)
		if err != nil {
			return nil, err
		}
		if d.After(prev) {
			prev = d
		}
	}
	today := h.Next(prev)
	byCode := map[string]int{}
	for i, x := range ls {
		byCode[x.Code] = i
	}

	var out []ExRight
	for _, x := range ns {
		d, err := roc(x.Date)
		if err != nil {
			return nil, err
		}
		if !d.Equal(today) {
			continue
		}
		i, ok := byCode[x.Code]
		if !ok {
			continue
		}
		l := ls[i]
		r := ExRight{Date: today, Code: x.Code, Kind: x.Exdividend}
		for _, f := range []struct {
			dst *decimal.Decimal
			s   string
		}{{&r.PrevClose, l.PreviousDayPrice}, {&r.Published, l.TodayOpeningRefPrice}, {&r.Cash, x.CashDividend},
			{&r.StockRatio, x.StockDividendRatio}, {&r.SubRatio, x.SubscriptionRatio}, {&r.SubPrice, x.SubscriptionPricePerShare}} {
			if *f.dst, err = num(f.s); err != nil {
				return nil, fmt.Errorf("%s: %w", x.Code, err)
			}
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

// num parses a TWSE numeric string; blank means zero.
func num(s string) (decimal.Decimal, error) {
	if s == "" {
		return decimal.Zero, nil
	}
	return decimal.NewFromString(s)
}

// roc parses an ROC date YYYMMDD.
func roc(s string) (time.Time, error) {
	if len(s) < 6 {
		return time.Time{}, fmt.Errorf("bad ROC date %q", s)
	}
	y, err := strconv.Atoi(s[:len(s)-4])
	if err != nil {
		return time.Time{}, fmt.Errorf("bad ROC date %q", s)
	}
	return time.Parse("20060102", strconv.Itoa(y+1911)+s[len(s)-4:])
}
