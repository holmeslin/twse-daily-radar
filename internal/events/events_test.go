package events

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，數值為虛構，只沿用 FinMind 文件列出的欄位名稱。

func d(s string) time.Time       { t, _ := time.Parse(time.DateOnly, s); return t }
func n(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestParseDividendResult(t *testing.T) {
	body := []byte(`{"status":200,"data":[
		{"date":"2020-06-22","stock_id":"9999","before_price":100.5,"after_price":97.5,"stock_and_cache_dividend":3,"stock_or_cache_dividend":"息","max_price":107,"min_price":88,"open_price":97.5,"reference_price":97.5}]}`)
	got, err := ParseDividendResult(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d rows", len(got))
	}
	x := got[0]
	if !x.Date.Equal(d("2020-06-22")) || x.Code != "9999" || x.Kind != "息" || !x.Before.Equal(n("100.5")) ||
		!x.Reference.Equal(n("97.5")) || !x.Dividend.Equal(n("3")) || !x.Up.Equal(n("107")) || !x.Down.Equal(n("88")) {
		t.Fatalf("got %+v", x)
	}
}

// 減資：持股換算成「減資前收盤 ÷ 減資後參考價」倍，參考價下的持股價值不變。
func TestParseCapitalReduction(t *testing.T) {
	body := []byte(`{"status":200,"data":[
		{"date":"2020-03-02","stock_id":"9999","ClosingPriceonTheLastTradingDay":20,"PostReductionReferencePrice":25,"LimitUp":27.5,"LimitDown":22.5,"OpeningReferencePrice":25,"ExrightReferencePrice":-1,"ReasonforCapitalReduction":"Cash refund"}]}`)
	got, err := ParseCapitalReduction(body)
	if err != nil {
		t.Fatal(err)
	}
	x := got[0]
	if !x.Date.Equal(d("2020-03-02")) || !x.Up.Equal(n("27.5")) || !x.Down.Equal(n("22.5")) || x.Reason != "Cash refund" {
		t.Fatalf("got %+v", x)
	}
	a := x.Action()
	if a.Code != "9999" || !a.ExDate.Equal(d("2020-03-02")) || !a.Ratio.Equal(n("0.8")) || !a.Cash.IsZero() {
		t.Fatalf("action %+v, want ratio 0.8", a)
	}
}

// 除息與除權日期不同時拆成兩筆；同一天則合併。股票股利以面額 10 元換算。
func TestParseDividend(t *testing.T) {
	body := []byte(`{"status":200,"data":[
		{"date":"2020-07-20","stock_id":"9999","year":"108年","StockEarningsDistribution":1,"StockStatutorySurplus":0.5,"StockExDividendTradingDate":"2020-07-14","CashEarningsDistribution":2,"CashStatutorySurplus":0.5,"CashExDividendTradingDate":"2020-07-14"},
		{"date":"2020-10-20","stock_id":"9999","year":"109年第2季","StockEarningsDistribution":0,"StockStatutorySurplus":0,"StockExDividendTradingDate":"","CashEarningsDistribution":1,"CashStatutorySurplus":0,"CashExDividendTradingDate":"2020-10-14"},
		{"date":"2021-07-20","stock_id":"9999","year":"109年","StockEarningsDistribution":2,"StockStatutorySurplus":0,"StockExDividendTradingDate":"2021-07-14","CashEarningsDistribution":3,"CashStatutorySurplus":0,"CashExDividendTradingDate":"2021-07-07"}]}`)
	got, err := ParseDividend(body)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ date, cash, ratio string }{
		{"2020-07-14", "2.5", "1.15"},
		{"2020-10-14", "1", "0"},
		{"2021-07-07", "3", "0"},
		{"2021-07-14", "0", "1.2"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if !got[i].ExDate.Equal(d(w.date)) || !got[i].Cash.Equal(n(w.cash)) || !got[i].Ratio.Equal(n(w.ratio)) || got[i].Code != "9999" {
			t.Fatalf("action %d = %+v, want %+v", i, got[i], w)
		}
	}
}

// 月營收在次月 10 日（遇假日順延）的法定期限之後，第一個交易日收盤才看得到。
func TestRevenueKnownAt(t *testing.T) {
	cal := []time.Time{
		d("2020-02-07"), d("2020-02-10"), d("2020-02-11"), d("2020-02-12"), // 2/10 是交易日
		d("2020-04-08"), d("2020-04-09"), d("2020-04-13"), d("2020-04-14"), // 4/10 不是交易日：期限順延到 4/13
	}
	body := []byte(`{"status":200,"data":[
		{"date":"2020-02-01","stock_id":"9999","country":"Taiwan","revenue":1000,"revenue_month":1,"revenue_year":2020,"create_time":""},
		{"date":"2020-04-01","stock_id":"9999","country":"Taiwan","revenue":2000,"revenue_month":3,"revenue_year":2020,"create_time":""},
		{"date":"2020-05-01","stock_id":"9999","country":"Taiwan","revenue":3000,"revenue_month":4,"revenue_year":2020,"create_time":""}]}`)
	got, err := ParseRevenue(body, cal)
	if err != nil {
		t.Fatal(err)
	}
	// 4 月營收的期限在日曆之外：還不知道何時可用，不輸出。
	if len(got) != 2 {
		t.Fatalf("got %+v, want 2 facts", got)
	}
	if !got[0].KnownAt.Equal(d("2020-02-11")) || !got[0].Value.Equal(n("1000")) || got[0].Name != NameRevenue || got[0].Code != "9999" {
		t.Fatalf("fact 0 = %+v, want known at 2020-02-11", got[0])
	}
	if !got[1].KnownAt.Equal(d("2020-04-14")) {
		t.Fatalf("fact 1 known at %v, want 2020-04-14", got[1].KnownAt)
	}
}

// 颱風休市時，排在當天的恢復買賣或除權息會在下一個交易日生效。
func TestNextTradingDay(t *testing.T) {
	cal := []time.Time{d("2016-09-26"), d("2016-09-29"), d("2016-09-30")}
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"2016-09-26", "2016-09-26", true},
		{"2016-09-28", "2016-09-29", true},
		{"2016-10-01", "", false},
	} {
		got, ok := NextTradingDay(cal, d(c.in))
		if ok != c.ok || (ok && !got.Equal(d(c.want))) {
			t.Errorf("%s: got %s %v, want %s %v", c.in, got.Format(time.DateOnly), ok, c.want, c.ok)
		}
	}
}

// 面額變更與分割：股數倍數是分母很小的分數（10 元變 2.5 元是 4，變 4 元是 5/2，
// 反分割 7 合 1 是 1/7）。參考價四捨五入到一個 tick，所以取分母最小、
// 換算回去和參考價差不到一個 tick 的分數；找不到就是資料有問題，要報錯。
func TestParseSplit(t *testing.T) {
	body := []byte(`{"status":200,"data":[
		{"date":"2025-08-25","stock_id":"9001","type":"面額變更","before_price":400.0,"after_price":100.0,"max_price":110.0,"min_price":90.0,"open_price":100.0},
		{"date":"2025-06-18","stock_id":"9002","type":"分割","before_price":150.05,"after_price":37.51,"max_price":41.26,"min_price":33.76,"open_price":37.51},
		{"date":"2024-12-11","stock_id":"9003","type":"反分割","before_price":3.10,"after_price":21.70,"max_price":23.85,"min_price":19.55,"open_price":21.70},
		{"date":"2022-09-05","stock_id":"9005","type":"面額變更","before_price":100,"after_price":40,"max_price":44,"min_price":36,"open_price":40}]}`)
	got, err := ParseSplit(body)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ code, ratio, up string }{{"9001", "4", "110"}, {"9002", "4", "41.26"}, {"9003", "0.1428571428571429", "23.85"}, {"9005", "2.5", "44"}}
	if len(got) != len(want) {
		t.Fatalf("got %d rows", len(got))
	}
	for i, w := range want {
		a := got[i].Action()
		if a.Code != w.code || !a.Ratio.Round(16).Equal(n(w.ratio)) || !got[i].Up.Equal(n(w.up)) || !a.Cash.IsZero() {
			t.Errorf("row %d: action %+v up %s, want %+v", i, a, got[i].Up, w)
		}
	}
	if !got[0].Date.Equal(d("2025-08-25")) || !got[0].Down.Equal(n("90")) {
		t.Errorf("row 0 = %+v", got[0])
	}

	// 100 / 37.3 = 2.681：最接近的 8/3 換算回去是 37.5，差 0.2，超過一個 tick（0.05）。
	bad := []byte(`{"status":200,"data":[{"date":"2025-01-02","stock_id":"9004","type":"分割","before_price":100,"after_price":37.3,"max_price":41,"min_price":33.6,"open_price":37.3}]}`)
	if _, err := ParseSplit(bad); err == nil {
		t.Error("ratio 100/37.3 should be rejected")
	}
}

// 股利政策表缺列時，以交易所公告的參考價補上調整：除息補現金，除權與權息補換股比例。
func TestExRightActionFillsFromPublishedReference(t *testing.T) {
	cash := ExRight{Date: d("2020-07-14"), Code: "9999", Kind: "息", Before: n("50"), Reference: n("47.5")}
	if a := cash.Action(); a.Code != "9999" || !a.ExDate.Equal(d("2020-07-14")) || !a.Cash.Equal(n("2.5")) || !a.Ratio.IsZero() {
		t.Errorf("息: action %+v, want cash 2.5", a)
	}
	stock := ExRight{Date: d("2020-07-14"), Code: "9999", Kind: "權", Before: n("44"), Reference: n("40")}
	if a := stock.Action(); !a.Ratio.Equal(n("1.1")) || !a.Cash.IsZero() {
		t.Errorf("權: action %+v, want ratio 1.1", a)
	}
	both := ExRight{Date: d("2020-07-14"), Code: "9999", Kind: "權息", Before: n("60"), Reference: n("48")}
	if a := both.Action(); !a.Ratio.Equal(n("1.25")) || !a.Cash.IsZero() {
		t.Errorf("權息: action %+v, want ratio 1.25", a)
	}
}
