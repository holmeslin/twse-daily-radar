package daily

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/finmind"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，代號與數值為虛構。9001 收盤固定 50、9002 固定 20，
// 參考價等於前一日收盤，所以前向段不該偵測到任何公司行動。

var closes = map[string]string{"9001": "50", "9002": "20"}

func roc(d time.Time) string { return fmt.Sprintf("%d%s", d.Year()-1911, d.Format("0102")) }

// fixture 在暫存目錄建一個私有庫：hist 是各檔 FinMind 歷史的日期，snaps 是快照日（每天一次）。
type fixture struct {
	t                                  *testing.T
	root, official, finmind, status, h string
}

func newFixture(t *testing.T) fixture {
	dir := t.TempDir()
	return fixture{t, dir, filepath.Join(dir, "manifest.jsonl"), filepath.Join(dir, "manifest-finmind.jsonl"),
		filepath.Join(dir, "status", "sources.json"), filepath.Join(dir, "holidays.txt")}
}

func (f fixture) put(manifest, root, source, url, body string, at time.Time) {
	f.t.Helper()
	if _, _, err := rawstore.Put(root, manifest, source, url, []byte(body), at); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) hist(code string, dates ...string) { f.histVol(code, 100, dates...) }

// histVol 同 hist，成交股數為 vol。
func (f fixture) histVol(code string, vol int, dates ...string) {
	var rows []string
	for _, d := range dates {
		c := closes[code]
		rows = append(rows, fmt.Sprintf(`{"date":%q,"stock_id":%q,"Trading_Volume":%d,"Trading_money":1000,"open":%s,"max":%s,"min":%s,"close":%s,"spread":0}`, d, code, vol, c, c, c, c))
	}
	ds := finmind.DatasetPrice
	f.put(f.finmind, f.root, "finmind/"+ds, finmind.URL(ds, code, "", ""), `{"msg":"success","status":200,"data":[`+strings.Join(rows, ",")+`]}`, at("2026-12-16", 20, 0))
}

func (f fixture) openapi(source, body string, when time.Time) {
	f.put(f.official, filepath.Join(f.root, "openapi"), source, "https://example.invalid/"+source, body, when)
}

// snapshot 模擬 date 當天下午的一次快照：日成交、漲跌停表（推定為 prev 的下一個交易日）、融券。
// ref 非空時是 9001 的開盤參考價，否則參考價等於收盤。
func (f fixture) snapshot(date, prev string, ref ...string) {
	d, p := day(date), day(prev)
	var sda, lim, mar []string
	for _, code := range []string{"9001", "9002"} {
		c, r := closes[code], closes[code]
		if code == "9001" && len(ref) > 0 {
			r = ref[0]
		}
		sda = append(sda, fmt.Sprintf(`{"Date":%q,"Code":%q,"Name":%q,"TradeVolume":"100","TradeValue":"1000","OpeningPrice":%q,"HighestPrice":%q,"LowestPrice":%q,"ClosingPrice":%q,"Change":"0"}`, roc(d), code, code+"於"+date, c, c, c, c))
		lim = append(lim, fmt.Sprintf(`{"Code":%q,"TodayLimitUp":"99","TodayLimitDown":"1","TodayOpeningRefPrice":%q,"PreviousDayPrice":%q,"LastTradingDay":%q}`, code, r, c, roc(p)))
		mar = append(mar, fmt.Sprintf(`{"股票代號":%q,"融券前日餘額":"3","融券今日餘額":"3"}`, code))
	}
	arr := func(rs []string) string { return "[" + strings.Join(rs, ",") + "]" }
	f.openapi(srcDayAll, arr(sda), d.Add(14*time.Hour))
	f.openapi(srcLimits, arr(lim), d.Add(14*time.Hour+time.Minute))
	f.openapi(srcMargin, arr(mar), d.Add(14*time.Hour+2*time.Minute))
}

// lists 放上市清單、暫停交易、處置、變更交易、除權息預告各一版。
func (f fixture) lists(when time.Time) {
	for _, x := range []struct{ source, url, body string }{
		{"twse_newlisting", urlNewlisting, `[]`},
		{"twse_delisted", urlDelisted, `[]`},
		{"twse_companies", urlCompanies, `[{"公司代號":"9001","上市日期":"20000101"},{"公司代號":"9002","上市日期":"20000101"}]`},
	} {
		f.put(f.official, filepath.Join(f.root, "openapi"), x.source, x.url, x.body, when)
	}
	f.openapi(srcHalt, `[{"Code":"9002","TradingHaltDate":"1151218","TradingResumptionDate":""}]`, when)
	f.openapi(srcPunish, `[]`, when)
	f.openapi(srcAltered, `[{"Code":"9001"}]`, when)
	f.openapi(srcNotice, `[{"Date":"1151218","Code":"9001"}]`, when)
}

// notice 另放一版除權息預告：code 在 date 有事件。
func (f fixture) notice(code, date string, when time.Time) {
	f.openapi(srcNotice, fmt.Sprintf(`[{"Date":%q,"Code":%q}]`, roc(day(date)), code), when)
}

func (f fixture) load() Market {
	f.t.Helper()
	// 休市日檔不存在，只扣週末。
	m, err := Load(f.root, f.official, f.finmind, f.h, f.status)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func TestLoadFromFixtureStore(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-14", "2026-12-15", "2026-12-16")
	f.hist("9002", "2026-12-14", "2026-12-15", "2026-12-16")
	// 9001 有一筆除息日落在前向段的股利政策：前向段的公司行動由偵測負責，不能再調整一次。
	ds := finmind.DatasetDividend
	f.put(f.finmind, f.root, "finmind/"+ds, finmind.URL(ds, "9001", "", ""),
		`{"status":200,"data":[{"stock_id":"9001","StockEarningsDistribution":0,"StockStatutorySurplus":0,"StockExDividendTradingDate":"","CashEarningsDistribution":1,"CashStatutorySurplus":0,"CashExDividendTradingDate":"2026-12-18"}]}`,
		at("2026-12-16", 20, 0))
	f.snapshot("2026-12-17", "2026-12-16")
	f.snapshot("2026-12-18", "2026-12-17")
	f.lists(at("2026-12-18", 14, 3))
	if err := rawstore.UpdateStatus(f.status, srcDayAll, at("2026-12-18", 14, 0), true, true, ""); err != nil {
		t.Fatal(err)
	}

	m := f.load()
	if !m.LastDay.Equal(day("2026-12-18")) || len(m.Gaps) != 0 || len(m.Series) != 2 {
		t.Fatalf("LastDay=%v Gaps=%v Series=%d", m.LastDay, m.Gaps, len(m.Series))
	}
	for code, s := range m.Series {
		if len(s.Dates) != 5 || len(s.Events) != 0 || len(s.Untrusted) != 0 {
			t.Fatalf("%s：%d 筆、事件 %v、不可信 %v", code, len(s.Dates), s.Events, s.Untrusted)
		}
		for i := range s.Close {
			if !s.AdjClose[i].Equal(s.Close[i]) {
				t.Fatalf("%s %v：還原價不該調整", code, s.Dates[i])
			}
		}
	}
	if len(m.Halts) != 1 || m.Halts[0].Code != "9002" || len(m.Disposals) != 0 || !slices.Equal(m.Altered, []string{"9001"}) {
		t.Fatalf("Halts=%v Disposals=%v Altered=%v", m.Halts, m.Disposals, m.Altered)
	}
	if !m.Status[srcDayAll].LastSuccess.Equal(at("2026-12-18", 14, 0)) {
		t.Fatalf("Status=%v", m.Status)
	}
	// 名稱與漲跌停表都取最後一天（12-18）那一份。
	if m.Names["9001"] != "9001於2026-12-18" || m.Names["9002"] != "9002於2026-12-18" {
		t.Fatalf("Names=%v", m.Names)
	}
	if l, ok := m.LastLimits["9001"]; !ok || !l.Down.Equal(decimal.NewFromInt(1)) || !l.Up.Equal(decimal.NewFromInt(99)) {
		t.Fatalf("LastLimits=%v", m.LastLimits)
	}
	if len(m.Periods) != 2 {
		t.Fatalf("Periods=%v", m.Periods)
	}
}

// 最後一天沒有漲跌停表（只有日成交）：LastLimits 為 nil，不拿前一天的表代替。
func TestLoadNoLimitsOnLastDay(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-14", "2026-12-15", "2026-12-16")
	f.hist("9002", "2026-12-14", "2026-12-15", "2026-12-16")
	f.snapshot("2026-12-17", "2026-12-16")
	f.openapi(srcDayAll, string(sdaBody(roc(day("2026-12-18")), "9001", "50", "9002", "20")), at("2026-12-18", 14, 0))
	f.lists(at("2026-12-18", 14, 3))

	m := f.load()
	if !m.LastDay.Equal(day("2026-12-18")) || m.LastLimits != nil {
		t.Fatalf("LastDay=%v LastLimits=%v", m.LastDay, m.LastLimits)
	}
	if m.Names["9001"] != "虛構9001" {
		t.Fatalf("Names=%v", m.Names)
	}
}

// 9002 的 FinMind 歷史比別檔早一天結束：那一天對 9002 是缺日，第一個快照日不偵測；
// 預告表那一天沒有 9002，不列為不可信。全市場的缺日清單不受影響。
func TestLoadPerCodeHistoryGap(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-14", "2026-12-15", "2026-12-16")
	f.hist("9002", "2026-12-14", "2026-12-15")
	f.snapshot("2026-12-17", "2026-12-16")
	f.snapshot("2026-12-18", "2026-12-17")
	f.lists(at("2026-12-18", 14, 3))

	m := f.load()
	if len(m.Gaps) != 0 {
		t.Fatalf("Gaps=%v", m.Gaps)
	}
	if s := m.Series["9001"]; len(s.Untrusted) != 0 {
		t.Fatalf("9001 不可信 %v", s.Untrusted)
	}
	s := m.Series["9002"]
	if len(s.Dates) != 4 || len(s.Events) != 0 || len(s.Untrusted) != 0 {
		t.Fatalf("9002：%d 筆、事件 %v、不可信 %v", len(s.Dates), s.Events, s.Untrusted)
	}
	if !slices.Equal(s.Gaps, []time.Time{day("2026-12-16")}) || len(m.Series["9001"].Gaps) != 0 {
		t.Fatalf("逐檔缺日：9002 %v，9001 %v", s.Gaps, m.Series["9001"].Gaps)
	}

	// 預告表在缺日那天有 9002：缺日後第一個有成交的日子列為不可信，9001 不受影響。
	f.notice("9002", "2026-12-16", at("2026-12-18", 15, 0))
	m = f.load()
	if s := m.Series["9002"]; !slices.Equal(s.Untrusted, []time.Time{day("2026-12-17")}) {
		t.Fatalf("9002 不可信 %v", s.Untrusted)
	}
	if s := m.Series["9001"]; len(s.Untrusted) != 0 {
		t.Fatalf("9001 不可信 %v", s.Untrusted)
	}
}

// FinMind 最後一天與第一個快照日之間缺一天，而且沒有隔天的漲跌停表可補：列入 Gaps。
func TestLoadGapBeforeFirstSnapshot(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-11", "2026-12-14")
	f.hist("9002", "2026-12-11", "2026-12-14")
	f.snapshot("2026-12-16", "2026-12-14") // 前一晚漏抓：漲跌停表推定的是 12-15，對不上 12-16
	f.snapshot("2026-12-17", "2026-12-16")
	f.lists(at("2026-12-17", 14, 3))

	m := f.load()
	if !slices.Equal(m.Gaps, []time.Time{day("2026-12-15")}) {
		t.Fatalf("Gaps=%v", m.Gaps)
	}
	for code, s := range m.Series {
		if len(s.Events) != 0 || len(s.Untrusted) != 0 {
			t.Fatalf("%s：事件 %v、不可信 %v", code, s.Events, s.Untrusted)
		}
	}

	// 預告表在漏掉的那天有 9001：只有 9001 列為不可信。
	f.notice("9001", "2026-12-15", at("2026-12-17", 15, 0))
	m = f.load()
	if s := m.Series["9001"]; !slices.Equal(s.Untrusted, []time.Time{day("2026-12-16")}) {
		t.Fatalf("9001 不可信 %v", s.Untrusted)
	}
	if s := m.Series["9002"]; len(s.Untrusted) != 0 {
		t.Fatalf("9002 不可信 %v", s.Untrusted)
	}
}

// 第一個快照日 12-16 的漲跌停表補回 12-15 的 Partial：FirstSnapshot 是 12-16，不是 Partial 那天。
func TestLoadFirstSnapshot(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-11", "2026-12-14")
	f.hist("9002", "2026-12-11", "2026-12-14")
	f.snapshot("2026-12-16", "2026-12-15")
	f.snapshot("2026-12-17", "2026-12-16")
	f.lists(at("2026-12-17", 14, 3))

	m := f.load()
	if s := m.Series["9001"]; !slices.Equal(s.Partial, []bool{false, false, true, false, false}) {
		t.Fatalf("Partial %v", s.Partial)
	}
	if !m.FirstSnapshot.Equal(day("2026-12-16")) {
		t.Fatalf("FirstSnapshot=%v", m.FirstSnapshot)
	}
}

// 快照漏了 12-16，隔天的漲跌停表補回 Partial：預告表在那天有 9001 時，只有 9001 的 Partial 那天不可信。
func TestLoadPartialNoticed(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-14", "2026-12-15")
	f.hist("9002", "2026-12-14", "2026-12-15")
	f.snapshot("2026-12-15", "2026-12-14")
	f.snapshot("2026-12-17", "2026-12-16")
	f.lists(at("2026-12-17", 14, 3))

	m := f.load()
	for code, s := range m.Series {
		if !slices.Equal(s.Partial, []bool{false, false, true, false}) || len(s.Untrusted) != 0 {
			t.Fatalf("%s：Partial %v、不可信 %v", code, s.Partial, s.Untrusted)
		}
	}
	f.notice("9001", "2026-12-16", at("2026-12-17", 15, 0))
	m = f.load()
	if s := m.Series["9001"]; !slices.Equal(s.Untrusted, []time.Time{day("2026-12-16")}) {
		t.Fatalf("9001 不可信 %v", s.Untrusted)
	}
	if s := m.Series["9002"]; len(s.Untrusted) != 0 {
		t.Fatalf("9002 不可信 %v", s.Untrusted)
	}
}

// 9002 的歷史到 12-15，9001 到 12-17；快照漏了 12-16，隔天的漲跌停表也對不上，沒有 Partial。
// FinMind 最新一天（12-17）之前的缺日，對歷史較短的 9002 仍是缺日。
func TestLoadGapInsideSnapshots(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17")
	f.hist("9002", "2026-12-14", "2026-12-15")
	f.snapshot("2026-12-15", "2026-12-14")
	f.snapshot("2026-12-17", "2026-12-15")
	f.snapshot("2026-12-18", "2026-12-17")
	f.lists(at("2026-12-18", 14, 3))

	m := f.load()
	if !slices.Equal(m.Gaps, []time.Time{day("2026-12-16")}) {
		t.Fatalf("Gaps=%v", m.Gaps)
	}
	if s := m.Series["9001"]; len(s.Untrusted) != 0 || len(s.Dates) != 5 {
		t.Fatalf("9001：%d 筆、不可信 %v", len(s.Dates), s.Untrusted)
	}
	if s := m.Series["9002"]; len(s.Events) != 0 || len(s.Untrusted) != 0 {
		t.Fatalf("9002：事件 %v、不可信 %v", s.Events, s.Untrusted)
	}
}

// 9001 在 12-18 的參考價低於前收，預告表有這一天：偵測到的公司行動標為除權息。
func TestLoadNoticedEvent(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-14", "2026-12-15", "2026-12-16")
	f.hist("9002", "2026-12-14", "2026-12-15", "2026-12-16")
	f.snapshot("2026-12-17", "2026-12-16")
	f.snapshot("2026-12-18", "2026-12-17", "49")
	f.lists(at("2026-12-18", 14, 3))

	m := f.load()
	es := m.Series["9001"].Events
	if len(es) != 1 || !es[0].ExDate.Equal(day("2026-12-18")) || es[0].Kind != KindExRight {
		t.Fatalf("事件 %+v", es)
	}
	if len(m.Series["9002"].Events) != 0 {
		t.Fatalf("9002 不該有事件：%+v", m.Series["9002"].Events)
	}
}

// 重疊日超過 5% 的股票成交股數不同：可能是單位改變，Load 回傳只含日期與比例的錯誤。
func TestLoadVolumeMismatchThreshold(t *testing.T) {
	f := newFixture(t)
	f.hist("9001", "2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17")
	f.histVol("9002", 90, "2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17")
	f.snapshot("2026-12-17", "2026-12-16")
	f.snapshot("2026-12-18", "2026-12-17")
	f.lists(at("2026-12-18", 14, 3))

	_, err := Load(f.root, f.official, f.finmind, f.h, f.status)
	if err == nil || err.Error() != "2026-12-17：歷史與每日快照成交股數不同的比例 50.0%，超過 5%" {
		t.Fatalf("err = %v", err)
	}
}
