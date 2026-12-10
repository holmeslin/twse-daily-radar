package daily

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/adjust"
	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/bars"
	"github.com/shopspring/decimal"
)

// Series 是一檔股票由 FinMind 歷史接上每日快照的逐日序列，各切片同長、依日期遞增。
// Partial 為 true 的日子是從隔天的表補回的缺日，只有收盤（High、Volume、Value 為零，融券缺漏）。
type Series struct {
	Code                  string
	Dates                 []time.Time
	Close, High, AdjClose []decimal.Decimal
	Volume, Value         []int64
	Short                 []int64
	ShortOK               []bool // 該日融券餘額有值
	Partial               []bool // 該日是 Partial 補回的缺日
	Events                []Event
	// Untrusted 是還原價不可信的日子：預告表當天有這一檔事件的 Partial 日，
	// 以及缺日之後第一個有成交、而且缺日前最後一筆（不含）到當天之間預告表有這一檔事件，
	// 或這一檔有任何一天不在日成交表上（減資、分割常伴隨暫停交易）的日子。
	Untrusted []time.Time
	Gaps      []time.Time // 這一檔的缺日（交給 Splice 的 gaps，已排序）
	// VolumeChecked 是歷史與快照都有、比過成交股數的日子；VolumeMismatch 是其中成交股數不同的日子。
	VolumeChecked, VolumeMismatch []time.Time
}

func (s *Series) add(d time.Time, close, high decimal.Decimal, vol, val, short int64, shortOK, partial bool) {
	s.Partial = append(s.Partial, partial)
	s.Dates = append(s.Dates, d)
	s.Close = append(s.Close, close)
	s.High = append(s.High, high)
	s.Volume = append(s.Volume, vol)
	s.Value = append(s.Value, val)
	s.Short = append(s.Short, short)
	s.ShortOK = append(s.ShortOK, shortOK)
}

// Splice 把 FinMind 歷史（取到最後一天）接上之後的每日快照。
// 兩邊都有的日子，收盤必須相同，否則回傳錯誤；其他欄位以快照為準（Partial 的日子只比收盤）。
// 成交股數不同不算錯誤，記在 VolumeMismatch，由呼叫端依全市場比例判斷是不是單位改變。
// 前向段的公司行動由 Detect 偵測：有漲跌停表時，前收與參考價都取表上的值；
// 沒有時前收取序列上一筆正的收盤、參考價用收盤 − 漲跌。表上沒有前一日價格、前一個時段也沒有成交時不偵測。
//
// gaps 是缺日（Collect 的 gaps），必須另外包含 FinMind 最後一天與第一個快照日之間的交易日。
// 缺日沒有收盤可比，參考價與前收的差距跨了一個以上的交易時段，不能當成公司行動。
// 缺日期間的公司行動只能靠除權息預告表（noticed）得知，沒有列在表上的就當作沒有：
//   - 缺日（或沒有這一檔的 Partial）之後第一個有成交的日子不偵測；缺日前序列最後一筆（不含）
//     到當天（含）之間，預告表有任何一天有這一檔，或這一檔有任何一天不在表上時，列入 Untrusted。
//   - 缺日只有 Partial 補回的收盤時不偵測（當天的公司行動看不到），預告表當天有這一檔時列入 Untrusted；
//     之後第一個有成交的日子照常偵測。
func Splice(code string, hist []bars.Price, histActs []backtest.Action, histShort map[time.Time]int64, days []Day, gaps []time.Time, noticed func(code string, d time.Time) bool) (Series, error) {
	s := Series{Code: code}
	idx := make(map[time.Time]int, len(hist))
	var prev decimal.Decimal
	for _, p := range hist {
		short, ok := histShort[p.Date]
		idx[p.Date] = len(s.Dates)
		s.add(p.Date, p.Close, p.High, p.Volume, p.Value, short, ok, false)
		if p.Close.IsPositive() {
			prev = p.Close
		}
	}
	var last time.Time
	if len(hist) > 0 {
		last = hist[len(hist)-1].Date
	}
	acts := append([]backtest.Action(nil), histActs...)
	gaps = slices.SortedFunc(slices.Values(gaps), time.Time.Compare)
	s.Gaps = gaps
	// gapIn 回報 (from, to) 之間是否有缺日。
	gapIn := func(from, to time.Time) bool {
		i, found := slices.BinarySearchFunc(gaps, from, time.Time.Compare)
		if found {
			i++
		}
		return i < len(gaps) && gaps[i].Before(to)
	}
	// missed：上一個有成交的日子之後有沒有收盤的缺日，留到這一檔下一個收盤為正的日子才用掉，
	// 中間暫停交易的日子不清除；since 是 missed 成立時序列的最後一筆，預告表從它的隔天查起。
	missed := false
	var since time.Time
	setMissed := func() {
		if missed {
			return
		}
		missed = true
		switch {
		case len(s.Dates) > 0:
			since = s.Dates[len(s.Dates)-1]
		case len(gaps) > 0:
			since = gaps[0].AddDate(0, 0, -1) // 序列還沒有任何一筆：從最早的缺日查起
		}
	}
	// noticedSince 回報 since（不含）到 d（含）之間預告表有沒有這一檔。
	noticedSince := func(d time.Time) bool {
		for x := since.AddDate(0, 0, 1); !since.IsZero() && x.Before(d); x = x.AddDate(0, 0, 1) {
			if noticed(code, x) {
				return true
			}
		}
		return noticed(code, d)
	}
	// absent：序列最後一筆之後這一檔有沒有哪天不在表上；序列還沒有任何一筆時（新上市）不算。
	absent := false
	// traded：這一檔上一個交易時段有沒有正的收盤（暫停交易、沒有成交都算沒有）。
	traded := len(s.Close) > 0 && s.Close[len(s.Close)-1].IsPositive()
	prevDate := last
	for _, d := range days {
		r, ok := d.Rows[code]
		if !d.Date.After(last) {
			if i, in := idx[d.Date]; ok && in {
				if !r.Close.Equal(s.Close[i]) {
					return Series{}, fmt.Errorf("%s %s: 歷史與每日快照的 Close 不同", code, d.Date.Format(time.DateOnly))
				}
				// 重疊日以快照為準：FinMind 當天擷取的資料可能還不是定版。Partial 只有收盤，不覆寫。
				if !d.Partial {
					s.VolumeChecked = append(s.VolumeChecked, d.Date)
					if r.Volume != s.Volume[i] {
						s.VolumeMismatch = append(s.VolumeMismatch, d.Date)
					}
					s.High[i], s.Volume[i], s.Value[i] = r.High, r.Volume, r.Value
					if short, ok := d.Short[code]; ok {
						s.Short[i], s.ShortOK[i] = short, true
					}
				}
			}
			// FinMind 沒有而快照有的歷史日刻意捨棄：歷史段以 FinMind 為準。
			continue
		}
		if gapIn(prevDate, d.Date) {
			setMissed()
		}
		prevDate = d.Date
		if !ok {
			if d.Partial {
				setMissed() // 補回的缺日沒有這一檔的收盤
			}
			traded = false
			absent = absent || len(s.Dates) > 0
			continue // 當天沒有這一檔（暫停交易等），不是缺日，前收沿用上一筆
		}
		short, shortOK := d.Short[code]
		switch {
		case d.Partial:
			// Partial 沒有漲跌與參考價，不偵測；當天的公司行動看不到，預告表有這一檔時列入 Untrusted
			if noticed(code, d.Date) {
				s.Untrusted = append(s.Untrusted, d.Date)
			}
		case missed && !r.Close.IsPositive():
			// 沒有成交，不偵測，旗標留給下一個有成交的日子
		case missed:
			// 前收跨了缺日，不偵測
			if absent || noticedSince(d.Date) {
				s.Untrusted = append(s.Untrusted, d.Date)
			}
			missed = false
		default:
			// 漲跌停表有前一日價格時用交易所自己的值：前一個時段沒有成交時，它不是序列上一筆收盤。
			// 表上沒有前一日價格（前一個時段沒有成交時就是空的）、前一個時段也沒有成交時，前收不可靠，不偵測。
			ref, pc, detect := r.Close.Sub(r.Change), prev, traded
			if l, in := d.Limits[code]; in && l.Ref.IsPositive() {
				ref = l.Ref
				if l.PrevClose.IsPositive() {
					pc, detect = l.PrevClose, true
				}
			}
			if e, hit := Detect(code, d.Date, pc, ref, noticed(code, d.Date)); detect && hit {
				s.Events = append(s.Events, e)
				acts = append(acts, e.Action)
			}
		}
		s.add(d.Date, r.Close, r.High, r.Volume, r.Value, short, shortOK, d.Partial)
		if r.Close.IsPositive() {
			prev = r.Close
		}
		traded = r.Close.IsPositive()
		if !missed { // 缺日旗標還在（缺日後沒有成交）時，暫停紀錄要留給下一個有成交的日子
			absent = false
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
	// json 的錯誤訊息會帶出欄位值，只回固定訊息。
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, errors.New("TaiwanStockMarginPurchaseShortSale: 回應不是預期的 JSON（date、ShortSaleTodayBalance）")
	}
	out := make(map[time.Time]int64, len(r.Data))
	for _, x := range r.Data {
		d, err := time.Parse(time.DateOnly, x.Date)
		if err != nil {
			return nil, fmt.Errorf("date: 不是 YYYY-MM-DD")
		}
		out[d] = x.Today
	}
	return out, nil
}
