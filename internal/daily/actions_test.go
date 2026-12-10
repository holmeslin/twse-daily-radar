package daily

import (
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/adjust"
	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/shopspring/decimal"
)

func day(s string) time.Time       { t, _ := time.Parse(time.DateOnly, s); return t }
func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestDetect(t *testing.T) {
	d := day("2026-03-02")
	for _, c := range []struct {
		name      string
		prev, ref string
		noticed   bool
		wantOK    bool
		wantKind  string
		wantRatio decimal.Decimal
	}{
		{"參考價等於前收，沒有事件", "50", "50", true, false, "", decimal.Zero},
		{"差距小於一個 tick，沒有事件", "50", "49.95", false, false, "", decimal.Zero},
		{"預告除息", "50", "49", true, true, KindExRight, dec("50").DivRound(dec("49"), 16)},
		{"未預告的減資", "20", "25", false, true, KindImplied, dec("0.8")},
		{"前收為零，沒有事件", "0", "25", false, false, "", decimal.Zero},
		{"參考價為零，沒有事件", "50", "0", true, false, "", decimal.Zero},
	} {
		e, ok := Detect("9001", d, dec(c.prev), dec(c.ref), c.noticed)
		if ok != c.wantOK {
			t.Errorf("%s: ok = %v，應為 %v", c.name, ok, c.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if e.Kind != c.wantKind || e.Code != "9001" || !e.ExDate.Equal(d) ||
			!e.Cash.IsZero() || !e.Ratio.Equal(c.wantRatio) {
			t.Errorf("%s: 得到 %+v，應為 kind=%s ratio=%s", c.name, e, c.wantKind, c.wantRatio)
		}
	}
}

// 隱含比例和現金股利的還原結果相同。
func TestImpliedMatchesCashAdjustment(t *testing.T) {
	bars := []backtest.Bar{
		{Date: day("2026-03-02"), Code: "9001", Close: dec("50")},
		{Date: day("2026-03-03"), Code: "9001", Close: dec("49.5")},
		{Date: day("2026-03-04"), Code: "9001", Close: dec("50.5")},
	}
	e, ok := Detect("9001", bars[1].Date, dec("50"), dec("49"), true)
	if !ok {
		t.Fatal("應偵測到事件")
	}
	want := adjust.Forward(bars, []backtest.Action{{Code: "9001", ExDate: bars[1].Date, Cash: dec("1")}})
	got := adjust.Forward(bars, []backtest.Action{e.Action})
	for i := range bars {
		if got[i].Sub(want[i]).Abs().GreaterThan(dec("0.0001")) {
			t.Errorf("第 %d 天：隱含比例還原 %s，現金還原 %s", i, got[i], want[i])
		}
	}
}
