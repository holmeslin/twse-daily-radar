package daily

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/adjust"
	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/bars"
	"github.com/shopspring/decimal"
)

// Series 是一檔股票由 FinMind 歷史接上每日快照的逐日序列，各切片同長、依日期遞增。
// Partial 的缺日只有收盤與融券（High、Volume、Value 為零），要分辨缺日請看 Collect 的 gaps。
type Series struct {
	Code                  string
	Dates                 []time.Time
	Close, High, AdjClose []decimal.Decimal
	Volume, Value         []int64
	Short                 []int64
	ShortOK               []bool // 該日融券餘額有值
	Events                []Event
	Untrusted             []time.Time // 公司行動前一日收盤缺漏、還原價不可信的日子
}

func (s *Series) add(d time.Time, close, high decimal.Decimal, vol, val, short int64, shortOK bool) {
	s.Dates = append(s.Dates, d)
	s.Close = append(s.Close, close)
	s.High = append(s.High, high)
	s.Volume = append(s.Volume, vol)
	s.Value = append(s.Value, val)
	s.Short = append(s.Short, short)
	s.ShortOK = append(s.ShortOK, shortOK)
}

// Splice 把 FinMind 歷史（取到最後一天）接上之後的每日快照。
// 兩邊都有的日子，收盤與成交股數必須相同，否則回傳錯誤（Partial 的日子只比收盤）。
// 前向段的公司行動由 Detect 偵測：前一日收盤取序列上一筆正的收盤，參考價取漲跌停表，
// 沒有時用收盤 − 漲跌；前一個快照日是 Partial 而當天有公司行動時，該日列入 Untrusted。
func Splice(code string, hist []bars.Price, histActs []backtest.Action, histShort map[time.Time]int64, days []Day, noticed func(code string, d time.Time) bool) (Series, error) {
	s := Series{Code: code}
	idx := make(map[time.Time]int, len(hist))
	var prev decimal.Decimal
	for _, p := range hist {
		short, ok := histShort[p.Date]
		idx[p.Date] = len(s.Dates)
		s.add(p.Date, p.Close, p.High, p.Volume, p.Value, short, ok)
		if p.Close.IsPositive() {
			prev = p.Close
		}
	}
	var last time.Time
	if len(hist) > 0 {
		last = hist[len(hist)-1].Date
	}
	acts := append([]backtest.Action(nil), histActs...)
	prevPartial := false
	for _, d := range days {
		r, ok := d.Rows[code]
		if !d.Date.After(last) {
			if i, in := idx[d.Date]; ok && in {
				if !r.Close.Equal(s.Close[i]) {
					return Series{}, fmt.Errorf("%s %s: 歷史與每日快照的 Close 不同", code, d.Date.Format(time.DateOnly))
				}
				if !d.Partial && r.Volume != s.Volume[i] {
					return Series{}, fmt.Errorf("%s %s: 歷史與每日快照的 Volume 不同", code, d.Date.Format(time.DateOnly))
				}
			}
			continue
		}
		wasPartial := prevPartial
		prevPartial = d.Partial && ok
		if !ok {
			continue // 當天沒有這一檔（暫停交易等），不是缺日，前收沿用上一筆
		}
		short, shortOK := d.Short[code]
		if !d.Partial {
			ref := r.Close.Sub(r.Change)
			if l, in := d.Limits[code]; in && l.Ref.IsPositive() {
				ref = l.Ref
			}
			// Partial 沒有漲跌與參考價，不偵測。
			if e, hit := Detect(code, d.Date, prev, ref, noticed(code, d.Date)); hit {
				s.Events = append(s.Events, e)
				acts = append(acts, e.Action)
				if wasPartial {
					s.Untrusted = append(s.Untrusted, d.Date)
				}
			}
		}
		s.add(d.Date, r.Close, r.High, r.Volume, r.Value, short, shortOK)
		if r.Close.IsPositive() {
			prev = r.Close
		}
	}
	bs := make([]backtest.Bar, len(s.Dates))
	for i := range bs {
		bs[i] = backtest.Bar{Date: s.Dates[i], Code: code, Close: s.Close[i]}
	}
	s.AdjClose = adjust.Forward(bs, acts)
	return s, nil
}

// ParseFinMindShort 讀 FinMind TaiwanStockMarginPurchaseShortSale 回應的融券今日餘額。
func ParseFinMindShort(body []byte) (map[time.Time]int64, error) {
	var r struct {
		Data []struct {
			Date  string `json:"date"`
			Today int64  `json:"ShortSaleTodayBalance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("ShortSaleTodayBalance: %w", err)
	}
	out := make(map[time.Time]int64, len(r.Data))
	for _, x := range r.Data {
		d, err := time.Parse(time.DateOnly, x.Date)
		if err != nil {
			return nil, fmt.Errorf("date: %w", err)
		}
		out[d] = x.Today
	}
	return out, nil
}
