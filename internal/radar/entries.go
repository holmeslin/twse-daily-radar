package radar

import (
	"cmp"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/shopspring/decimal"
)

// 進場的流動性與價格門檻：20 日均成交金額與收盤價的下限，以及一張（lotSize 股）價格的上限。
var (
	minAvgValue = decimal.NewFromInt(50_000_000)
	minClose    = decimal.NewFromInt(10)
	maxLotValue = decimal.NewFromInt(1_000_000)
)

const lotSize = 1000

// Entry 是一檔合格的進場候選。Rule 目前只有 "C3"。
type Entry struct {
	Code, Name, Rule string
	C3
	AvgValue decimal.Decimal // 20 日均成交金額
}

// Exclusions 是各排除原因的檔數，涵蓋全部候選池（NEAR 不到 Theta 的股票也照樣計入）；每檔只算進第一個不合格的原因。NEAR 不到 Theta 只是不入選，本身不算排除。
type Exclusions struct {
	Exit, Missing, Short, Gappy, Untrusted, Illiquid, Expensive, Crowded, NoShort int
}

// Entries 回傳以預期使用日 use 判斷的全部合格進場候選（NEAR ≥ Theta），依 NEAR 由大到小，
// 平手依 20 日均成交金額由大到小，再依代號；顯示幾檔由呼叫端決定。範圍同 Exits，exits 是 Exits 的結果。
// 排除原因依序為：出場事件、最新一天缺資料（最後一根不是 m.LastDay、是 Partial，或收盤不是正數）、
// C3 算不出來（歷史不足、缺日過多、還原價不可信）、流動性不足（均成交金額算不出來或低於門檻，或收盤低於門檻）、
// 一張超過 100 萬、融券擁擠、融券擁擠算不出來（保守排除）。
// crowded 與 computable 是 C5 的結果，橫斷面是範圍內 LastDay 有成交的全部股票，不受上述排除影響。
func Entries(m daily.Market, use time.Time, exits []Exit) (entries []Entry, ex Exclusions, crowded, computable map[string]bool) {
	exiting := map[string]bool{}
	for _, e := range exits {
		exiting[e.Code] = true
	}
	codes := scope(m, use)
	crossSection := slices.DeleteFunc(slices.Clone(codes), func(code string) bool { return !tradedOn(m.Series[code], m.LastDay) })
	crowded, computable = Crowded(m, crossSection)

	for _, code := range codes {
		s := m.Series[code]
		if exiting[code] {
			ex.Exit++
			continue
		}
		if !tradedOn(s, m.LastDay) {
			ex.Missing++
			continue
		}
		c, why := C3Of(s)
		switch why {
		case "":
		case "歷史不足":
			ex.Short++
			continue
		case "52 週窗缺日過多":
			ex.Gappy++
			continue
		case "還原價不可信":
			ex.Untrusted++
			continue
		default: // 「沒有成交」：tradedOn 已排除，到不了這裡
			ex.Missing++
			continue
		}
		avg, ok := AvgValue(s, avgDays)
		px := s.Close[len(s.Close)-1]
		switch {
		case !ok || avg.LessThan(minAvgValue) || px.LessThan(minClose):
			ex.Illiquid++
		case px.Mul(decimal.NewFromInt(lotSize)).GreaterThan(maxLotValue):
			ex.Expensive++
		case crowded[code]:
			ex.Crowded++
		case !computable[code]:
			ex.NoShort++
		case c.Near.GreaterThanOrEqual(Theta):
			entries = append(entries, Entry{Code: code, Name: m.Names[code], Rule: "C3", C3: c, AvgValue: avg})
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		return cmp.Or(b.Near.Cmp(a.Near), b.AvgValue.Cmp(a.AvgValue), cmp.Compare(a.Code, b.Code))
	})
	return
}

// tradedOn 判斷最後一根是不是 day 當天、非 Partial、收盤為正的日 K。
func tradedOn(s daily.Series, day time.Time) bool {
	n := len(s.Dates)
	return n > 0 && s.Dates[n-1].Equal(day) && !s.Partial[n-1] && s.Close[n-1].IsPositive()
}
