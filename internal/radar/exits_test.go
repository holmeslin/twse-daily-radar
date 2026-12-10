package radar

import (
	"slices"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/holmeslin/twse-daily-radar/internal/official"
	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，代號與數值皆為虛構。

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// mkSeries 回傳 n 天、最後一天是 last 的序列（不設 Code，檢查程式用 Market 的代號 key）：每天成交金額都是 value，收盤除最後一天外都是 prev。
func mkSeries(n int, last time.Time, value int64, prev, close string) daily.Series {
	var s daily.Series
	for i := range n {
		c := prev
		if i == n-1 {
			c = close
		}
		s.Dates = append(s.Dates, last.AddDate(0, 0, i-(n-1)))
		s.Close = append(s.Close, dec(c))
		s.Value = append(s.Value, value)
		s.Partial = append(s.Partial, false)
	}
	return s
}

func TestExits(t *testing.T) {
	use, last := ymd("2026-12-22"), ymd("2026-12-21")
	m := daily.Market{
		LastDay: last,
		Series: map[string]daily.Series{
			"9001": mkSeries(20, last, 100, "50", "50"),
			"9002": mkSeries(20, last, 100, "50", "50"),
			"9003": mkSeries(20, last, 900, "50", "50"),
			"9004": mkSeries(20, last, 300, "50", "50"),
			"9005": mkSeries(20, last, 700, "100", "90"),
			"9006": mkSeries(5, last, 800, "100", "90"), // 天數不足，均額算不出來
			"9007": mkSeries(20, last, 100, "50", "50"),
			"9008": mkSeries(20, last, 100, "50", "50"),
			"9009": mkSeries(20, last, 100, "100", "95"),
			"9010": mkSeries(20, ymd("2026-12-18"), 100, "100", "90"),
			"9011": mkSeries(5, last, 800, "100", "90"), // LastLimits 的跌停價是零，改由前收算
			"0050": mkSeries(20, last, 100, "50", "50"),
		},
		Halts: []official.Halt{
			{Code: "9001", From: ymd("2026-12-22")},                           // 明天才開始也算
			{Code: "9008", From: ymd("2026-12-10"), Until: ymd("2026-12-22")}, // 當天恢復，不算
			{Code: "9007", From: ymd("2026-12-10")},                           // 已下市
		},
		Disposals: []official.Disposal{
			{Code: "9002", From: ymd("2026-12-01"), To: ymd("2026-12-18")}, // 已結束
			{Code: "9003", From: ymd("2026-12-15"), To: ymd("2026-12-22")},
			{Code: "9004", From: ymd("2026-12-15"), To: ymd("2026-12-30")},
			{Code: "9004", From: ymd("2026-12-20"), To: ymd("2026-12-30")}, // 同一檔兩筆，只算一次
		},
		Altered: []string{"9004", "0050"},
		LastLimits: map[string]official.LimitRow{
			"9005": {Code: "9005", Down: dec("90")},
			"9010": {Code: "9010", Down: dec("90")},
			"9011": {Code: "9011"},
		},
		Names: map[string]string{"9003": "虛構處置"},
	}
	from := ymd("2020-01-01")
	for code := range m.Series {
		p := listing.Period{Code: code, From: from}
		if code == "9007" {
			p.To = use
		}
		m.Periods = append(m.Periods, p)
	}

	got := Exits(m, use)
	type want struct {
		code  string
		kinds []ExitKind
	}
	wants := []want{
		{"9001", []ExitKind{Halt}},
		{"9003", []ExitKind{Disposal}},
		{"9004", []ExitKind{Disposal, Altered}}, // 同級依均額，9003 在前
		{"9005", []ExitKind{LimitDown}},
		{"9006", []ExitKind{LimitDown}}, // 沒有 LastLimits 列，由前收算出跌停價；均額算不出來排同級最後
		{"9011", []ExitKind{LimitDown}},
	}
	if len(got) != len(wants) {
		t.Fatalf("Exits 回傳 %d 檔，要 %d 檔：%+v", len(got), len(wants), got)
	}
	for i, w := range wants {
		if got[i].Code != w.code || !slices.Equal(got[i].Kinds, w.kinds) {
			t.Errorf("第 %d 檔是 %s %v，要 %s %v", i, got[i].Code, got[i].Kinds, w.code, w.kinds)
		}
	}
	if e := got[1]; e.Name != "虛構處置" || !e.AvgOK || !e.AvgValue.Equal(dec("900")) {
		t.Errorf("9003 的名稱或均額不對：%+v", e)
	}
	if e := got[4]; e.AvgOK {
		t.Errorf("9006 的均額不該算得出來：%+v", e)
	}
}

func TestAvgValue(t *testing.T) {
	last := ymd("2026-12-21")
	s := mkSeries(25, last, 100, "50", "50")
	s.Value[0] = 100_000 // 窗外
	if v, ok := AvgValue(s, 20); !ok || !v.Equal(dec("100")) {
		t.Errorf("AvgValue = %v %v，要 100 true（窗外的日子不算）", v, ok)
	}

	s.Partial[24], s.Value[24] = true, 1_000_000
	if v, ok := AvgValue(s, 20); !ok || !v.Equal(dec("100")) {
		t.Errorf("1 天 Partial：AvgValue = %v %v，要 100 true（19 ≥ 19，Partial 日不入平均）", v, ok)
	}

	s.Partial[23] = true
	if _, ok := AvgValue(s, 20); ok {
		t.Error("2 天 Partial：有效天數 18 < 19，不該算得出來")
	}

	if _, ok := AvgValue(daily.Series{}, 20); ok {
		t.Error("空序列不該算得出來")
	}
}

func TestCommon(t *testing.T) {
	for code, want := range map[string]bool{"9001": true, "2330": true, "0050": false, "9101": false, "910322": false, "900": false} {
		if got := Common(code); got != want {
			t.Errorf("Common(%q) = %v，要 %v", code, got, want)
		}
	}
}

func TestExitKindString(t *testing.T) {
	for k, want := range map[ExitKind]string{Halt: "暫停交易", Disposal: "處置", Altered: "變更交易", LimitDown: "前日跌停"} {
		if got := k.String(); got != want {
			t.Errorf("ExitKind(%d).String() = %q，要 %q", k, got, want)
		}
	}
}
