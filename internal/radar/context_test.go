package radar

import (
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
)

// 測試資料一律手寫，休市日為虛構。

func ymd(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func at(s string) time.Time {
	tm, err := time.ParseInLocation("2006-01-02 15:04", s, Taipei)
	if err != nil {
		panic(err)
	}
	return tm
}

func holidays(t *testing.T, text string) calendar.Holidays {
	t.Helper()
	h, err := calendar.Parse(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestUseDay(t *testing.T) {
	h := holidays(t, "2026-12-25\n") // 虛構休市日
	for _, c := range []struct{ now, want string }{
		{"2026-12-21 08:00", "2026-12-21"}, // 週一盤前：當天
		{"2026-12-21 14:59", "2026-12-21"},
		{"2026-12-21 15:00", "2026-12-22"}, // 盤後：下一個交易日
		{"2026-12-24 21:47", "2026-12-28"}, // 跨休市日與週末
		{"2026-12-26 09:00", "2026-12-28"}, // 週六：下一個交易日
	} {
		if got := UseDay(at(c.now), h); !got.Equal(ymd(c.want)) || got.Location() != time.UTC {
			t.Errorf("UseDay(%s) = %v, want %s UTC 午夜", c.now, got, c.want)
		}
	}
	// 傳入 UTC 時間也以臺北時間判斷：UTC 07:00 是臺北 15:00。
	if got := UseDay(time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC), h); !got.Equal(ymd("2026-12-22")) {
		t.Errorf("UseDay(UTC 07:00) = %v, want 2026-12-22", got)
	}
}

// okMarket 回傳一份新鮮、所有來源都成功的資料，預期使用日 2026-12-28（前一個交易日 2026-12-24）。
func okMarket(t *testing.T) (daily.Market, time.Time) {
	t.Helper()
	m := daily.Market{
		LastDay:  ymd("2026-12-24"),
		Holidays: holidays(t, "2026-12-25\n"),
		Status:   map[string]rawstore.SourceStatus{},
	}
	for _, s := range Sources {
		m.Status[s] = rawstore.SourceStatus{LastSuccess: at("2026-12-24 20:00")}
	}
	return m, ymd("2026-12-28")
}

func joined(ws []Warning) string {
	var b strings.Builder
	for _, w := range ws {
		b.WriteString(w.Text + "\n")
	}
	return b.String()
}

func TestCheckFresh(t *testing.T) {
	m, use := okMarket(t)
	m.Status["tpex_daily_close"] = rawstore.SourceStatus{LastError: "HTTP 500"} // 不在 Sources，不該警示
	fresh, ws := Check(m, use)
	if !fresh || len(ws) != 0 {
		t.Fatalf("fresh = %v, warns = %q, want fresh 且沒有警示", fresh, joined(ws))
	}
}

func TestCheckStaleData(t *testing.T) {
	m, use := okMarket(t)
	m.LastDay = ymd("2026-12-23")
	fresh, ws := Check(m, use)
	want := "資料過期：最新資料是 2026-12-23，預期使用日是 2026-12-28"
	if fresh || len(ws) == 0 || ws[0].Text != want {
		t.Fatalf("fresh = %v, warns = %q, want 不新鮮且第一則是 %q", fresh, joined(ws), want)
	}
}

func TestCheckSources(t *testing.T) {
	m, use := okMarket(t)
	m.Status["twse_halt"] = rawstore.SourceStatus{LastSuccess: at("2026-12-24 20:00"), LastError: "HTTP 500"}
	m.Status["twse_punish"] = rawstore.SourceStatus{LastSuccess: at("2026-12-24 13:59")} // 早於前一個交易日 14:00
	m.Status["twse_altered_trading"] = rawstore.SourceStatus{LastError: "HTTP 500"}      // 從未成功
	delete(m.Status, "twse_exdiv_notice")                                                // 沒有狀態
	m.Status["twse_price_limits"] = rawstore.SourceStatus{LastSuccess: at("2026-12-24 14:00")}
	fresh, ws := Check(m, use)
	if !fresh {
		t.Error("來源問題不影響 fresh")
	}
	want := []string{
		"來源 暫停交易：最後成功 2026-12-24 20:00",
		"來源 處置：最後成功 2026-12-24 13:59",
		"來源 變更交易：從未成功",
		"來源 除權息預告：從未成功",
	}
	if len(ws) != len(want) {
		t.Fatalf("warns = %q, want %q", joined(ws), strings.Join(want, "\n"))
	}
	for i, w := range want {
		if ws[i].Text != w {
			t.Errorf("warns[%d] = %q, want %q", i, ws[i].Text, w)
		}
	}
}

func TestCheckSourceTimeShownInTaipei(t *testing.T) {
	m, use := okMarket(t)
	// UTC 05:00 是臺北 13:00，早於 14:00。
	m.Status["twse_halt"] = rawstore.SourceStatus{LastSuccess: time.Date(2026, 12, 24, 5, 0, 0, 0, time.UTC)}
	_, ws := Check(m, use)
	if got, want := joined(ws), "來源 暫停交易：最後成功 2026-12-24 13:00\n"; got != want {
		t.Errorf("warns = %q, want %q", got, want)
	}
}

func TestCheckHolidayYearGapsAndSkippedLimits(t *testing.T) {
	// 沒有 2026 年的休市日：預期使用日 2026-12-22（週二）的前一個交易日只扣週末，是 2026-12-21。
	m := daily.Market{
		LastDay:       ymd("2026-12-21"),
		Holidays:      holidays(t, "2025-12-25\n"),
		Status:        map[string]rawstore.SourceStatus{},
		Gaps:          []time.Time{ymd("2026-12-17"), ymd("2026-12-18")},
		SkippedLimits: 3,
	}
	for _, s := range Sources {
		m.Status[s] = rawstore.SourceStatus{LastSuccess: at("2026-12-21 20:00")}
	}
	fresh, ws := Check(m, ymd("2026-12-22"))
	if !fresh {
		t.Error("fresh = false, want true")
	}
	want := []string{
		"休市日檔沒有 2026 年的資料，交易日只扣週末",
		"缺日 2 天",
		"漲跌停表有 3 個版本解析失敗",
	}
	if len(ws) != len(want) {
		t.Fatalf("warns = %q, want %q", joined(ws), strings.Join(want, "\n"))
	}
	for i, w := range want {
		if ws[i].Text != w {
			t.Errorf("warns[%d] = %q, want %q", i, ws[i].Text, w)
		}
	}
}

func TestCheckGapsOnlyRecent(t *testing.T) {
	m, use := okMarket(t)
	m.Gaps = []time.Time{ymd("2026-11-02")} // 早於最後 20 個交易日
	if _, ws := Check(m, use); len(ws) != 0 {
		t.Errorf("舊缺日不該警示：%q", joined(ws))
	}
	// 最後一天 2026-12-24 往回第 20 個交易日是 2026-11-27。
	m.Gaps = []time.Time{ymd("2026-11-02"), ymd("2026-11-26"), ymd("2026-11-27"), ymd("2026-12-23")}
	if _, ws := Check(m, use); joined(ws) != "缺日 2 天\n" {
		t.Errorf("warns = %q，要只算最近 20 個交易日內的 2 天", joined(ws))
	}
}
