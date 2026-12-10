package radar

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
)

// 測試資料一律手寫，代號與數值皆為虛構。

// mkShort 回傳 n 根逐日（含週末）的日 K、最後一根是 last：每天成交 vol 股、融券都有值，
// 餘額 t5 當天是 b5、最後一天是 bt，其餘日子是 0。
func mkShort(n int, last, t5 time.Time, vol, b5, bt int64) daily.Series {
	var s daily.Series
	for i := range n {
		d := last.AddDate(0, 0, i-(n-1))
		short := int64(0)
		switch {
		case d.Equal(last):
			short = bt
		case d.Equal(t5):
			short = b5
		}
		s.Dates = append(s.Dates, d)
		s.Volume = append(s.Volume, vol)
		s.Short = append(s.Short, short)
		s.ShortOK = append(s.ShortOK, true)
		s.Partial = append(s.Partial, false)
	}
	return s
}

// without 挖掉 d 那一根日 K。
func without(s daily.Series, d time.Time) daily.Series {
	i, _ := slices.BinarySearchFunc(s.Dates, d, time.Time.Compare)
	s.Dates, s.Volume, s.Short = slices.Delete(slices.Clone(s.Dates), i, i+1), slices.Delete(slices.Clone(s.Volume), i, i+1), slices.Delete(slices.Clone(s.Short), i, i+1)
	s.ShortOK, s.Partial = slices.Delete(slices.Clone(s.ShortOK), i, i+1), slices.Delete(slices.Clone(s.Partial), i, i+1)
	return s
}

func TestSS5(t *testing.T) {
	last := ymd("2026-12-21")
	t5 := last.AddDate(0, 0, -5)
	all := func(time.Time) bool { return true }
	base := func() daily.Series { return mkShort(250, last, t5, 1000, 100, 300) }

	if v, ok := SS5(base(), t5, last, all); !ok || !v.Equal(dec("0.2")) {
		t.Errorf("SS5 = %v %v，要 0.2 true", v, ok)
	}

	noShort5 := base()
	noShort5.ShortOK[slices.Index(noShort5.Dates, t5)] = false
	if _, ok := SS5(noShort5, t5, last, all); ok {
		t.Error("t−5 融券缺、t 有：不該算得出來")
	}
	noShortT := base()
	noShortT.ShortOK[len(noShortT.Dates)-1] = false
	if _, ok := SS5(noShortT, t5, last, all); ok {
		t.Error("t 融券缺、t−5 有：不該算得出來")
	}
	if _, ok := SS5(without(base(), t5), t5, last, all); ok {
		t.Error("t−5 是缺日：不該算得出來")
	}
	partialT := base()
	partialT.Partial[len(partialT.Dates)-1] = true
	if _, ok := SS5(partialT, t5, last, all); ok {
		t.Error("t 是 Partial 日：不該算得出來")
	}

	// 250 日窗的 95% 容忍：有效 238 天可以，237 天不行。
	thin := func(partial int) daily.Series {
		s := base()
		for i := range partial {
			s.Partial[i] = true
			s.Volume[i] = 1_000_000 // Partial 日的量不入平均
		}
		return s
	}
	if v, ok := SS5(thin(12), t5, last, all); !ok || !v.Equal(dec("0.2")) {
		t.Errorf("有效 238 天：SS5 = %v %v，要 0.2 true", v, ok)
	}
	if _, ok := SS5(thin(13), t5, last, all); ok {
		t.Error("有效 237 天：不該算得出來")
	}
	if _, ok := SS5(mkShort(250, last, t5, 0, 100, 300), t5, last, all); ok {
		t.Error("平均成交股數是 0：不該算得出來")
	}

	// 兩天的表都在、這一檔都不在表上：不能融券，SS5 是 0。
	off := base()
	off.ShortOK[slices.Index(off.Dates, t5)], off.ShortOK[len(off.Dates)-1] = false, false
	if v, ok := SS5(off, t5, last, all); !ok || !v.IsZero() {
		t.Errorf("兩端都不在表上：SS5 = %v %v，要 0 true", v, ok)
	}
	offThin := mkShort(250, last, t5, 0, 0, 0)
	offThin.ShortOK[slices.Index(offThin.Dates, t5)], offThin.ShortOK[len(offThin.Dates)-1] = false, false
	if _, ok := SS5(offThin, t5, last, all); ok {
		t.Error("不能融券但平均成交股數是 0：不該算得出來")
	}
	if _, ok := SS5(off, t5, last, func(d time.Time) bool { return !d.Equal(t5) }); ok {
		t.Error("t−5 整張表不存在：不該算得出來")
	}
	if _, ok := SS5(base(), t5, last, func(d time.Time) bool { return !d.Equal(last) }); ok {
		t.Error("t 整張表不存在：不該算得出來")
	}
}

func TestCrowded(t *testing.T) {
	last := ymd("2026-12-21") // 週一，往前 5 個交易日是 12-14
	t5 := ymd("2026-12-14")
	// mk 建 n 檔 9001～，第 i 檔（從 1 起）的 SS5 是 f(i)÷100，另有 short 檔太短算不出來。
	mk := func(n int, f func(i int) int64, short int) (daily.Market, []string) {
		m := daily.Market{LastDay: last, FirstSnapshot: t5, Series: map[string]daily.Series{}}
		var codes []string
		for i := 1; i <= n+short; i++ {
			code := fmt.Sprintf("90%02d", i)
			codes = append(codes, code)
			if i > n {
				m.Series[code] = mkShort(10, last, t5, 1000, 0, 0)
				continue
			}
			m.Series[code] = mkShort(250, last, t5, 1000, 0, f(i)*10)
		}
		return m, append(codes, "9099") // 9099 不在 m.Series
	}
	keys := func(m map[string]bool) []string {
		return slices.Sorted(func(yield func(string) bool) {
			for k := range m {
				if !yield(k) {
					return
				}
			}
		})
	}

	m, codes := mk(10, func(i int) int64 { return int64(i) }, 1)
	crowded, computable := Crowded(m, codes)
	if got := keys(crowded); !slices.Equal(got, []string{"9009", "9010"}) {
		t.Errorf("crowded = %v，要最大的兩檔 9009 9010", got)
	}
	if len(computable) != 10 || computable["9011"] || computable["9099"] {
		t.Errorf("computable = %v，要 9001～9010", keys(computable))
	}

	m, codes = mk(6, func(i int) int64 { return int64(i) }, 0)
	if crowded, _ = Crowded(m, codes); !slices.Equal(keys(crowded), []string{"9005", "9006"}) {
		t.Errorf("6 檔可算：crowded = %v，要 ceil(1.2) = 2 檔 9005 9006", keys(crowded))
	}

	m, codes = mk(10, func(i int) int64 { return int64(max(0, i-8)) }, 0) // 8 檔是 0，9009 與 9010 為正
	if crowded, _ = Crowded(m, codes); !slices.Equal(keys(crowded), []string{"9009", "9010"}) {
		t.Errorf("8 檔 SS5 是 0：crowded = %v，要只有 SS5 > 0 的 9009 9010", keys(crowded))
	}
	m, codes = mk(10, func(i int) int64 { return int64(max(0, i-9)) }, 0) // 只有 9010 為正，門檻是 0
	if crowded, _ = Crowded(m, codes); !slices.Equal(keys(crowded), []string{"9010"}) {
		t.Errorf("9 檔 SS5 是 0：crowded = %v，要只有 9010", keys(crowded))
	}

	m, codes = mk(10, func(i int) int64 { return int64(i) }, 0)
	m.Series["9009"] = mkShort(250, last, t5, 1000, 0, 80) // 與 9008 同值，並列第 2、3 大
	if crowded, _ = Crowded(m, codes); !slices.Equal(keys(crowded), []string{"9008", "9009", "9010"}) {
		t.Errorf("第 2、3 大同值：crowded = %v，要三檔都算", keys(crowded))
	}

	// 不能融券的股票算得出 SS5（0）但不擁擠，也不算進 N：80 檔不能融券 + 10 檔可融券，擁擠是 ceil(0.2×10) = 2 檔。
	m, codes = mk(90, func(i int) int64 { return int64(i) }, 0)
	for i := 1; i <= 80; i++ {
		s := m.Series[fmt.Sprintf("90%02d", i)]
		s.ShortOK = make([]bool, len(s.Dates))
		m.Series[fmt.Sprintf("90%02d", i)] = s
	}
	crowded, computable = Crowded(m, codes)
	if got := keys(crowded); !slices.Equal(got, []string{"9089", "9090"}) {
		t.Errorf("80 檔不能融券：crowded = %v，要可融券中最大的兩檔 9089 9090", got)
	}
	if len(computable) != 90 || !computable["9001"] {
		t.Errorf("不能融券的股票要算得出來：computable %d 檔，要 90", len(computable))
	}
	// 全部都不能融券：算得出來，但沒有擁擠。
	for i := 81; i <= 90; i++ {
		s := m.Series[fmt.Sprintf("90%02d", i)]
		s.ShortOK = make([]bool, len(s.Dates))
		m.Series[fmt.Sprintf("90%02d", i)] = s
	}
	m.Series["9099"] = mkShort(250, last, t5, 1000, 0, 0) // 只用來讓兩端的融券表存在
	if crowded, computable = Crowded(m, codes[:90]); len(crowded) != 0 || len(computable) != 90 {
		t.Errorf("全部不能融券：crowded = %v computable %d 檔，要空與 90", keys(crowded), len(computable))
	}

	m, codes = mk(10, func(i int) int64 { return int64(i) }, 0)
	m.FirstSnapshot = t5.AddDate(0, 0, 1)
	if crowded, computable = Crowded(m, codes); len(crowded) != 0 || len(computable) != 0 {
		t.Errorf("t−5 早於 FirstSnapshot：crowded = %v computable = %v，要全空", keys(crowded), keys(computable))
	}

	m, codes = mk(10, func(i int) int64 { return int64(i) }, 0)
	for c, s := range m.Series {
		s.ShortOK[slices.Index(s.Dates, t5)] = false
		m.Series[c] = s
	}
	if crowded, computable = Crowded(m, codes); len(crowded) != 0 || len(computable) != 0 {
		t.Errorf("t−5 全市場都沒有融券表：computable = %v，要全空", keys(computable))
	}
}
