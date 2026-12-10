package official

import (
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
)

// 測試資料一律手寫，代號與數值為虛構，欄位名稱沿用 TWSE OpenAPI。

func ymd(t time.Time) string { return t.Format("2006-01-02") }

func TestParseStockDayAll(t *testing.T) {
	// 9002 沒有成交：價格欄是 "--" 或空字串。9003 的成交股數有千分位。
	body := []byte(`[
		{"Date":"1151209","Code":"9001","Name":"虛構一","TradeVolume":"500","TradeValue":"25000","OpeningPrice":"50.00","HighestPrice":"51.00","LowestPrice":"49.00","ClosingPrice":"50.50","Change":"-1.5000","Transaction":"3"},
		{"Date":"1151209","Code":"9002","Name":"虛構二","TradeVolume":"0","TradeValue":"0","OpeningPrice":"--","HighestPrice":"--","LowestPrice":"","ClosingPrice":"--","Change":"0.0000","Transaction":"0"},
		{"Date":"1151209","Code":"9003","Name":"虛構三","TradeVolume":"1,234,000","TradeValue":"12,340,000","OpeningPrice":"10.00","HighestPrice":"10.50","LowestPrice":"9.90","ClosingPrice":"10.10","Change":"+0.1000","Transaction":"99"}]`)
	day, rows, err := ParseStockDayAll(body)
	if err != nil {
		t.Fatal(err)
	}
	if ymd(day) != "2026-12-09" || len(rows) != 3 {
		t.Fatalf("got %s、%d 列", ymd(day), len(rows))
	}
	a, b, c := rows[0], rows[1], rows[2]
	if a.Code != "9001" || a.Name != "虛構一" || b.Name != "虛構二" || c.Name != "虛構三" || !a.Change.Equal(n("-1.5")) || !a.Close.Equal(n("50.5")) || a.Volume != 500 || a.Value != 25000 {
		t.Fatalf("9001 = %+v", a)
	}
	if !b.Open.IsZero() || !b.High.IsZero() || !b.Low.IsZero() || !b.Close.IsZero() {
		t.Fatalf("9002 沒有成交，價格應為零：%+v", b)
	}
	if c.Volume != 1234000 || c.Value != 12340000 || !c.Change.Equal(n("0.1")) {
		t.Fatalf("9003 = %+v", c)
	}
}

func TestParseStockDayAllMixedDates(t *testing.T) {
	body := []byte(`[
		{"Date":"1151209","Code":"9001","Name":"虛構一","TradeVolume":"1","TradeValue":"1","OpeningPrice":"1","HighestPrice":"1","LowestPrice":"1","ClosingPrice":"1","Change":"0"},
		{"Date":"1151208","Code":"9002","Name":"虛構二","TradeVolume":"1","TradeValue":"1","OpeningPrice":"1","HighestPrice":"1","LowestPrice":"1","ClosingPrice":"1","Change":"0"}]`)
	_, _, err := ParseStockDayAll(body)
	if err == nil || !strings.Contains(err.Error(), "9002") || !strings.Contains(err.Error(), "Date") {
		t.Fatalf("err = %v，應指出 9002 的 Date 與其他列不一致", err)
	}
}

// LastTradingDay 最新是 115/12/24（四），12/25（五）休市，所以表的交易日是 12/28（一）。
// 9009 是停牌股，LastTradingDay 停在很久以前，不影響取最大值。
func TestParseLimitsInfersDay(t *testing.T) {
	h, err := calendar.Parse(strings.NewReader("2026-12-25\n"))
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`[
		{"Code":"9009","TodayLimitUp":"11.00","TodayLimitDown":"9.00","TodayOpeningRefPrice":"10.00","PreviousDayPrice":"","LastTradingDay":"1140212"},
		{"Code":"9001","TodayLimitUp":"55.00","TodayLimitDown":"45.00","TodayOpeningRefPrice":"49.50","PreviousDayPrice":"50.00","LastTradingDay":"1151224"}]`)
	day, rows, err := ParseLimits(body, h)
	if err != nil {
		t.Fatal(err)
	}
	if ymd(day) != "2026-12-28" || len(rows) != 2 {
		t.Fatalf("got %s、%d 列", ymd(day), len(rows))
	}
	r := rows[1]
	if r.Code != "9001" || !r.Up.Equal(n("55")) || !r.Down.Equal(n("45")) || !r.Ref.Equal(n("49.5")) || !r.PrevClose.Equal(n("50")) {
		t.Fatalf("9001 = %+v", r)
	}
	if !rows[0].PrevClose.IsZero() {
		t.Fatalf("9009 沒有前一日價格，應為零：%+v", rows[0])
	}
	if _, _, err := ParseLimits([]byte(`[]`), h); err == nil {
		t.Fatal("空表沒有日期，應回傳錯誤")
	}
}

func TestParseMargin(t *testing.T) {
	// 9002 的融券欄位是空字串，視為零。9003 的餘額有千分位。
	body := []byte(`[
		{"股票代號":"9001","股票名稱":"甲","融券前日餘額":"100","融券今日餘額":"120","註記":" "},
		{"股票代號":"9002","股票名稱":"乙","融券前日餘額":"","融券今日餘額":"","註記":" "},
		{"股票代號":"9003","股票名稱":"丙","融券前日餘額":"1,000","融券今日餘額":"1,120","註記":" "}]`)
	got, err := ParseMargin(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != (MarginRow{"9001", 100, 120}) || got[1] != (MarginRow{"9002", 0, 0}) || got[2] != (MarginRow{"9003", 1000, 1120}) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseHaltsAndPunish(t *testing.T) {
	halts, err := ParseHalts([]byte(`[
		{"Number":"1","Code":"9001","Name":"甲","TradingHaltDate":"1151201","TradingHaltTime":"090000","TradingResumptionDate":"1151205","TradingResumptionTime":"090000"},
		{"Number":"2","Code":"9002","Name":"乙","TradingHaltDate":"1151202","TradingHaltTime":"090000","TradingResumptionDate":"","TradingResumptionTime":""}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(halts) != 2 || halts[0].Code != "9001" || ymd(halts[0].From) != "2026-12-01" || ymd(halts[0].Until) != "2026-12-05" {
		t.Fatalf("halts = %+v", halts)
	}
	if ymd(halts[1].From) != "2026-12-02" || !halts[1].Until.IsZero() {
		t.Fatalf("9002 沒有恢復日，Until 應為零：%+v", halts[1])
	}

	// 處置期間是兩個民國年日期，中間隔著全形波浪號。
	ds, err := ParsePunish([]byte(`[
		{"Number":"1","Date":"1151130","Code":"9003","Name":"丙","DispositionPeriod":"115/12/01～115/12/12","DispositionMeasures":"第一次處置"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 1 || ds[0].Code != "9003" || ymd(ds[0].From) != "2026-12-01" || ymd(ds[0].To) != "2026-12-12" {
		t.Fatalf("ds = %+v", ds)
	}
	if _, err := ParseHalts([]byte(`[]`)); err != nil {
		t.Fatalf("沒有暫停交易的股票是正常狀況：%v", err)
	}
}

func TestParseAltered(t *testing.T) {
	got, err := ParseAltered([]byte(`[
		{"Code":"9001","Name":"甲","PeriodicCallAuctionTrading":"**"},
		{"Code":"9002","Name":"乙","PeriodicCallAuctionTrading":"  "}]`))
	if err != nil || len(got) != 2 || got[0] != "9001" || got[1] != "9002" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestParseNotice(t *testing.T) {
	got, err := ParseNotice([]byte(`[
		{"Date":"1151222","Code":"9001","Name":"甲","Exdividend":"息","CashDividend":"1.5"},
		{"Date":"1151299","Code":"","Name":"","Exdividend":"","CashDividend":""},
		{"Date":"1151223","Code":"9002","Name":"乙","Exdividend":"權","CashDividend":""}]`))
	if err != nil || len(got) != 2 || got[0].Code != "9001" || ymd(got[0].Date) != "2026-12-22" || got[1].Code != "9002" || ymd(got[1].Date) != "2026-12-23" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// 錯誤只寫代號與欄位名稱，不寫欄位值，之後公開 log 才不會洩漏原始資料。
func TestParseErrorsOmitValues(t *testing.T) {
	day := func(close string) []byte {
		return []byte(`[{"Date":"1151209","Code":"9001","Name":"虛構一","TradeVolume":"1","TradeValue":"1","OpeningPrice":"1","HighestPrice":"1","LowestPrice":"1","ClosingPrice":"` + close + `","Change":"0"}]`)
	}
	notice := []byte(`[{"Date":"1151208","Code":"9001","Exdividend":"息","StockDividendRatio":"","SubscriptionRatio":"","SubscriptionPricePerShare":"","CashDividend":"abc"}]`)
	lim := []byte(`[{"Code":"9001","TodayLimitUp":"1","TodayLimitDown":"1","TodayOpeningRefPrice":"1","PreviousDayPrice":"1","LastTradingDay":"1151207"}]`)
	for _, c := range []struct {
		name, code, field, secret string
		body                      []byte
		parse                     func([]byte) error
	}{
		{"價格不是數字", "9001", "ClosingPrice", "abc", day("abc"), func(b []byte) error { _, _, err := ParseStockDayAll(b); return err }},
		{"日期不是日期", "9001", "Date", "1159999", []byte(`[{"Date":"1159999","Code":"9001"}]`), func(b []byte) error { _, _, err := ParseStockDayAll(b); return err }},
		{"缺欄位", "9001", "ClosingPrice", "", []byte(`[{"Date":"1151209","Code":"9001","Name":"虛構一","TradeVolume":"1","TradeValue":"1","OpeningPrice":"1","HighestPrice":"1","LowestPrice":"1","Change":"0"}]`), func(b []byte) error { _, _, err := ParseStockDayAll(b); return err }},
		{"處置期間壞掉", "9003", "DispositionPeriod", "xyz", []byte(`[{"Code":"9003","DispositionPeriod":"xyz"}]`), func(b []byte) error { _, err := ParsePunish(b); return err }},
		{"融券不是整數", "9001", "融券今日餘額", "1.5x", []byte(`[{"股票代號":"9001","融券前日餘額":"1","融券今日餘額":"1.5x"}]`), func(b []byte) error { _, err := ParseMargin(b); return err }},
		{"預告表日期壞掉", "9001", "Date", "1159999", []byte(`[{"Date":"1159999","Code":"9001"}]`), func(b []byte) error { _, err := ParseNotice(b); return err }},
		{"預告表現金股利壞掉", "9001", "CashDividend", "abc", notice, func(b []byte) error { _, err := ExRights(b, lim, calendar.Holidays{}); return err }},
	} {
		err := c.parse(c.body)
		if err == nil || !strings.Contains(err.Error(), c.code) || !strings.Contains(err.Error(), c.field) {
			t.Fatalf("%s：err = %v，應含 %s 與 %s", c.name, err, c.code, c.field)
		}
		if c.secret != "" && strings.Contains(err.Error(), c.secret) {
			t.Fatalf("%s：錯誤訊息不得含欄位值：%v", c.name, err)
		}
	}
	// 不是 JSON 時，錯誤也不能帶出內容。
	if _, err := ParseAltered([]byte(`[{"Code":"9001"`)); err == nil || strings.Contains(err.Error(), "9001") {
		t.Fatalf("err = %v", err)
	}
}
