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

type dayVersion struct {
	rows []official.DayRow
	seen time.Time
}

type marginVersion struct {
	rows []official.MarginRow
	seen time.Time
}

// Collect 從各來源的所有版本組出逐日資料，由舊到新，不依 from 截斷。
// gaps 是 from 到最後一個有日成交的日子之間，沒有日成交的交易日；
// 隔天的漲跌停表在時，仍會補一個 Partial 的 Day，但缺日照列在 gaps。
func Collect(read Reader, h calendar.Holidays, from time.Time) (days []Day, gaps []time.Time, err error) {
	all, err := read(srcDayAll)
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
		sda[date] = dayVersion{rows, s.FirstSeen}
	}
	if len(sda) == 0 {
		return nil, nil, nil
	}

	snaps, err := read(srcLimits)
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

	snaps, err = read(srcMargin)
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
	// sameRun 取和 seen 同一次快照、擷取時間最接近的融券版本；沒有就是 nil。
	sameRun := func(seen time.Time) *marginVersion {
		var best *marginVersion
		for i, m := range margins {
			gap := m.seen.Sub(seen).Abs()
			if gap <= rawstore.SameRun && (best == nil || gap < best.seen.Sub(seen).Abs()) {
				best = &margins[i]
			}
		}
		return best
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
		if m := sameRun(v.seen); m != nil {
			// 前一個交易日沒有可比的融券版本時（第一天、前一天缺日），直接採用。
			prev := h.Prev(date)
			pv, hasPrev := sda[prev]
			if pm := sameRun(pv.seen); !hasPrev || pm == nil || chained(pm.rows, m.rows) {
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
		// 價格為零表示沒有前一日價格，不補。
		next := h.Next(g)
		ls, ok := limits[next]
		if !ok {
			continue
		}
		p := Day{Date: g, Rows: map[string]official.DayRow{}, Partial: true}
		for _, l := range ls {
			if l.PrevClose.IsPositive() {
				p.Rows[l.Code] = official.DayRow{Code: l.Code, Close: l.PrevClose}
			}
		}
		if nv, ok := sda[next]; ok {
			if m := sameRun(nv.seen); m != nil {
				p.Short = map[string]int64{}
				for _, r := range m.rows {
					p.Short[r.Code] = r.ShortPrev
				}
			}
		}
		days = append(days, p)
	}
	slices.SortFunc(days, func(a, b Day) int { return a.Date.Compare(b.Date) })
	return days, gaps, nil
}

// empty 回報回應是不是空陣列。休市日或表還沒更新時交易所會回空陣列，rawstore 照存，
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
