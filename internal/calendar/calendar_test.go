package calendar

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 測試資料一律手寫，休市日為虛構。

func ymd(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestTradingDays(t *testing.T) {
	h, err := Parse(strings.NewReader("# 虛構休市日\n2026-12-25\n\n2027-01-01\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		d    string
		want bool
	}{{"2026-12-24", true}, {"2026-12-25", false}, {"2026-12-26", false}, {"2026-12-27", false}, {"2026-12-28", true}} {
		if got := h.IsTradingDay(ymd(c.d)); got != c.want {
			t.Errorf("IsTradingDay(%s) = %v, want %v", c.d, got, c.want)
		}
	}
	if got := h.Next(ymd("2026-12-24")); !got.Equal(ymd("2026-12-28")) {
		t.Errorf("Next(2026-12-24) = %v, want 2026-12-28", got)
	}
	if got := h.Prev(ymd("2026-12-28")); !got.Equal(ymd("2026-12-24")) {
		t.Errorf("Prev(2026-12-28) = %v, want 2026-12-24", got)
	}
	// 不含 d 本身：d 自己是交易日也要往後（前）找。
	if got := h.Next(ymd("2026-12-23")); !got.Equal(ymd("2026-12-24")) {
		t.Errorf("Next(2026-12-23) = %v, want 2026-12-24", got)
	}
	if !h.HasYear(2026) || !h.HasYear(2027) || h.HasYear(2028) {
		t.Errorf("HasYear 2026/2027/2028 = %v/%v/%v, want true/true/false", h.HasYear(2026), h.HasYear(2027), h.HasYear(2028))
	}
	got := h.Between(ymd("2026-12-21"), ymd("2026-12-31"))
	if len(got) != 8 || !got[0].Equal(ymd("2026-12-21")) || !got[7].Equal(ymd("2026-12-31")) {
		t.Errorf("Between = %v, want 8 trading days from 2026-12-21 to 2026-12-31", got)
	}
	// 含頭含尾：頭尾都是交易日時各算一天。
	if got := h.Between(ymd("2026-12-24"), ymd("2026-12-24")); len(got) != 1 {
		t.Errorf("Between(same day) = %v, want 1", got)
	}
}

func TestParseRejectsBadLine(t *testing.T) {
	_, err := Parse(strings.NewReader("2026-13-01\n"))
	if err == nil || !strings.Contains(err.Error(), "第 1 行") {
		t.Fatalf("err = %v, want error mentioning 第 1 行", err)
	}
	_, err = Parse(strings.NewReader("# 註解\n\n2026-12-25\nnot-a-date\n"))
	if err == nil || !strings.Contains(err.Error(), "第 4 行") {
		t.Fatalf("err = %v, want error mentioning 第 4 行", err)
	}
}

func TestLoadMissingFileIsEmpty(t *testing.T) {
	h, err := Load(filepath.Join(t.TempDir(), "nope.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if h.HasYear(2026) {
		t.Error("HasYear(2026) = true on empty Holidays")
	}
	// 空的 Holidays 只扣週末。
	if !h.IsTradingDay(ymd("2026-12-25")) || h.IsTradingDay(ymd("2026-12-26")) {
		t.Error("empty Holidays should only skip weekends")
	}
}
