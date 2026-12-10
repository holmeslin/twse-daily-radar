package radar

import (
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
)

// 測試資料一律手寫，數值皆為虛構。

// bars 回傳 n 根連續日 K，第 i 根的還原收盤是 adj(i)，沒有缺日。
func bars(n int, adj func(i int) string) daily.Series {
	var s daily.Series
	for i := range n {
		c := dec(adj(i))
		s.Dates = append(s.Dates, ymd("2026-01-01").AddDate(0, 0, i))
		s.Close = append(s.Close, c)
		s.AdjClose = append(s.AdjClose, c)
		s.Partial = append(s.Partial, false)
	}
	return s
}

// flat 是除了 over 指定的幾根之外，每一根都是 v 的 adj。
func flat(v string, over map[int]string) func(int) string {
	return func(i int) string {
		if o, ok := over[i]; ok {
			return o
		}
		return v
	}
}

// drop 把指定的幾根日 K 挖掉，並把它們的日期放進 Gaps。
func drop(s daily.Series, idx ...int) daily.Series {
	out := daily.Series{Untrusted: s.Untrusted, Gaps: append([]time.Time(nil), s.Gaps...)}
	for i := range s.Dates {
		skip := false
		for _, d := range idx {
			skip = skip || d == i
		}
		if skip {
			out.Gaps = append(out.Gaps, s.Dates[i])
			continue
		}
		out.Dates = append(out.Dates, s.Dates[i])
		out.Close = append(out.Close, s.Close[i])
		out.AdjClose = append(out.AdjClose, s.AdjClose[i])
		out.Partial = append(out.Partial, s.Partial[i])
	}
	return out
}

func span(from, to int) []int {
	var r []int
	for i := from; i < to; i++ {
		r = append(r, i)
	}
	return r
}

func TestNearAt(t *testing.T) {
	top := func(n int) daily.Series { return bars(n, flat("90", map[int]string{n - 1: "100"})) }
	partial := bars(252, flat("90", map[int]string{0: "100"})) // 高點在窗的第一根：Partial 日重複計數會把它擠出窗
	partial.Partial[100] = true
	partial.Gaps = []time.Time{partial.Dates[100]}
	untrustedIn := top(252)
	untrustedIn.Untrusted = []time.Time{untrustedIn.Dates[100]}
	untrustedOut := top(253)
	untrustedOut.Untrusted = []time.Time{untrustedOut.Dates[0]}
	exDiv := top(252) // 未還原收盤在第 200 根從 100 跳到 80，AdjClose 連續
	for i := range exDiv.Close {
		exDiv.Close[i] = dec("100")
		if i >= 200 {
			exDiv.Close[i] = dec("80")
		}
	}
	oldGap := top(252)
	oldGap.Gaps = []time.Time{oldGap.Dates[0].AddDate(0, 0, -1)}
	// 窗內有缺日，窗就短一些：第 5 根的 200 在窗外，不能算進 H52。
	shifted := drop(bars(258, flat("100", map[int]string{5: "200", 257: "80"})), 100, 101, 102)

	tests := []struct {
		name string
		s    daily.Series
		near string
		why  string
	}{
		{"最後一根是最高點", top(252), "1", ""},
		{"歷史不足", top(251), "", "歷史不足"},
		{"缺 13 天", drop(top(252), span(10, 23)...), "", "52 週窗缺日過多"},
		{"缺 12 天", drop(top(252), span(10, 22)...), "1", ""},
		{"Partial 日只算一次", partial, "0.9", ""},
		{"不可信日在窗內", untrustedIn, "", "還原價不可信"},
		{"不可信日在窗外", untrustedOut, "1", ""},
		{"最高 100、最後 84", bars(252, flat("100", map[int]string{251: "84"})), "0.84", ""},
		{"除權息未還原收盤大跌", exDiv, "1", ""},
		{"最後一根沒有成交", bars(252, flat("100", map[int]string{251: "0"})), "", "沒有成交"},
		{"窗之前的缺日不算", oldGap, "1", ""},
		{"窗內缺日讓窗變短", shifted, "0.8", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			near, why := NearAt(tt.s, len(tt.s.Dates)-1)
			if why != tt.why {
				t.Fatalf("why = %q，應為 %q", why, tt.why)
			}
			if why == "" && !near.Equal(dec(tt.near)) {
				t.Errorf("near = %s，應為 %s", near, tt.near)
			}
		})
	}

	t.Run("邊界不因捨入跳過", func(t *testing.T) {
		near, why := NearAt(bars(252, flat("100", map[int]string{251: "84.995"})), 251)
		if why != "" || !near.Equal(dec("0.84995")) || !near.LessThan(C3Exit) {
			t.Errorf("near = %s why = %q，應為 0.84995 且小於 C3Exit", near, why)
		}
	})
	t.Run("門檻值", func(t *testing.T) {
		if !Theta.Equal(dec("0.95")) || !C3Exit.Equal(dec("0.85")) || !C3Near.Equal(dec("0.90")) {
			t.Errorf("Theta = %s、C3Exit = %s、C3Near = %s", Theta, C3Exit, C3Near)
		}
	})
}

func TestC3Of(t *testing.T) {
	tests := []struct {
		name string
		s    daily.Series
		near string
		why  string
		sig  int // 訊號日的索引，SignalOK 為 true 才看
		days int
		ok   bool
	}{
		{"最後 3 根在 theta 以上", bars(300, flat("90", map[int]string{200: "100", 297: "100", 298: "100", 299: "100"})), "1", "", 297, 2, true},
		{"最後一根在 theta 以下", bars(300, flat("90", map[int]string{200: "100"})), "0.9", "", 0, 0, false},
		{"連續段中間沒有成交", bars(300, flat("100", map[int]string{297: "0"})), "1", "", 298, 1, true},
		{"前一根歷史不足", bars(252, flat("100", nil)), "1", "", 0, 0, false},
		{"回看第 252 根才停", bars(600, flat("100", map[int]string{347: "90"})), "1", "", 348, 251, true},
		{"回看滿 252 根還沒停", bars(600, flat("100", map[int]string{300: "90"})), "1", "", 0, 0, false},
		{"算不出來", bars(100, flat("100", nil)), "", "歷史不足", 0, 0, false},
		{"沒有日 K", daily.Series{}, "", "歷史不足", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, why := C3Of(tt.s)
			if why != tt.why {
				t.Fatalf("why = %q，應為 %q", why, tt.why)
			}
			if why != "" {
				return
			}
			if !c.Near.Equal(dec(tt.near)) || c.SignalOK != tt.ok {
				t.Fatalf("Near = %s、SignalOK = %v，應為 %s、%v", c.Near, c.SignalOK, tt.near, tt.ok)
			}
			if tt.ok && (!c.Signal.Equal(tt.s.Dates[tt.sig]) || c.SignalDays != tt.days) {
				t.Errorf("Signal = %s、SignalDays = %d，應為 %s、%d", c.Signal.Format(time.DateOnly), c.SignalDays, tt.s.Dates[tt.sig].Format(time.DateOnly), tt.days)
			}
		})
	}
}
