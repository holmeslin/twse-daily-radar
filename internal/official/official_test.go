package official

import (
	"strings"
	"testing"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，代號與數值為虛構，欄位名稱沿用 TWSE OpenAPI。

func n(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// 前一交易日是 115/12/07（一），所以今天是 12/08。
// 12/09 那筆還沒到，不對帳。
func TestExRights(t *testing.T) {
	notice := []byte(`[
		{"Date":"1151208","Code":"9001","Name":"甲","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"0.500000"},
		{"Date":"1151208","Code":"9002","Name":"乙","Exdividend":"權","StockDividendRatio":"0.10000000","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":""},
		{"Date":"1151208","Code":"9003","Name":"丙","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"1.000000"},
		{"Date":"1151208","Code":"9005","Name":"戊","Exdividend":"權","StockDividendRatio":"","SubscriptionRatio":"0.20000000","SubscriptionPricePerShare":"10.00","CashDividend":""},
		{"Date":"1151208","Code":"9006","Name":"己","Exdividend":"權","StockDividendRatio":"0.10000000","SubscriptionRatio":"0.20000000","SubscriptionPricePerShare":"10.00","CashDividend":""},
		{"Date":"1151209","Code":"9004","Name":"丁","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"1.000000"}]`)
	limits := []byte(`[
		{"Code":"9001","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"49.50","PreviousDayPrice":"50.00","LastTradingDay":"1151207"},
		{"Code":"9002","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"100.00","PreviousDayPrice":"110.00","LastTradingDay":"1151207"},
		{"Code":"9003","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"20.00","PreviousDayPrice":"20.00","LastTradingDay":"1151207"},
		{"Code":"9004","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"30.00","PreviousDayPrice":"30.00","LastTradingDay":"1151207"},
		{"Code":"9005","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"40.00","PreviousDayPrice":"40.00","LastTradingDay":"1151207"},
		{"Code":"9006","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"40.00","PreviousDayPrice":"44.00","LastTradingDay":"1151207"}]`)
	got, err := ExRights(notice, limits, calendar.Holidays{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("got %+v, want 5 rows for 2026-12-08", got)
	}
	want := []struct {
		code, own string
		match     bool
	}{{"9001", "49.5", true}, {"9002", "100", true}, {"9003", "19", false},
		// 現金增資認購不調整參考價：9005 只有認購，9006 只用配股比例。
		{"9005", "40", true}, {"9006", "40", true}}
	for i, w := range want {
		g := got[i]
		if g.Code != w.code || !g.Own.Equal(n(w.own)) || g.Match != w.match || g.Date.Format("2006-01-02") != "2026-12-08" {
			t.Fatalf("row %d = %+v, want %+v", i, g, w)
		}
	}
}

// 今天是前一交易日之後的下一個平日，不是預告表上最早的日期：
// 12/08（二）收盤後的表是 12/09 的，12/09 沒有人除權息，12/10 那筆不能拿來對。
// 停牌股的 LastTradingDay 停在很久以前，前一交易日要取最大值。
func TestExRightsTodayIsTheNextWeekday(t *testing.T) {
	notice := []byte(`[
		{"Date":"1151210","Code":"9001","Name":"甲","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"0.500000"}]`)
	limits := []byte(`[
		{"Code":"9009","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"10.00","PreviousDayPrice":"10.00","LastTradingDay":"1140212"},
		{"Code":"9001","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"50.00","PreviousDayPrice":"50.00","LastTradingDay":"1151208"}]`)
	if got, err := ExRights(notice, limits, calendar.Holidays{}); err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v; want no rows on 2026-12-09", got, err)
	}

	// 週五 12/04 收盤後的表是週一 12/07 的。
	notice = []byte(`[
		{"Date":"1151207","Code":"9001","Name":"甲","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"0.500000"}]`)
	limits = []byte(`[{"Code":"9001","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"49.50","PreviousDayPrice":"50.00","LastTradingDay":"1151204"}]`)
	if got, err := ExRights(notice, limits, calendar.Holidays{}); err != nil || len(got) != 1 || !got[0].Match {
		t.Fatalf("got %+v, %v; want one match on 2026-12-07", got, err)
	}
}

// 前一交易日是 115/12/24（四），12/25（五）休市，今天是 12/28（一）：
// 只跳週末會落在 12/25，預告表那筆 12/28 就對不到。
func TestExRightsSkipsHoliday(t *testing.T) {
	h, err := calendar.Parse(strings.NewReader("2026-12-25\n"))
	if err != nil {
		t.Fatal(err)
	}
	notice := []byte(`[
		{"Date":"1151228","Code":"9001","Name":"甲","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"0.500000"}]`)
	limits := []byte(`[{"Code":"9001","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"49.50","PreviousDayPrice":"50.00","LastTradingDay":"1151224"}]`)
	got, err := ExRights(notice, limits, h)
	if err != nil || len(got) != 1 || !got[0].Match || got[0].Date.Format("2006-01-02") != "2026-12-28" {
		t.Fatalf("got %+v, %v; want one match on 2026-12-28", got, err)
	}
}

// 不是今天、或代號空白的列，在嚴格解析之前就略過；認購欄位不是數字時當零（公式不用它們）。
func TestExRightsSkipsOtherRowsAndLenientSubscription(t *testing.T) {
	notice := []byte(`[
		{"Date":"1151299","Code":" ","Name":"","Exdividend":"","StockDividendRatio":"x","SubscriptionRatio":"x","SubscriptionPricePerShare":"x","CashDividend":"x"},
		{"Date":"1151209","Code":"9002","Name":"乙","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"壞掉"},
		{"Date":"","Code":"9002","Name":"乙","Exdividend":"","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":""},
		{"Date":"1151208","Code":"9001","Name":"甲","Exdividend":"權息","StockDividendRatio":"","SubscriptionRatio":"未定","SubscriptionPricePerShare":"尚未決定","CashDividend":"0.500000"}]`)
	limits := []byte(`[
		{"Code":"9001","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"49.50","PreviousDayPrice":"50.00","LastTradingDay":"1151207"},
		{"Code":"9002","TodayLimitUp":"99.00","TodayLimitDown":"1.00","TodayOpeningRefPrice":"10.00","PreviousDayPrice":"10.00","LastTradingDay":"1151207"}]`)
	got, err := ExRights(notice, limits, calendar.Holidays{})
	if err != nil || len(got) != 1 || got[0].Code != "9001" || !got[0].Own.Equal(n("49.5")) || !got[0].Match || !got[0].SubPrice.IsZero() {
		t.Fatalf("got %+v, %v", got, err)
	}
}
