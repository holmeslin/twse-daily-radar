package daily

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/bars"
	"github.com/holmeslin/twse-daily-radar/internal/official"
)

// hist3 是虛構的三天 FinMind 歷史。
func hist3() []bars.Price {
	return []bars.Price{
		{Date: day("2026-03-02"), Code: "9001", Close: dec("50"), High: dec("51"), Volume: 1000, Value: 50000},
		{Date: day("2026-03-03"), Code: "9001", Close: dec("51"), High: dec("52"), Volume: 2000, Value: 102000},
		{Date: day("2026-03-04"), Code: "9001", Close: dec("52"), High: dec("53"), Volume: 3000, Value: 156000},
	}
}

// fwd 是虛構的一天快照，9001 一列；ref 非空時附漲跌停表的參考價。
func fwd(date, close, change, ref string, vol int64) Day {
	d := Day{Date: day(date), Rows: map[string]official.DayRow{
		"9001": {Code: "9001", Close: dec(close), High: dec(close), Change: dec(change), Volume: vol, Value: vol * 10},
	}, Short: map[string]int64{"9001": 7}}
	if ref != "" {
		d.Limits = map[string]official.LimitRow{"9001": {Code: "9001", Ref: dec(ref)}}
	}
	return d
}

func never(string, time.Time) bool { return false }

// on 回報預告表只有 dates 這幾天有事件。
func on(dates ...string) func(string, time.Time) bool {
	return func(_ string, d time.Time) bool { return slices.Contains(dates, d.Format(time.DateOnly)) }
}

func TestSpliceJoins(t *testing.T) {
	short := map[time.Time]int64{day("2026-03-02"): 5}
	days := []Day{
		fwd("2026-03-04", "52", "1", "", 3000), // 和歷史重疊，相同
		fwd("2026-03-05", "53", "1", "", 4000),
		fwd("2026-03-06", "54", "1", "", 5000),
	}
	s, err := Splice("9001", hist3(), nil, short, days, nil, never)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Dates) != 5 || len(s.Close) != 5 || len(s.AdjClose) != 5 || len(s.Short) != 5 || len(s.ShortOK) != 5 {
		t.Fatalf("筆數不對：%+v", s)
	}
	for i := 1; i < len(s.Dates); i++ {
		if !s.Dates[i].After(s.Dates[i-1]) {
			t.Fatalf("日期沒有遞增：%v", s.Dates)
		}
	}
	if !s.Dates[3].Equal(day("2026-03-05")) || s.Volume[3] != 4000 || s.Value[3] != 40000 || !s.Close[4].Equal(dec("54")) {
		t.Fatalf("前向段不對：%+v", s)
	}
	if !s.ShortOK[0] || s.Short[0] != 5 || s.ShortOK[1] || !s.ShortOK[3] || s.Short[3] != 7 {
		t.Fatalf("融券不對：%v %v", s.Short, s.ShortOK)
	}
	if len(s.Events) != 0 || len(s.Untrusted) != 0 {
		t.Fatalf("不該有事件：%+v", s)
	}
}

// 重疊日成交股數不同：不回傳錯誤，記下日子，改用快照的值。
func TestSpliceOverlapVolumeMismatch(t *testing.T) {
	days := []Day{fwd("2026-03-04", "52", "1", "", 3500)}
	s, err := Splice("9001", hist3(), nil, nil, days, nil, never)
	if err != nil {
		t.Fatal(err)
	}
	if s.Volume[2] != 3500 || s.Value[2] != 35000 || !s.ShortOK[2] || s.Short[2] != 7 {
		t.Fatalf("重疊日應改用快照的值：%v %v %v", s.Volume, s.Value, s.Short)
	}
	if !slices.Equal(s.VolumeChecked, []time.Time{day("2026-03-04")}) || !slices.Equal(s.VolumeMismatch, []time.Time{day("2026-03-04")}) {
		t.Fatalf("checked %v mismatch %v", s.VolumeChecked, s.VolumeMismatch)
	}
}

// 重疊日收盤不同仍是錯誤：可能是價格單位或還原方式不同。
func TestSpliceOverlapCloseMismatch(t *testing.T) {
	days := []Day{fwd("2026-03-04", "53", "1", "", 3000)}
	_, err := Splice("9001", hist3(), nil, nil, days, nil, never)
	// 完整比對訊息，確定不含任何收盤價。
	if err == nil || err.Error() != "9001 2026-03-04: 歷史與每日快照的 Close 不同" {
		t.Fatalf("err = %v", err)
	}
}

func TestSpliceForwardEvent(t *testing.T) {
	days := []Day{
		fwd("2026-03-05", "53", "1", "", 4000),
		fwd("2026-03-06", "52", "1", "51", 5000), // 虛構除息：參考價 51，前收 53
	}
	noticed := func(code string, d time.Time) bool { return code == "9001" && d.Equal(day("2026-03-06")) }
	s, err := Splice("9001", hist3(), nil, nil, days, nil, noticed)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Events) != 1 || s.Events[0].Kind != KindExRight || !s.Events[0].ExDate.Equal(day("2026-03-06")) {
		t.Fatalf("事件：%+v", s.Events)
	}
	// 除息日的還原收盤 ÷ 前一日 = 52/51，反映的是含息報酬而不是帳面跌價。
	got := s.AdjClose[4].Div(s.AdjClose[3]).Round(8)
	if want := dec("52").Div(dec("51")).Round(8); !got.Equal(want) {
		t.Fatalf("還原比值 %s，應為 %s", got, want)
	}
	if len(s.Untrusted) != 0 {
		t.Fatalf("前一日不是缺日，不該列入 Untrusted：%v", s.Untrusted)
	}
}

func TestSpliceUntrustedAfterGap(t *testing.T) {
	gap := Day{Date: day("2026-03-05"), Partial: true, Rows: map[string]official.DayRow{"9001": {Code: "9001", Close: dec("53")}}}
	days := []Day{gap, fwd("2026-03-06", "52", "1", "51", 5000)}
	s, err := Splice("9001", hist3(), nil, nil, days, []time.Time{day("2026-03-05")}, never)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Events) != 1 || s.Events[0].Kind != KindImplied {
		t.Fatalf("事件：%+v", s.Events)
	}
	// 預告表沒有 Partial 那天：不列入 Untrusted。
	if len(s.Untrusted) != 0 {
		t.Fatalf("Untrusted：%v", s.Untrusted)
	}
	if want := []bool{false, false, false, true, false}; !slices.Equal(s.Partial, want) {
		t.Fatalf("Partial：%v", s.Partial)
	}
	// 預告表有 Partial 那天：Partial 那天本身列入。
	s, err = Splice("9001", hist3(), nil, nil, days, []time.Time{day("2026-03-05")}, on("2026-03-05"))
	if err != nil || !slices.Equal(s.Untrusted, []time.Time{day("2026-03-05")}) {
		t.Fatalf("Untrusted：%v，err %v", s.Untrusted, err)
	}
}

// 缺日沒有任何 Day：隔天的一般漲跌（參考價 = 缺日收盤）不能當成公司行動。
func TestSpliceNoDetectAfterMissingDay(t *testing.T) {
	days := []Day{
		fwd("2026-03-05", "53", "1", "", 4000),
		fwd("2026-03-09", "56", "1", "55", 5000), // 03-06 缺日，當天收在 55
		fwd("2026-03-10", "57", "1", "", 6000),
	}
	gaps := []time.Time{day("2026-03-06")}
	s, err := Splice("9001", hist3(), nil, nil, days, gaps, never)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Events) != 0 {
		t.Fatalf("缺日後不該偵測事件：%+v", s.Events)
	}
	if len(s.Untrusted) != 0 {
		t.Fatalf("預告表沒有缺日那天，不該列入 Untrusted：%v", s.Untrusted)
	}
	// 預告表的事件落在缺日或缺日後第一個有成交的日子：那個有成交的日子列入。
	for _, d := range []string{"2026-03-06", "2026-03-09"} {
		s, err = Splice("9001", hist3(), nil, nil, days, gaps, on(d))
		if err != nil || len(s.Events) != 0 || !slices.Equal(s.Untrusted, []time.Time{day("2026-03-09")}) {
			t.Fatalf("預告 %s：Events %+v，Untrusted %v，err %v", d, s.Events, s.Untrusted, err)
		}
	}
	// 預告表的事件在序列上一筆（03-05）當天或之前：不算。
	s, err = Splice("9001", hist3(), nil, nil, days, gaps, on("2026-03-05"))
	if err != nil || len(s.Untrusted) != 0 {
		t.Fatalf("Untrusted %v，err %v", s.Untrusted, err)
	}
}

// FinMind 最後一天與第一個快照日之間的缺日，同樣不偵測。
func TestSpliceNoDetectAcrossHistoryGap(t *testing.T) {
	days := []Day{fwd("2026-03-06", "56", "1", "55", 5000)}
	s, err := Splice("9001", hist3(), nil, nil, days, []time.Time{day("2026-03-05")}, never)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Events) != 0 || len(s.Untrusted) != 0 {
		t.Fatalf("Events %+v，Untrusted %v", s.Events, s.Untrusted)
	}
	s, err = Splice("9001", hist3(), nil, nil, days, []time.Time{day("2026-03-05")}, on("2026-03-05"))
	if err != nil || len(s.Events) != 0 || !slices.Equal(s.Untrusted, []time.Time{day("2026-03-06")}) {
		t.Fatalf("Events %+v，Untrusted %v，err %v", s.Events, s.Untrusted, err)
	}
}

// 沒有 FinMind 歷史、第一個快照日之前就有缺日：預告表的範圍從最早的缺日算起。
func TestSpliceNoticedWithoutHistory(t *testing.T) {
	days := []Day{fwd("2026-03-06", "56", "1", "55", 5000)}
	gaps := []time.Time{day("2026-03-05")}
	s, err := Splice("9001", nil, nil, nil, days, gaps, on("2026-03-05"))
	if err != nil || len(s.Events) != 0 || !slices.Equal(s.Untrusted, []time.Time{day("2026-03-06")}) {
		t.Fatalf("Events %+v，Untrusted %v，err %v", s.Events, s.Untrusted, err)
	}
	s, err = Splice("9001", nil, nil, nil, days, gaps, never)
	if err != nil || len(s.Untrusted) != 0 {
		t.Fatalf("Untrusted %v，err %v", s.Untrusted, err)
	}
}

func TestParseFinMindShort(t *testing.T) {
	body := []byte(`{"msg":"success","status":200,"data":[
		{"date":"2026-03-02","stock_id":"9001","ShortSaleTodayBalance":12,"ShortSaleYesterdayBalance":10},
		{"date":"2026-03-03","stock_id":"9001","ShortSaleTodayBalance":15,"ShortSaleYesterdayBalance":12}]}`)
	m, err := ParseFinMindShort(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m[day("2026-03-02")] != 12 || m[day("2026-03-03")] != 15 {
		t.Fatalf("got %v", m)
	}
}

// 缺日之後先遇到沒有成交的日子：旗標不能被它清掉，下一個有成交的日子仍不偵測。
func TestSpliceNoTradeAfterGapKeepsFlag(t *testing.T) {
	days := []Day{
		fwd("2026-03-06", "0", "0", "", 0), // 03-05 缺日，03-06 沒有成交
		fwd("2026-03-09", "56", "1", "55", 5000),
	}
	gaps := []time.Time{day("2026-03-05")}
	s, err := Splice("9001", hist3(), nil, nil, days, gaps, never)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Events) != 0 || len(s.Untrusted) != 0 {
		t.Fatalf("Events %+v，Untrusted %v", s.Events, s.Untrusted)
	}
	// 預告表的範圍從缺日前序列的最後一筆算起，不從中間沒有成交的 03-06 算起。
	s, err = Splice("9001", hist3(), nil, nil, days, gaps, on("2026-03-05"))
	if err != nil || len(s.Events) != 0 || !slices.Equal(s.Untrusted, []time.Time{day("2026-03-09")}) {
		t.Fatalf("Events %+v，Untrusted %v，err %v", s.Events, s.Untrusted, err)
	}
}

// Splice 保留交給它的缺日。
func TestSpliceKeepsGaps(t *testing.T) {
	gaps := []time.Time{day("2026-03-05")}
	s, err := Splice("9001", hist3(), nil, nil, []Day{fwd("2026-03-06", "56", "1", "55", 5000)}, gaps, never)
	if err != nil || !slices.Equal(s.Gaps, gaps) {
		t.Fatalf("Gaps=%v err=%v", s.Gaps, err)
	}
}

// 解析錯誤不帶出欄位值。
func TestParseFinMindShortErrorOmitsValue(t *testing.T) {
	_, err := ParseFinMindShort([]byte(`{"data":[{"date":"2026-03-02","ShortSaleTodayBalance":98765.5}]}`))
	if err == nil || strings.Contains(err.Error(), "98765") || !strings.Contains(err.Error(), "ShortSaleTodayBalance") {
		t.Fatalf("err = %v", err)
	}
	_, err = ParseFinMindShort([]byte(`{"data":[{"date":"2026-13-99","ShortSaleTodayBalance":1}]}`))
	if err == nil || strings.Contains(err.Error(), "2026-13-99") {
		t.Fatalf("err = %v", err)
	}
}

// limitsWith 給某一天 9001 的漲跌停表列附上前一日價格。
func limitsWith(d Day, ref, prevClose string) Day {
	d.Limits = map[string]official.LimitRow{"9001": {Code: "9001", Ref: dec(ref), PrevClose: dec(prevClose)}}
	return d
}

// 前一個交易日沒有成交，序列的前收停在更早的 52；漲跌停表的前一日價格等於參考價，不是公司行動。
func TestSpliceUsesLimitPrevClose(t *testing.T) {
	days := []Day{
		fwd("2026-03-05", "0", "0", "", 0),
		limitsWith(fwd("2026-03-06", "55", "0", "", 5000), "55", "55"),
	}
	s, err := Splice("9001", hist3(), nil, nil, days, nil, never)
	if err != nil || len(s.Events) != 0 {
		t.Fatalf("Events %+v，err %v", s.Events, err)
	}

	// 漲跌停表的前一日價格與參考價相差一個 tick 以上：事件比例用表上的兩個價格。
	days[1] = limitsWith(fwd("2026-03-06", "50", "0", "", 5000), "50", "55")
	s, err = Splice("9001", hist3(), nil, nil, days, nil, never)
	if err != nil || len(s.Events) != 1 || !s.Events[0].Ratio.Equal(dec("55").DivRound(dec("50"), 16)) {
		t.Fatalf("Events %+v，err %v", s.Events, err)
	}
}

// 沒有漲跌停表的前一日價格、前一個交易日也沒有成交：前收不可靠，不偵測。
func TestSpliceSkipsAfterNoTradeWithoutLimits(t *testing.T) {
	days := []Day{
		fwd("2026-03-05", "0", "0", "", 0),
		fwd("2026-03-06", "55", "1", "", 5000), // 參考價 54，與更早的 52 相差兩元
	}
	s, err := Splice("9001", hist3(), nil, nil, days, nil, never)
	if err != nil || len(s.Events) != 0 || len(s.Untrusted) != 0 {
		t.Fatalf("Events %+v，Untrusted %v，err %v", s.Events, s.Untrusted, err)
	}
	// 有漲跌停表列，但前一日價格是空的（前一個時段沒有成交時就是如此）：同樣不偵測。
	days[1] = limitsWith(fwd("2026-03-06", "55", "1", "", 5000), "54", "0")
	s, err = Splice("9001", hist3(), nil, nil, days, nil, never)
	if err != nil || len(s.Events) != 0 {
		t.Fatalf("Events %+v，err %v", s.Events, err)
	}
}

// 缺日前後這一檔有一天不在日成交表上（暫停交易，減資、分割常伴隨暫停）：缺日後第一個有成交的日子列入 Untrusted。
func TestSpliceAbsentAroundGapUntrusted(t *testing.T) {
	absent := Day{Date: day("2026-03-06"), Rows: map[string]official.DayRow{}}
	for _, c := range []struct {
		name string
		days []Day
		gaps []time.Time
		want []time.Time
	}{
		// 03-06 不在表上、03-09 整天缺日：03-10 不可信。
		{"暫停後缺日", []Day{fwd("2026-03-05", "53", "1", "", 4000), absent, fwd("2026-03-10", "56", "1", "", 5000)},
			[]time.Time{day("2026-03-09")}, []time.Time{day("2026-03-10")}},
		// 03-05 整天缺日、03-06 不在表上：03-09 不可信。
		{"缺日後暫停", []Day{absent, fwd("2026-03-09", "56", "1", "", 5000)},
			[]time.Time{day("2026-03-05")}, []time.Time{day("2026-03-09")}},
		// 03-06 不在表上，之後 03-09 照常成交；03-10 整天缺日，03-11 照常：暫停在缺日前序列最後一筆之前，不算。
		{"暫停早於缺日", []Day{absent, fwd("2026-03-09", "53", "1", "", 4000), fwd("2026-03-11", "56", "1", "", 5000)},
			[]time.Time{day("2026-03-10")}, nil},
		// 整天缺日，這一檔照常成交、預告表沒有：不列入。
		{"缺日照常成交", []Day{fwd("2026-03-05", "53", "1", "", 4000), fwd("2026-03-09", "56", "1", "", 5000)},
			[]time.Time{day("2026-03-06")}, nil},
	} {
		s, err := Splice("9001", hist3(), nil, nil, c.days, c.gaps, never)
		if err != nil || !slices.Equal(s.Untrusted, c.want) {
			t.Errorf("%s：Untrusted %v，要 %v，err %v", c.name, s.Untrusted, c.want, err)
		}
	}
}

// 新上市的股票在第一筆之前都不在表上，不能因此在缺日後列入 Untrusted。
func TestSpliceNewListingAfterGapTrusted(t *testing.T) {
	days := []Day{{Date: day("2026-03-05"), Rows: map[string]official.DayRow{}}, fwd("2026-03-09", "56", "1", "", 5000)}
	s, err := Splice("9001", nil, nil, nil, days, []time.Time{day("2026-03-06")}, never)
	if err != nil || len(s.Untrusted) != 0 {
		t.Fatalf("Untrusted %v，err %v", s.Untrusted, err)
	}
}
