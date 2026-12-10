package backtest

import (
	"slices"
	"testing"
	"time"
)

// weekdays 產生 from 到 to（含）的所有平日，當作虛構的交易日曆。
func weekdays(from, to time.Time) []time.Time {
	var out []time.Time
	for t := from; !t.After(to); t = t.AddDate(0, 0, 1) {
		if t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
			out = append(out, t)
		}
	}
	return out
}

func ymd(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestFolds(t *testing.T) {
	cal := weekdays(ymd(2011, 1, 3), ymd(2019, 12, 31))
	const gap = 5
	folds, err := Folds(cal, ymd(2012, 5, 2), gap)
	if err != nil {
		t.Fatal(err)
	}
	// 測試窗起點 2015、2016、2017、2018 年 5 月；2019-05 那年資料不滿一年，不切。
	if len(folds) != 4 {
		t.Fatalf("got %d folds, want 4: %+v", len(folds), folds)
	}
	f := folds[0]
	if !f.Train.From.Equal(ymd(2012, 5, 2)) || !f.Test.From.Equal(ymd(2015, 5, 4)) || !f.Test.To.Equal(ymd(2016, 4, 29)) {
		t.Errorf("fold 0 = %+v", f) // 2015-05-02 是週六，順延到週一；2016-05-02 屬於下一窗
	}
	for i, f := range folds {
		a, _ := slices.BinarySearchFunc(cal, f.Train.To, time.Time.Compare)
		b, _ := slices.BinarySearchFunc(cal, f.Test.From, time.Time.Compare)
		if between := b - a - 1; between != gap {
			t.Errorf("fold %d: %d sessions between train and test, want %d", i, between, gap)
		}
		if i > 0 {
			p, _ := slices.BinarySearchFunc(cal, folds[i-1].Test.To, time.Time.Compare)
			if p+1 != b {
				t.Errorf("fold %d test starts %s, not right after fold %d ends %s", i, f.Test.From, i-1, folds[i-1].Test.To)
			}
		}
	}
	if _, err := Folds(cal, ymd(2012, 5, 2), 0); err == nil {
		t.Error("gap 0 accepted")
	}
}

// 空窗要和引擎對得上：訓練窗最後一天開盤買進、最長持有期 = gap，
// 強制出場的賣出日必須早於測試窗第一天。
func TestFoldGapCoversMaxHold(t *testing.T) {
	cal := weekdays(ymd(2012, 5, 1), ymd(2016, 6, 30))
	const gap = 5
	folds, err := Folds(cal, ymd(2012, 5, 2), gap)
	if err != nil || len(folds) != 1 {
		t.Fatalf("folds = %+v, %v", folds, err)
	}
	last, _ := slices.BinarySearchFunc(cal, folds[0].Train.To, time.Time.Compare)
	var bars []Bar
	for _, dt := range cal {
		bars = append(bars, Bar{Date: dt, Code: "A", Open: d("10"), Close: d("10"), LimitUp: d("11"), LimitDown: d("9")})
	}
	c := DefaultConfig()
	c.MaxHold = gap
	res := mustRun(t, Data{Days: cal, Bars: bars}, scripted{buy: map[int][]string{last - 1: {"A"}}}, c)
	if len(res.Trades) != 1 || !res.Trades[0].EntryDate.Equal(folds[0].Train.To) {
		t.Fatalf("trades = %+v, want one entry on %s", res.Trades, folds[0].Train.To)
	}
	if exit := res.Trades[0].ExitDate; !exit.Before(folds[0].Test.From) {
		t.Errorf("forced exit %s is not before test start %s", exit, folds[0].Test.From)
	}
}

// lookback 在每天收盤看前一天的 bar，收盤價上漲就買。
type lookback struct{}

func (lookback) Entries(v *View) ([]string, error) {
	today, err := v.Bar("A", v.Today())
	if err != nil {
		return nil, err
	}
	prev, err := v.Bar("A", v.Today()-1)
	if err != nil {
		return nil, err
	}
	if today.Close.GreaterThan(prev.Close) {
		return []string{"A"}, nil
	}
	return nil, nil
}

func (lookback) Exit(*View, Position) (bool, error) { return false, nil }

func TestRunWindow(t *testing.T) {
	// 第 0～9 天；窗是第 4～7 天。第 3 天收盤上漲（窗外訊號），第 4 天收盤也上漲。
	bars := flat(10, "A", "10")
	bars = set(bars, bar(3, "A", "10", "11"))
	bars = set(bars, bar(4, "A", "11", "12"))
	m, err := NewMarket(Data{Days: days(10), Bars: bars})
	if err != nil {
		t.Fatal(err)
	}
	res, err := RunWindow(m, lookback{}, DefaultConfig(), Window{day(4), day(7)})
	if err != nil {
		t.Fatal(err) // 窗的第一天回看第 3 天不能算偷看
	}
	if len(res.Equity) != 4 {
		t.Errorf("equity has %d days, want 4", len(res.Equity))
	}
	// 第 3 天的訊號在窗外，不下單；第 4 天的訊號在第 5 天開盤成交。
	if len(res.Open) != 1 || !res.Open[0].EntryDate.Equal(day(5)) {
		t.Errorf("open = %+v, want one position entered %s", res.Open, day(5))
	}
	if _, err := RunWindow(m, lookback{}, DefaultConfig(), Window{day(20), day(30)}); err == nil {
		t.Error("window with no trading day accepted")
	}
}
