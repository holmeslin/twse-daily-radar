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
