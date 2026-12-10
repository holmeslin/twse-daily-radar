package daily

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
)

// 測試資料一律手寫，代號與數值為虛構，欄位名稱沿用 TWSE OpenAPI。
// 時間點都落在虛構的 2026-12 月，日期用西元，回應內的日期用民國年。

func at(date string, hour, min int) time.Time {
	return day(date).Add(time.Duration(hour)*time.Hour + time.Duration(min)*time.Minute)
}

// sdaBody 組出 STOCK_DAY_ALL 回應，pairs 是「代號, 收盤」。
func sdaBody(roc string, pairs ...string) []byte {
	var rows []string
	for i := 0; i < len(pairs); i += 2 {
		rows = append(rows, fmt.Sprintf(`{"Date":%q,"Code":%q,"Name":"虛構%s","TradeVolume":"100","TradeValue":"1000","OpeningPrice":"10","HighestPrice":"11","LowestPrice":"9","ClosingPrice":%q,"Change":"0"}`, roc, pairs[i], pairs[i], pairs[i+1]))
	}
	return []byte("[" + strings.Join(rows, ",") + "]")
}

// limBody 組出 TWT84U 回應，last 是 LastTradingDay（民國年），pairs 是「代號, 前一日價格」。
func limBody(last string, pairs ...string) []byte {
	var rows []string
	for i := 0; i < len(pairs); i += 2 {
		rows = append(rows, fmt.Sprintf(`{"Code":%q,"TodayLimitUp":"11","TodayLimitDown":"9","TodayOpeningRefPrice":"10","PreviousDayPrice":%q,"LastTradingDay":%q}`, pairs[i], pairs[i+1], last))
	}
	return []byte("[" + strings.Join(rows, ",") + "]")
}

// marBody 組出 MI_MARGN 回應，triples 是「代號, 融券前日餘額, 融券今日餘額」。
func marBody(triples ...string) []byte {
	var rows []string
	for i := 0; i < len(triples); i += 3 {
		rows = append(rows, fmt.Sprintf(`{"股票代號":%q,"融券前日餘額":%q,"融券今日餘額":%q}`, triples[i], triples[i+1], triples[i+2]))
	}
	return []byte("[" + strings.Join(rows, ",") + "]")
}

func fake(m map[string][]Snapshot) Reader {
	return func(source string) ([]Snapshot, error) { return m[source], nil }
}

func holidays(t *testing.T, s string) calendar.Holidays {
	t.Helper()
	h, err := calendar.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestCollectBasic(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50", "9002", "20")},
			{srcDayAll, at("2026-12-23", 10, 0), sdaBody("1151223", "9001", "51", "9002", "21")},
		},
		// 每張表是前一晚擷取，LastTradingDay 是前一個交易日。
		srcLimits: {
			{srcLimits, at("2026-12-21", 10, 0), limBody("1151221", "9001", "49", "9002", "19")},
			{srcLimits, at("2026-12-22", 10, 1), limBody("1151222", "9001", "50", "9002", "20")},
		},
		srcMargin: {
			{srcMargin, at("2026-12-22", 10, 2), marBody("9001", "5", "6", "9002", "0", "1")},
			{srcMargin, at("2026-12-23", 10, 3), marBody("9001", "6", "7", "9002", "1", "2")},
		},
	})
	days, gaps, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(gaps) != 0 || len(days) != 2 {
		t.Fatalf("days=%d gaps=%v err=%v", len(days), gaps, err)
	}
	for i, d := range days {
		want := day([]string{"2026-12-22", "2026-12-23"}[i])
		if !d.Date.Equal(want) || d.Partial || len(d.Rows) != 2 || len(d.Limits) != 2 || len(d.Short) != 2 {
			t.Fatalf("days[%d] = %+v", i, d)
		}
	}
	if !days[1].Rows["9001"].Close.Equal(dec("51")) || !days[1].Limits["9001"].PrevClose.Equal(dec("50")) || days[1].Short["9001"] != 7 {
		t.Fatalf("12-23 的內容不對：%+v", days[1])
	}
}

func TestCollectLatestVersionWins(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-22", 14, 0), sdaBody("1151222", "9001", "52")},
		},
	})
	days, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 1 || !days[0].Rows["9001"].Close.Equal(dec("52")) {
		t.Fatalf("days=%+v err=%v", days, err)
	}
}

// 日成交的更正版到隔天才出現，那一次快照的融券已經是隔天的：融券要對最舊那一版的同次快照。
func TestCollectMarginMatchesOldestVersion(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-23", 10, 0), sdaBody("1151222", "9001", "52")},
		},
		srcMargin: {
			{srcMargin, at("2026-12-22", 10, 2), marBody("9001", "5", "6")},
			{srcMargin, at("2026-12-23", 10, 2), marBody("9001", "6", "7")},
		},
	})
	days, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 1 || !days[0].Rows["9001"].Close.Equal(dec("52")) || days[0].Short["9001"] != 6 {
		t.Fatalf("days=%+v err=%v", days, err)
	}
}

// 最舊那一次快照沒有融券版本時，才退而用後面版本的同次快照。
func TestCollectMarginFallsBackToLaterVersion(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-22", 14, 0), sdaBody("1151222", "9001", "52")},
		},
		srcMargin: {{srcMargin, at("2026-12-22", 14, 2), marBody("9001", "5", "6")}},
	})
	days, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 1 || days[0].Short["9001"] != 6 {
		t.Fatalf("days=%+v err=%v", days, err)
	}
}

func TestCollectIgnoresUnmatchedLimits(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")}},
		// LastTradingDay 是 12-22，所以這張表推定為 12-23，沒有對應的日成交。
		srcLimits: {{srcLimits, at("2026-12-22", 10, 1), limBody("1151222", "9001", "50")}},
	})
	days, gaps, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 1 || len(days[0].Limits) != 0 || len(gaps) != 0 {
		t.Fatalf("days=%+v gaps=%v err=%v", days, gaps, err)
	}
}

func TestCollectMarginNotReused(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-23", 10, 0), sdaBody("1151223", "9001", "51")},
		},
		// 12-23 那一晚 MI_MARGN 內容沒變，沒有新版本。
		srcMargin: {{srcMargin, at("2026-12-22", 10, 2), marBody("9001", "5", "6")}},
	})
	days, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 2 || days[0].Short == nil || days[1].Short != nil {
		t.Fatalf("days=%+v err=%v", days, err)
	}
}

// 前一天有日成交、融券卻缺漏時，沒有可比的版本，下一天的融券也先標成缺漏；再隔一天才恢復。
func TestCollectMarginAfterMissingNight(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-23", 10, 0), sdaBody("1151223", "9001", "51")},
			{srcDayAll, at("2026-12-24", 10, 0), sdaBody("1151224", "9001", "52")},
			{srcDayAll, at("2026-12-25", 10, 0), sdaBody("1151225", "9001", "53")},
		},
		srcMargin: {
			{srcMargin, at("2026-12-22", 10, 2), marBody("9001", "5", "6")},
			{srcMargin, at("2026-12-24", 10, 2), marBody("9001", "7", "8")},
			{srcMargin, at("2026-12-25", 10, 2), marBody("9001", "8", "9")},
		},
	})
	days, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 4 {
		t.Fatalf("days=%d err=%v", len(days), err)
	}
	for i, want := range []bool{true, false, false, true} {
		if (days[i].Short != nil) != want {
			t.Errorf("days[%d]：Short 有值 = %v，應為 %v", i, days[i].Short != nil, want)
		}
	}
}

func TestCollectMarginChainBroken(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-23", 10, 0), sdaBody("1151223", "9001", "51")},
			{srcDayAll, at("2026-12-24", 10, 0), sdaBody("1151224", "9001", "52")},
		},
		// 第二天的前日餘額 9 對不上第一天的今日餘額 6；第三天接得上第二天的版本，恢復。
		srcMargin: {
			{srcMargin, at("2026-12-22", 10, 2), marBody("9001", "5", "6")},
			{srcMargin, at("2026-12-23", 10, 2), marBody("9001", "9", "10")},
			{srcMargin, at("2026-12-24", 10, 2), marBody("9001", "10", "11")},
		},
	})
	days, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 3 || days[0].Short == nil || days[1].Short != nil || days[2].Short == nil {
		t.Fatalf("days=%+v err=%v", days, err)
	}
}

// 兩天共同的代號中，至少 99% 對得上才算串接：100 檔錯 1 檔可以，錯 2 檔不行。
func TestCollectMarginChainThreshold(t *testing.T) {
	for _, c := range []struct {
		wrong  int
		wantOK bool
	}{{1, true}, {2, false}} {
		var d1, d2 []string
		for i := 0; i < 100; i++ {
			code := fmt.Sprintf("9%03d", i)
			prev := "7"
			if i < c.wrong {
				prev = "8"
			}
			d1 = append(d1, code, "1", "7")
			d2 = append(d2, code, prev, "9")
		}
		read := fake(map[string][]Snapshot{
			srcDayAll: {
				{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
				{srcDayAll, at("2026-12-23", 10, 0), sdaBody("1151223", "9001", "51")},
			},
			srcMargin: {
				{srcMargin, at("2026-12-22", 10, 2), marBody(d1...)},
				{srcMargin, at("2026-12-23", 10, 2), marBody(d2...)},
			},
		})
		days, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
		if err != nil || len(days) != 2 || (days[1].Short != nil) != c.wantOK {
			t.Fatalf("錯 %d 檔：Short=%v err=%v", c.wrong, days[1].Short != nil, err)
		}
	}
}

func TestCollectGapsSkipHolidays(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-24", 10, 0), sdaBody("1151224", "9001", "50")},
			{srcDayAll, at("2026-12-28", 10, 0), sdaBody("1151228", "9001", "51")},
		},
	})
	// 12-25 休市，12-26、12-27 是週末。
	days, gaps, _, err := Collect(read, holidays(t, "2026-12-25\n"), day("2026-12-24"))
	if err != nil || len(days) != 2 || len(gaps) != 0 {
		t.Fatalf("days=%d gaps=%v err=%v", len(days), gaps, err)
	}
}

func TestCollectGapFilledFromNextDay(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-24", 10, 0), sdaBody("1151224", "9001", "52")},
		},
		// 12-23 沒有日成交；12-24 的漲跌停表（LastTradingDay 為 12-23）帶有 12-23 的收盤。
		srcLimits: {{srcLimits, at("2026-12-23", 10, 1), limBody("1151223", "9001", "51", "9002", "")}},
		srcMargin: {{srcMargin, at("2026-12-24", 10, 2), marBody("9001", "6", "7")}},
	})
	days, gaps, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(gaps) != 1 || !gaps[0].Equal(day("2026-12-23")) || len(days) != 3 {
		t.Fatalf("days=%d gaps=%v err=%v", len(days), gaps, err)
	}
	p := days[1]
	if !p.Date.Equal(day("2026-12-23")) || !p.Partial || len(p.Limits) != 0 {
		t.Fatalf("補回的日子不對：%+v", p)
	}
	// 9002 的前一日價格是空字串（零），不補。
	// 融券前日餘額沒有經過串接驗證，Partial 的融券一律缺漏。
	if len(p.Rows) != 1 || !p.Rows["9001"].Close.Equal(dec("51")) || p.Short != nil {
		t.Fatalf("補回的內容不對：%+v", p)
	}
	if days[0].Partial || days[2].Partial {
		t.Fatal("有日成交的日子不是 Partial")
	}
	// 缺日的隔天沒有前一天的融券版本可串，這一天的融券也缺漏。
	if days[2].Short != nil {
		t.Fatalf("12-24 的融券應缺漏：%+v", days[2].Short)
	}
}

// 前一個交易日缺日時，隔天的融券沒有可比的版本，標成缺漏；只有整段的第一天可以直接採用。
func TestCollectMarginAfterGap(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-24", 10, 0), sdaBody("1151224", "9001", "52")},
		},
		srcMargin: {
			{srcMargin, at("2026-12-22", 10, 2), marBody("9001", "5", "6")},
			{srcMargin, at("2026-12-24", 10, 2), marBody("9001", "6", "7")},
		},
	})
	days, gaps, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 2 || len(gaps) != 1 || days[0].Short == nil || days[1].Short != nil {
		t.Fatalf("days=%+v gaps=%v err=%v", days, gaps, err)
	}
}

// 連續缺日：第一個缺日的隔天也沒有日成交，那張表推定的日子對不上，不能拿來補。
func TestCollectGapNextDayAlsoMissing(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-25", 10, 0), sdaBody("1151225", "9001", "53")},
		},
		srcLimits: {
			{srcLimits, at("2026-12-23", 10, 1), limBody("1151223", "9001", "51")}, // 推定 12-24，沒有日成交
			{srcLimits, at("2026-12-24", 10, 1), limBody("1151224", "9001", "52")}, // 推定 12-25
		},
	})
	days, gaps, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(gaps) != 2 || len(days) != 3 {
		t.Fatalf("days=%d gaps=%v err=%v", len(days), gaps, err)
	}
	if p := days[1]; !p.Date.Equal(day("2026-12-24")) || !p.Partial || !p.Rows["9001"].Close.Equal(dec("52")) {
		t.Fatalf("只有 12-24 可以補：%+v", p)
	}
}

func TestCollectGapWithoutLimits(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-24", 10, 0), sdaBody("1151224", "9001", "52")},
		},
	})
	days, gaps, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(gaps) != 1 || len(days) != 2 {
		t.Fatalf("days=%d gaps=%v err=%v", len(days), gaps, err)
	}
	// from 之前的缺日不列入。
	if _, gaps, _, _ = Collect(read, calendar.Holidays{}, day("2026-12-24")); len(gaps) != 0 {
		t.Fatalf("gaps=%v", gaps)
	}
}

// 交易所偶爾回空陣列，rawstore 照存；這種版本不是資料，不能讓整份歷史解析失敗。
func TestCollectSkipsEmptyVersions(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
			{srcDayAll, at("2026-12-23", 10, 0), []byte(`[]`)},
		},
		srcLimits: {{srcLimits, at("2026-12-22", 10, 1), []byte(`[]`)}},
		srcMargin: {{srcMargin, at("2026-12-22", 10, 2), []byte(`[]`)}},
	})
	days, gaps, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || len(days) != 1 || len(gaps) != 0 || days[0].Limits != nil || days[0].Short != nil {
		t.Fatalf("days=%+v gaps=%v err=%v", days, gaps, err)
	}
}

// Reader 必須由舊到新；順序不對時回傳錯誤，不默默取到錯的版本。
func TestCollectRejectsUnsorted(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {
			{srcDayAll, at("2026-12-22", 14, 0), sdaBody("1151222", "9001", "52")},
			{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")},
		},
	})
	if _, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22")); err == nil || !strings.Contains(err.Error(), srcDayAll) {
		t.Fatalf("err = %v", err)
	}
}

// 解析錯誤要指出來源與代號、欄位，但不帶欄位值。
func TestCollectParseError(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "abc")}},
	})
	_, _, _, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err == nil || !strings.Contains(err.Error(), srcDayAll) || !strings.Contains(err.Error(), "9001") ||
		!strings.Contains(err.Error(), "ClosingPrice") || strings.Contains(err.Error(), "abc") {
		t.Fatalf("err = %v", err)
	}
}

// 解析失敗的漲跌停表版本略過並計數，不讓整次收集失敗。
func TestCollectSkipsBadLimits(t *testing.T) {
	read := fake(map[string][]Snapshot{
		srcDayAll: {{srcDayAll, at("2026-12-22", 10, 0), sdaBody("1151222", "9001", "50")}},
		srcLimits: {
			{srcLimits, at("2026-12-21", 10, 1), []byte(`[{"Code":"9001","LastTradingDay":"壞掉"}]`)},
			{srcLimits, at("2026-12-22", 10, 1), limBody("1151221", "9001", "49")},
		},
	})
	days, _, skipped, err := Collect(read, calendar.Holidays{}, day("2026-12-22"))
	if err != nil || skipped != 1 || len(days) != 1 || len(days[0].Limits) != 1 {
		t.Fatalf("days=%+v skipped=%d err=%v", days, skipped, err)
	}
}
