package daily

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/holmeslin/twse-daily-radar/internal/official"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
)

// 各來源在私有庫清單裡的名稱。
const (
	srcDayAll = "twse_stock_day_all"
	srcLimits = "twse_price_limits"
	srcMargin = "twse_mi_margn"
)

// Day 是一個交易日的全市場資料。
type Day struct {
	Date   time.Time
	Rows   map[string]official.DayRow
	Limits map[string]official.LimitRow
	// Short 是各檔融券今日餘額。nil 表示這一天的融券缺漏，不能用前一天代替。
	Short map[string]int64
	// Partial 表示這一天沒有 STOCK_DAY_ALL，只從隔天的表補回前日收盤與融券前日餘額。
	Partial bool
}

// Snapshot 是某個來源的一個版本，FirstSeen 是這份內容第一次被擷取的時間。
type Snapshot struct {
	Source    string
	FirstSeen time.Time
	Body      []byte
}

// Reader 依 FirstSeen 由舊到新回傳某個來源的所有版本。
type Reader func(source string) ([]Snapshot, error)

// dayVersion 是某一天的 STOCK_DAY_ALL：內容取最後一版，擷取時間保留每一版。
type dayVersion struct {
	rows  []official.DayRow
	seens []time.Time
}

type marginVersion struct {
	rows []official.MarginRow
	seen time.Time
}

// Collect 從各來源的所有版本組出逐日資料，由舊到新，不依 from 截斷。
// read 必須依 FirstSeen 由舊到新回傳每個來源的版本（rawstore.Versions 的順序），
// 否則回傳錯誤：同一天取最後一版、融券依序比對，都靠這個順序。
// gaps 是 from 到最後一個有日成交的日子之間，沒有日成交的交易日；
// 隔天的漲跌停表在時，仍會補一個 Partial 的 Day，但缺日照列在 gaps。
func Collect(read Reader, h calendar.Holidays, from time.Time) (days []Day, gaps []time.Time, err error) {
	// 後面的 read 都經過 load，確認版本依 FirstSeen 由舊到新。
	load := func(source string) ([]Snapshot, error) {
		ss, err := read(source)
		if err == nil && !slices.IsSortedFunc(ss, func(a, b Snapshot) int { return a.FirstSeen.Compare(b.FirstSeen) }) {
			err = fmt.Errorf("%s 的版本沒有依 FirstSeen 由舊到新排列", source)
		}
		return ss, err
	}
	all, err := load(srcDayAll)
	if err != nil {
		return nil, nil, err
	}
	// 同一天有多版時，後面的版本蓋掉前面的。
	sda := map[time.Time]dayVersion{}
	for _, s := range all {
		if empty(s.Body) {
			continue
		}
		date, rows, err := official.ParseStockDayAll(s.Body)
		if err != nil {
			return nil, nil, fmt.Errorf("解析 %s（%s 擷取）：%w", srcDayAll, s.FirstSeen.Format(time.DateOnly), err)
		}
		sda[date] = dayVersion{rows, append(sda[date].seens, s.FirstSeen)}
	}
	if len(sda) == 0 {
		return nil, nil, nil
	}

	snaps, err := load(srcLimits)
	if err != nil {
		return nil, nil, err
	}
	limits := map[time.Time][]official.LimitRow{}
	for _, s := range snaps {
		if empty(s.Body) {
			continue
		}
		date, rows, err := official.ParseLimits(s.Body, h)
		if err != nil {
			return nil, nil, fmt.Errorf("解析 %s（%s 擷取）：%w", srcLimits, s.FirstSeen.Format(time.DateOnly), err)
		}
		limits[date] = rows
	}

	snaps, err = load(srcMargin)
	if err != nil {
		return nil, nil, err
	}
	var margins []marginVersion
	for _, s := range snaps {
		rows, err := official.ParseMargin(s.Body)
		if err != nil {
			return nil, nil, fmt.Errorf("解析 %s（%s 擷取）：%w", srcMargin, s.FirstSeen.Format(time.DateOnly), err)
		}
		if len(rows) > 0 {
			margins = append(margins, marginVersion{rows, s.FirstSeen})
		}
	}
	// marginOf 從最舊的一版往後找，取第一個和某一版日成交同一次快照、擷取時間最接近的融券版本。
	// 先看最舊的一版：更正版可能到隔天才出現，那一次快照的融券已經是隔天的；
	// 只有最舊的那次快照沒有融券版本時才退而用後面的版本。沒有就是 nil。
	marginOf := func(v dayVersion) *marginVersion {
		for _, seen := range v.seens {
			var best *marginVersion
			for i, m := range margins {
				gap := m.seen.Sub(seen).Abs()
				if gap <= rawstore.SameRun && (best == nil || gap < best.seen.Sub(seen).Abs()) {
					best = &margins[i]
				}
			}
			if best != nil {
				return best
			}
		}
		return nil
	}

	dates := slices.SortedFunc(maps.Keys(sda), time.Time.Compare)
	for _, date := range dates {
		v := sda[date]
		d := Day{Date: date, Rows: map[string]official.DayRow{}}
		for _, r := range v.rows {
			d.Rows[r.Code] = r
		}
		if ls, ok := limits[date]; ok {
			d.Limits = map[string]official.LimitRow{}
			for _, l := range ls {
				d.Limits[l.Code] = l
			}
		}
		if m := marginOf(v); m != nil {
			// 只有整段的第一天可以不串接直接採用。前一個交易日缺日、或沒有融券版本時，
			// 沒有可比的版本，這一天也缺漏；前一天的版本只要存在就可比，即使它自己沒串起來，
			// 否則錯過一晚之後，之後每一天都會缺漏。
			pm := marginOf(sda[h.Prev(date)])
			if date.Equal(dates[0]) || (pm != nil && chained(pm.rows, m.rows)) {
				d.Short = map[string]int64{}
				for _, r := range m.rows {
					d.Short[r.Code] = r.ShortToday
				}
			}
		}
		days = append(days, d)
	}

	last := dates[len(dates)-1]
	for _, g := range h.Between(from, last) {
		if _, ok := sda[g]; ok {
			continue
		}
		gaps = append(gaps, g)
		// 缺日的收盤在隔天漲跌停表的 PreviousDayPrice，融券餘額在隔天 MI_MARGN 的 ShortPrev。
		// 隔天也沒有日成交時，那張表推定的日子對不上，不使用。價格為零表示沒有前一日價格，不補。
		next := h.Next(g)
		nv, ok := sda[next]
		ls := limits[next]
		if !ok || ls == nil {
			continue
		}
		p := Day{Date: g, Rows: map[string]official.DayRow{}, Partial: true}
		for _, l := range ls {
			if l.PrevClose.IsPositive() {
				p.Rows[l.Code] = official.DayRow{Code: l.Code, Close: l.PrevClose}
			}
		}
		if m := marginOf(nv); m != nil {
			p.Short = map[string]int64{}
			for _, r := range m.rows {
				p.Short[r.Code] = r.ShortPrev
			}
		}
		days = append(days, p)
	}
	slices.SortFunc(days, func(a, b Day) int { return a.Date.Compare(b.Date) })
	return days, gaps, nil
}

// empty 回報回應是不是空陣列。快照只驗證回應是 JSON 陣列就照存，空陣列也會進歷史；
// 這種版本沒有內容，略過而不是讓整份歷史解析失敗。
func empty(body []byte) bool {
	n, err := rawstore.Validate(body)
	return err == nil && n == 0
}

// chained 回報兩個融券版本是否串得起來：共同的代號中，至少 99% 的 ShortPrev
// 等於前一版的 ShortToday。沒有共同代號就串不起來。
func chained(prev, cur []official.MarginRow) bool {
	today := map[string]int64{}
	for _, r := range prev {
		today[r.Code] = r.ShortToday
	}
	common, ok := 0, 0
	for _, r := range cur {
		if t, in := today[r.Code]; in {
			common++
			if r.ShortPrev == t {
				ok++
			}
		}
	}
	return common > 0 && ok*100 >= common*99
}
