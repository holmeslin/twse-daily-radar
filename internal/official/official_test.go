package official

import (
	"testing"

	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，代號與數值為虛構，欄位名稱沿用 TWSE OpenAPI。

func n(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// 前一交易日是 115/12/07，所以今天的除權息是預告表上 12/07 之後最早的那一天（12/08）。
// 12/09 那筆還沒到，不對帳。
func TestExRights(t *testing.T) {
	notice := []byte(`[
		{"Date":"1151208","Code":"9001","Name":"甲","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"0.500000"},
		{"Date":"1151208","Code":"9002","Name":"乙","Exdividend":"權","StockDividendRatio":"0.10000000","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":""},
		{"Date":"1151208","Code":"9003","Name":"丙","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"1.000000"},
		{"Date":"1151209","Code":"9004","Name":"丁","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"1.000000"}]`)
	limits := []byte(`[
		{"Code":"9001","TodayOpeningRefPrice":"49.50","PreviousDayPrice":"50.00","LastTradingDay":"1151207"},
		{"Code":"9002","TodayOpeningRefPrice":"100.00","PreviousDayPrice":"110.00","LastTradingDay":"1151207"},
		{"Code":"9003","TodayOpeningRefPrice":"20.00","PreviousDayPrice":"20.00","LastTradingDay":"1151207"},
		{"Code":"9004","TodayOpeningRefPrice":"30.00","PreviousDayPrice":"30.00","LastTradingDay":"1151207"}]`)
	got, err := ExRights(notice, limits)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %+v, want 3 rows for 2026-12-08", got)
	}
	want := []struct {
		code, own string
		match     bool
	}{{"9001", "49.5", true}, {"9002", "100", true}, {"9003", "19", false}}
	for i, w := range want {
		g := got[i]
		if g.Code != w.code || !g.Own.Equal(n(w.own)) || g.Match != w.match || g.Date.Format("2006-01-02") != "2026-12-08" {
			t.Fatalf("row %d = %+v, want %+v", i, g, w)
		}
	}
}
