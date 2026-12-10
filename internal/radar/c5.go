package radar

import (
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/shopspring/decimal"
)

// volDays 是 SS5 分母（平均成交股數）的窗長。
const volDays = 250

// CrowdedPct 是 C5 排除的橫斷面比例（百分比）。
const CrowdedPct = 20

// SS5 回傳 (融券餘額_t − 融券餘額_t5) ÷ 截至 t 的 250 日平均成交股數，不四捨五入。
// t5 與 t 兩天都要有日 K（非 Partial）、250 日均量要符合 95% 容忍而且大於 0，且兩天的融券表都存在（tableAt）。
// 這一檔兩天都不在表上（不能融券）時是 0；只有一天在表上，算不出來。
func SS5(s daily.Series, t5, t time.Time, tableAt func(time.Time) bool) (decimal.Decimal, bool) {
	i, okT := slices.BinarySearchFunc(s.Dates, t, time.Time.Compare)
	j, ok5 := slices.BinarySearchFunc(s.Dates, t5, time.Time.Compare)
	if !okT || !ok5 || s.Partial[i] || s.Partial[j] || !tableAt(t) || !tableAt(t5) || s.ShortOK[i] != s.ShortOK[j] {
		return decimal.Zero, false
	}
	avg, ok := windowMean(s.Volume, s.Partial, i+1, volDays)
	if !ok || !avg.IsPositive() {
		return decimal.Zero, false
	}
	if !s.ShortOK[i] {
		return decimal.Zero, true
	}
	return decimal.NewFromInt(s.Short[i] - s.Short[j]).Div(avg), true
}

// Crowded 回傳 codes 裡 C5 融券擁擠的股票（crowded），以及算得出 SS5 的股票（computable）。
// t 是 m.LastDay，t5 是往前 5 個交易日；t5 早於 m.FirstSnapshot 時全部算不出來（FinMind 與快照的融券單位沒有比對過）。
// 可算而且可融券（兩端都在融券表上）的 N 檔中，門檻是 SS5 第 ceil(CrowdedPct% × N) 大的值；
// SS5 ≥ 門檻而且 > 0 的算擁擠（依值切，同值一起算）。不能融券的股票算得出來（SS5 為 0），但不算進 N。
func Crowded(m daily.Market, codes []string) (crowded, computable map[string]bool) {
	crowded, computable = map[string]bool{}, map[string]bool{}
	t, t5 := m.LastDay, m.LastDay
	for range 5 {
		t5 = m.Holidays.Prev(t5)
	}
	if t5.Before(m.FirstSnapshot) {
		return
	}
	// 融券表當天存在：全市場有任一檔在那天有融券餘額。
	hasTable := map[time.Time]bool{}
	for _, s := range m.Series {
		for _, d := range []time.Time{t5, t} {
			if i, ok := slices.BinarySearchFunc(s.Dates, d, time.Time.Compare); ok && s.ShortOK[i] {
				hasTable[d] = true
			}
		}
	}
	ss := map[string]decimal.Decimal{}
	for _, c := range codes {
		if s, in := m.Series[c]; in {
			if v, ok := SS5(s, t5, t, func(d time.Time) bool { return hasTable[d] }); ok {
				computable[c] = true
				if s.ShortOK[slices.IndexFunc(s.Dates, t.Equal)] {
					ss[c] = v
				}
			}
		}
	}
	if len(ss) == 0 {
		return
	}
	vals := slices.SortedFunc(func(yield func(decimal.Decimal) bool) {
		for _, v := range ss {
			if !yield(v) {
				return
			}
		}
	}, func(a, b decimal.Decimal) int { return b.Cmp(a) })
	threshold := vals[(len(vals)*CrowdedPct+99)/100-1]
	for c, v := range ss {
		if v.IsPositive() && v.GreaterThanOrEqual(threshold) {
			crowded[c] = true
		}
	}
	return
}
