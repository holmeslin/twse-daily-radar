package bars

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，數值為虛構，不含任何 FinMind 原始回應。

func d(s string) time.Time       { t, _ := time.Parse(time.DateOnly, s); return t }
func n(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// p 建一列價格：開、高、低、收、漲跌價差。
func p(date, open, high, low, close, spread string) Price {
	return Price{Date: d(date), Code: "9999", Open: n(open), High: n(high), Low: n(low), Close: n(close), Spread: n(spread), Volume: 1000}
}

var listed = listing.Period{Code: "9999", From: d("2020-01-01")}

func build(t *testing.T, ps []Price, pub map[string]Limit) ([]backtest.Bar, []Issue) {
	t.Helper()
	// 前面放 5 個交易日用掉上市首五日無漲跌幅的窗口，讓測試聚焦在後面的列。
	warm := []Price{
		p("2020-01-02", "100", "100", "100", "100", "0"),
		p("2020-01-03", "100", "100", "100", "100", "0"),
		p("2020-01-06", "100", "100", "100", "100", "0"),
		p("2020-01-07", "100", "100", "100", "100", "0"),
		p("2020-01-08", "100", "100", "100", "100", "0"),
	}
	bs, is := Build(calOf(append(warm, ps...)), append(warm, ps...), pub, listed)
	return bs[len(warm):], is
}

func TestBaseIsPreviousClose(t *testing.T) {
	bs, is := build(t, []Price{p("2020-01-09", "101", "104", "99", "103", "3")}, nil)
	if !bs[0].LimitUp.Equal(n("110")) || !bs[0].LimitDown.Equal(n("90")) {
		t.Fatalf("limits %s/%s, want 110/90", bs[0].LimitUp, bs[0].LimitDown)
	}
	if len(is) != 0 {
		t.Fatalf("issues %v", is)
	}
}

func TestZeroPriceRowIsHaltedAndBaseCarriesOver(t *testing.T) {
	bs, is := build(t, []Price{
		p("2020-01-09", "0", "0", "0", "0", "0"),
		p("2020-01-10", "102", "102", "102", "102", "2"),
	}, nil)
	if !bs[0].Halted {
		t.Fatal("zero-price row not halted")
	}
	if bs[1].Halted || !bs[1].LimitUp.Equal(n("110")) {
		t.Fatalf("resume day: halted=%v up=%s, want tradable with base 100", bs[1].Halted, bs[1].LimitUp)
	}
	if len(is) != 0 {
		t.Fatalf("issues %v", is)
	}
}

// 有成交但沒有開盤價：無法以開盤價成交，當作停牌；收盤價仍是隔日的基準。
func TestMissingOpenIsHaltedButCloseIsBase(t *testing.T) {
	bs, _ := build(t, []Price{
		p("2020-01-09", "0", "105", "98", "105", "5"),
		p("2020-01-10", "106", "106", "106", "106", "1"),
	}, nil)
	if !bs[0].Halted || !bs[0].Close.Equal(n("105")) {
		t.Fatalf("halted=%v close=%s", bs[0].Halted, bs[0].Close)
	}
	if !bs[1].LimitUp.Equal(n("115.5")) {
		t.Fatalf("up %s, want 115.5 from base 105", bs[1].LimitUp)
	}
}

// 除權息日 FinMind 的 spread 是 0，基準要用公告值。
func TestPublishedLimitsWinAndSkipSpreadCheck(t *testing.T) {
	bs, is := build(t, []Price{p("2020-01-09", "96", "96", "95", "95", "0")},
		map[string]Limit{"2020-01-09": {Up: n("105.5"), Down: n("86.5")}})
	if !bs[0].LimitUp.Equal(n("105.5")) || !bs[0].LimitDown.Equal(n("86.5")) {
		t.Fatalf("limits %s/%s, want published", bs[0].LimitUp, bs[0].LimitDown)
	}
	if len(is) != 0 {
		t.Fatalf("issues %v", is)
	}
}

// 收盤減價差不等於前一日收盤：可能是缺列，或除權息日不在公告表裡。
func TestSpreadMismatchIsReported(t *testing.T) {
	_, is := build(t, []Price{p("2020-01-09", "96", "96", "95", "95", "0")}, nil)
	if len(is) != 1 || is[0].Kind != KindSpread || !is[0].Date.Equal(d("2020-01-09")) {
		t.Fatalf("issues %v, want one %s on 2020-01-09", is, KindSpread)
	}
}

// 超出推算的漲跌停，代表基準過時（例如來源把有交易的日子記成全 0），
// 當天真正的漲跌停不知道，所以不讓它成交（擁有者決定，2026-12-09）。
func TestPriceOutsideLimitsIsReportedAndHalted(t *testing.T) {
	bs, is := build(t, []Price{p("2020-01-09", "100", "111", "100", "100", "0")}, nil)
	if len(is) != 1 || is[0].Kind != KindOutside {
		t.Fatalf("issues %v, want one %s", is, KindOutside)
	}
	if b := bs[len(bs)-1]; !b.Halted || !b.Close.Equal(n("100")) {
		t.Fatalf("bar %+v, want halted with close 100 kept as the next base", b)
	}
}

// 上市前（興櫃）的列丟掉；上市首五個交易日沒有漲跌幅限制，以 0 表示。
func TestListingWindow(t *testing.T) {
	ps := []Price{p("2019-12-31", "50", "50", "50", "50", "0")}
	for _, s := range []string{"2020-01-02", "2020-01-03", "2020-01-06", "2020-01-07", "2020-01-08", "2020-01-09"} {
		ps = append(ps, p(s, "80", "80", "80", "80", "0"))
	}
	bs, is := Build(calOf(ps), ps, nil, listed)
	if len(bs) != 6 || !bs[0].Date.Equal(d("2020-01-02")) {
		t.Fatalf("got %d bars from %v, want 6 from listing day", len(bs), bs[0].Date)
	}
	for _, b := range bs[:5] {
		if !b.LimitUp.IsZero() || !b.LimitDown.IsZero() {
			t.Fatalf("%v: limits %s/%s, want none", b.Date, b.LimitUp, b.LimitDown)
		}
	}
	if !bs[5].LimitUp.Equal(n("88")) {
		t.Fatalf("day 6 up %s, want 88", bs[5].LimitUp)
	}
	if len(is) != 0 {
		t.Fatalf("issues %v", is)
	}
}

func TestParseFinMind(t *testing.T) {
	body := []byte(`{"msg":"success","status":200,"data":[
		{"date":"2020-01-02","stock_id":"9999","Trading_Volume":1000,"Trading_money":71100,"open":71.5,"max":71.6,"min":70.8,"close":71.1,"spread":0.1,"Trading_turnover":3},
		{"date":"2020-01-03","stock_id":"9999","Trading_Volume":0,"Trading_money":0,"open":0.0,"max":0.0,"min":0.0,"close":0.0,"spread":0.0,"Trading_turnover":0}]}`)
	ps, err := ParseFinMind(body)
	if err != nil {
		t.Fatal(err)
	}
	want := Price{Date: d("2020-01-02"), Code: "9999", Open: n("71.5"), High: n("71.6"), Low: n("70.8"), Close: n("71.1"), Spread: n("0.1"), Volume: 1000}
	if len(ps) != 2 || ps[0].Date != want.Date || ps[0].Code != want.Code || !ps[0].Close.Equal(want.Close) ||
		!ps[0].High.Equal(want.High) || !ps[0].Low.Equal(want.Low) || !ps[0].Spread.Equal(want.Spread) || ps[0].Volume != 1000 {
		t.Fatalf("got %+v", ps)
	}
	if ps[0].Close.String() != "71.1" {
		t.Fatalf("close %s: float rounding leaked into the decimal", ps[0].Close)
	}
}

// 櫃轉市：上市首日就有漲跌停，基準是上櫃最後一天的收盤；上市前的列仍然丟掉。
func TestTransferKeepsBaseAndHasNoIPOWindow(t *testing.T) {
	ps := []Price{
		p("2019-12-31", "50", "50", "50", "50", "0"),
		p("2020-01-02", "52", "52", "52", "52", "2"),
	}
	bs, is := Build(calOf(ps), ps, nil, listing.Period{Code: "9999", From: d("2020-01-01"), Transfer: true})
	if len(bs) != 1 || !bs[0].LimitUp.Equal(n("55")) || !bs[0].LimitDown.Equal(n("45")) {
		t.Fatalf("bars %+v, want one bar with limits 55/45 from base 50", bs)
	}
	if len(is) != 0 {
		t.Fatalf("issues %v", is)
	}
}

// 下市日（不含）之後的列丟掉，例如下市後轉到興櫃交易。
func TestRowsFromDelistingAreDropped(t *testing.T) {
	ps := []Price{p("2020-01-02", "50", "50", "50", "50", "0"), p("2020-01-03", "30", "30", "30", "30", "0")}
	bs, _ := Build(calOf(ps), ps, nil, listing.Period{Code: "9999", From: d("2020-01-01"), To: d("2020-01-03")})
	if len(bs) != 1 || !bs[0].Date.Equal(d("2020-01-02")) {
		t.Fatalf("got %d bars, want only 2020-01-02", len(bs))
	}
}

// calOf 以各列的日期當交易日曆。
func calOf(ps []Price) []time.Time {
	var cal []time.Time
	for _, x := range ps {
		cal = append(cal, x.Date)
	}
	return cal
}

// 交易日曆上、上市期間內卻沒有任何一列的日子：補一筆停牌 bar 並回報。上市前與下市後不算缺列。
func TestGapIsFilledAsHalted(t *testing.T) {
	cal := []time.Time{d("2020-01-02"), d("2020-01-03"), d("2020-01-06"), d("2020-01-07"), d("2020-01-08")}
	ps := []Price{p("2020-01-02", "1", "1", "1", "1", "0"), p("2020-01-07", "1", "1", "1", "1", "0")}
	bs, is := Build(cal, ps, nil, listing.Period{Code: "9999", From: d("2020-01-02"), To: d("2020-01-08")})
	var halted []time.Time
	for _, b := range bs {
		if b.Halted {
			halted = append(halted, b.Date)
		}
	}
	want := []time.Time{d("2020-01-03"), d("2020-01-06")}
	if len(bs) != 4 || !reflect.DeepEqual(halted, want) || bs[1].Code != "9999" {
		t.Fatalf("bars %+v, want 4 with halted %v", bs, want)
	}
	if len(is) != 2 || is[0].Kind != KindGap || !is[1].Date.Equal(d("2020-01-06")) {
		t.Fatalf("issues %v, want two %s", is, KindGap)
	}
}

func TestParseFinMindValue(t *testing.T) {
	body := []byte(`{"msg":"success","status":200,"data":[
		{"date":"2020-01-02","stock_id":"9001","Trading_Volume":2000,"Trading_money":123456,"open":61,"max":62,"min":60,"close":61.5,"spread":0.5}]}`)
	ps, err := ParseFinMind(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || ps[0].Value != 123456 {
		t.Fatalf("got %+v", ps)
	}
}

// 解析錯誤不帶出欄位值（之後公開 log 不會洩漏原始資料）。
func TestParseFinMindErrorOmitsValue(t *testing.T) {
	for _, body := range []string{
		`{"data":[{"date":"2020-01-02","Trading_Volume":98765.5}]}`,
		`{"data":[{"date":"2020-13-98765"}]}`,
	} {
		if _, err := ParseFinMind([]byte(body)); err == nil || strings.Contains(err.Error(), "98765") {
			t.Fatalf("err = %v", err)
		}
	}
}
