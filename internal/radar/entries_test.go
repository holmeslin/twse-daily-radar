package radar

import (
	"slices"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，代號與數值皆為虛構。

var (
	entryLast = ymd("2026-12-21") // 週一，往前 5 個交易日是 12-14
	entryT5   = ymd("2026-12-14")
	entryUse  = ymd("2026-12-22")
)

// mkEntry 回傳 300 根逐日（含週末）的日 K、最後一根是 entryLast：未還原與還原收盤除最後一根是 price × near 外都是 price，
// 每天成交金額 value、成交股數 1000；融券餘額 entryT5 當天是 0、最後一天是 bt，兩天都有值。
func mkEntry(price, near string, value, bt int64) daily.Series {
	s := mkShort(300, entryLast, entryT5, 1000, 0, bt)
	for i := range s.Dates {
		c := dec(price)
		if i == len(s.Dates)-1 {
			c = c.Mul(dec(near))
		}
		s.Close, s.AdjClose = append(s.Close, c), append(s.AdjClose, c)
		s.Value = append(s.Value, value)
	}
	return s
}

// dropBars 把第 from 到 to（不含）根日 K 從每個欄位挖掉，日期放進 Gaps。
func dropBars(s daily.Series, from, to int) daily.Series {
	s.Gaps = slices.Clone(s.Dates[from:to])
	s.Dates, s.Close, s.AdjClose = slices.Delete(slices.Clone(s.Dates), from, to), slices.Delete(slices.Clone(s.Close), from, to), slices.Delete(slices.Clone(s.AdjClose), from, to)
	s.Volume, s.Value, s.Short = slices.Delete(slices.Clone(s.Volume), from, to), slices.Delete(slices.Clone(s.Value), from, to), slices.Delete(slices.Clone(s.Short), from, to)
	s.ShortOK, s.Partial = slices.Delete(slices.Clone(s.ShortOK), from, to), slices.Delete(slices.Clone(s.Partial), from, to)
	return s
}

// entryMarket 把 series 都列為 2020 年起上市，名稱是 "名" 加代號。
func entryMarket(series map[string]daily.Series) daily.Market {
	m := daily.Market{LastDay: entryLast, FirstSnapshot: entryT5, Series: series, Names: map[string]string{}}
	for code := range series {
		m.Periods = append(m.Periods, listing.Period{Code: code, From: ymd("2020-01-01")})
		m.Names[code] = "名" + code
	}
	return m
}

func entryCodes(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Code)
	}
	return out
}

func TestEntries(t *testing.T) {
	const big = 100_000_000
	last := len(mkEntry("100", "1", big, 0).Dates) - 1

	cheap := mkEntry("9", "1", big, 2000) // 過去有公司行動：未還原收盤 9、還原收盤 12；融券也擁擠
	for i := range cheap.AdjClose {
		cheap.AdjClose[i] = dec("12")
	}
	stale := mkEntry("100", "1", big, 0) // 最後一根是 12-18，不是 LastDay
	stale = dropBars(stale, last-2, last+1)
	noShort := mkEntry("100", "1", big, 0)
	noShort.ShortOK[last] = false // t 缺、t−5 有：SS5 算不出來

	young := dropBars(mkEntry("100", "1", big, 0), 0, 200) // 只剩 100 根日 K
	young.Gaps = nil
	m := entryMarket(map[string]daily.Series{
		"9001": mkEntry("100", "1", 300_000_000, 0),
		"9002": mkEntry("100", "1", 200_000_000, 0),
		"9003": mkEntry("100", "0.97", big, 0),
		"9004": mkEntry("100", "0.97", big, 0),
		"9005": mkEntry("100", "0.95", 50_000_000, 0), // 剛好是門檻，仍合格
		"9010": mkEntry("100", "1", 1_000_000, 0),     // 有出場事件又流動性不足
		"9011": stale,
		"9012": young,
		"9013": dropBars(mkEntry("100", "1", big, 0), 150, 170),
		"9014": mkEntry("100", "1", big, 0),
		"9016": cheap,
		"9017": mkEntry("1500", "1", big, 0),
		"9018": mkEntry("100", "1", big, 3000),
		"9019": noShort,
		"9020": mkEntry("100", "0.9", big, 0), // NEAR 不到門檻：不入選，也不算排除
		"0050": mkEntry("100", "1", big, 0),   // 不是普通股
	})
	untrusted := m.Series["9014"]
	untrusted.Untrusted = []time.Time{untrusted.Dates[200]}
	m.Series["9014"] = untrusted

	entries, ex, crowded, computable := Entries(m, entryUse, []Exit{{Code: "9010"}})

	if want := (Exclusions{Exit: 1, Missing: 1, Short: 1, Gappy: 1, Untrusted: 1, Illiquid: 1, Expensive: 1, Crowded: 1, NoShort: 1}); ex != want {
		t.Errorf("Exclusions = %+v，要每個原因各一檔 %+v", ex, want)
	}
	if got, want := entryCodes(entries), []string{"9001", "9002", "9003", "9004", "9005"}; !slices.Equal(got, want) {
		t.Errorf("進場 = %v，要 %v（NEAR 大到小，同 NEAR 依均成交金額，再依代號）", got, want)
	}
	for _, e := range entries {
		if e.Rule != "C3" || e.Name != "名"+e.Code {
			t.Errorf("%s：Rule = %q Name = %q", e.Code, e.Rule, e.Name)
		}
	}
	if e := entries[0]; !e.Near.Equal(dec("1")) || !e.AvgValue.Equal(decimal.NewFromInt(300_000_000)) {
		t.Errorf("9001：Near = %v AvgValue = %v", e.Near, e.AvgValue)
	}
	if got := slices.Sorted(func(yield func(string) bool) {
		for c := range crowded {
			if !yield(c) {
				return
			}
		}
	}); !slices.Equal(got, []string{"9016", "9018"}) {
		t.Errorf("crowded = %v，要擁擠的 9018 與流動性不足但融券擁擠的 9016", got)
	}
	if computable["9019"] || computable["0050"] || computable["9011"] || !computable["9001"] || !computable["9010"] || !computable["9016"] {
		t.Errorf("computable = %v：9019 端點缺、0050 不在範圍、9011 沒有 LastDay 的日 K 都不算；出場與流動性不足的照算", computable)
	}
}

func TestEntriesBoundaries(t *testing.T) {
	const big = 100_000_000
	thin := mkEntry("100", "1", big, 0) // 最近 20 天有 2 天 Partial：有效 18 天，不到 19 天
	thin.Partial[len(thin.Dates)-2], thin.Partial[len(thin.Dates)-3] = true, true
	partial := mkEntry("100", "1", big, 0)
	partial.Partial[len(partial.Dates)-1] = true
	noClose := mkEntry("100", "1", big, 5000) // 融券大增，但收盤是零：不在 C5 的橫斷面
	noClose.Close[len(noClose.Dates)-1], noClose.AdjClose[len(noClose.Dates)-1] = decimal.Zero, decimal.Zero

	m := entryMarket(map[string]daily.Series{
		"9031": mkEntry("100", "1", 50_000_000, 0), // 剛好 5000 萬
		"9032": mkEntry("100", "1", 49_999_999, 0),
		"9033": mkEntry("10", "1", big, 0), // 剛好 10 元
		"9034": mkEntry("9.99", "1", big, 0),
		"9035": mkEntry("1000", "1", big, 0), // 一張剛好 100 萬
		"9036": mkEntry("1000.01", "1", big, 0),
		"9037": thin,
		"9038": partial,
		"9039": noClose,
		"9040": mkEntry("100", "0.9", 1_000, 0), // NEAR 不到門檻，流動性也不足：算進流動性不足
	})
	entries, ex, crowded, computable := Entries(m, entryUse, nil)
	if len(crowded) != 0 || computable["9039"] {
		t.Errorf("crowded = %v、9039 可算 = %v：收盤為零的 9039 不在橫斷面", crowded, computable["9039"])
	}
	if got, want := entryCodes(entries), []string{"9033", "9035", "9031"}; !slices.Equal(got, want) {
		t.Errorf("進場 = %v，要 %v", got, want)
	}
	if want := (Exclusions{Missing: 2, Illiquid: 4, Expensive: 1}); ex != want {
		t.Errorf("Exclusions = %+v，要 %+v", ex, want)
	}
}

func TestEntriesNoShort(t *testing.T) {
	const big = 100_000_000
	m := entryMarket(map[string]daily.Series{
		"9001": mkEntry("100", "1", big, 0),
		"9002": mkEntry("100", "0.97", big, 0),
		"9003": mkEntry("100", "1", big, 0),   // 有出場事件
		"9004": mkEntry("100", "1", 1_000, 0), // 流動性不足
		"9005": mkEntry("1500", "1", big, 0),  // 一張超過 100 萬
	})
	for c, s := range m.Series {
		s.ShortOK = make([]bool, len(s.Dates)) // 整張融券表都沒串上
		m.Series[c] = s
	}
	entries, ex, crowded, computable := Entries(m, entryUse, []Exit{{Code: "9003"}})
	if len(entries) != 0 || len(crowded) != 0 || len(computable) != 0 {
		t.Errorf("進場 %v、crowded %v、computable %v：都該是空的", entryCodes(entries), crowded, computable)
	}
	if want := (Exclusions{Exit: 1, Illiquid: 1, Expensive: 1, NoShort: 2}); ex != want {
		t.Errorf("Exclusions = %+v，要 %+v（NoShort 是通過流動性與價格的 2 檔）", ex, want)
	}
}
