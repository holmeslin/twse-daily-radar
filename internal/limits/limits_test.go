package limits

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func date(s string) time.Time    { t, _ := time.Parse(time.DateOnly, s); return t }
func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// Official worked examples. Each row: date, base, want limit-up, limit-down.
//   - 40.60: TWSE trading page https://www.twse.com.tw/zh/products/system/trading.html (10%)
//   - 107, 100, 93, 97, 101, 95.34: TWSE/TPEx 2011 handbook on 開盤競價基準 (7%),
//     https://investoredu.twse.com.tw/FileSystem/eBook/22_... ; 95.34 is an unrounded ex-dividend base
//   - 2140: TWSE TWT84U for 2026-12-08 (TodayOpeningRefPrice 2140.00, limits 2350.00 / 1930.00)
func TestComputeMatchesOfficialExamples(t *testing.T) {
	for _, c := range []struct{ day, base, up, down string }{
		{"2026-01-05", "40.60", "44.65", "36.55"},
		{"2011-06-01", "107", "114", "99.6"},
		{"2011-06-01", "100", "107", "93"},
		{"2011-06-01", "93", "99.5", "86.5"},
		{"2011-06-01", "97", "103.5", "90.3"},
		{"2011-06-01", "101", "108", "94"},
		{"2011-06-01", "95.34", "102", "88.7"},
		{"2026-12-08", "2140", "2350", "1930"},
	} {
		up, down := Compute(date(c.day), d(c.base), d(c.base))
		if !up.Equal(d(c.up)) || !down.Equal(d(c.down)) {
			t.Errorf("%s base %s: got %s/%s, want %s/%s", c.day, c.base, up, down, c.up, c.down)
		}
	}
}

// The 7% to 10% switch took effect on 2015-06-01 (TWSE 臺證交字第1040005841號,
// TPEx 證櫃交字第10400080401號).
func TestLimitPercentSwitchesOn20150601(t *testing.T) {
	if up, _ := Compute(date("2015-05-29"), d("100"), d("100")); !up.Equal(d("107")) {
		t.Errorf("2015-05-29: up %s, want 107", up)
	}
	if up, _ := Compute(date("2015-06-01"), d("100"), d("100")); !up.Equal(d("110")) {
		t.Errorf("2015-06-01: up %s, want 110", up)
	}
}

// Bands are lower-inclusive (未滿十元 / 十元至未滿五十元 ...). Since
// 2005-03-01: <10 0.01, <50 0.05, <100 0.1, <500 0.5, <1000 1, else 5.
// From 2027-07-05 the >=1000 band is dropped (TWSE 營業細則 §62 amendment).
func TestTickBands(t *testing.T) {
	for _, c := range []struct{ day, price, tick string }{
		{"2026-01-05", "9.99", "0.01"},
		{"2026-01-05", "10", "0.05"},
		{"2026-01-05", "49.95", "0.05"},
		{"2026-01-05", "50", "0.1"},
		{"2026-01-05", "100", "0.5"},
		{"2026-01-05", "500", "1"},
		{"2026-01-05", "1000", "5"},
		{"2027-07-02", "1000", "5"},
		{"2027-07-05", "1000", "1"},
	} {
		if got := Tick(d(c.price), date(c.day)); !got.Equal(d(c.tick)) {
			t.Errorf("%s price %s: tick %s, want %s", c.day, c.price, got, c.tick)
		}
	}
}

// Cash capital increases give different up and down bases (§67).
func TestAsymmetricBases(t *testing.T) {
	up, down := Compute(date("2026-01-05"), d("100"), d("90"))
	if !up.Equal(d("110")) || !down.Equal(d("81")) {
		t.Errorf("got %s/%s, want 110/81", up, down)
	}
}
