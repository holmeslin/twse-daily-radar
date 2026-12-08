package adjust

import (
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/shopspring/decimal"
)

// 數值為虛構。

func day(i int) time.Time        { return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i) }
func n(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func bar(i int, close string) backtest.Bar {
	c := n(close)
	return backtest.Bar{Date: day(i), Code: "9999", Open: c, Close: c, Halted: !c.IsPositive()}
}

// 除息 2 元、隔月配股 1 成：還原後的報酬要等於含息、含配股的真實報酬，
// 而且某一天的還原價只用到那天以前的事件（向前累積）。
func TestForward(t *testing.T) {
	bs := []backtest.Bar{bar(0, "100"), bar(1, "98"), bar(2, "0"), bar(3, "110"), bar(4, "100")}
	acts := []backtest.Action{
		{Code: "9999", ExDate: day(1), Cash: n("2")},    // 參考價 98：價格沒變等於持平
		{Code: "9999", ExDate: day(4), Ratio: n("1.1")}, // 參考價 110 ÷ 1.1 = 100：價格沒變等於持平
	}
	got := Forward(bs, acts)
	want := []string{"100", "100", "0", "112.2449", "112.2449"}
	for i, w := range want {
		if !got[i].Round(4).Equal(n(w)) {
			t.Fatalf("day %d: %s, want %s (all %v)", i, got[i].Round(4), w, got)
		}
	}
}
