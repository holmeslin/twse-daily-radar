package daily

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/bars"
	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/holmeslin/twse-daily-radar/internal/events"
	fm "github.com/holmeslin/twse-daily-radar/internal/finmind"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/holmeslin/twse-daily-radar/internal/official"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
)

// 只取最新一版的來源，以及上市清單三個來源的網址（Periods 依網址取最新一版）。
const (
	srcHalt    = "twse_halt"
	srcPunish  = "twse_punish"
	srcAltered = "twse_altered_trading"
	srcNotice  = "twse_exdiv_notice"

	urlNewlisting = "https://openapi.twse.com.tw/v1/company/newlisting"
	urlDelisted   = "https://openapi.twse.com.tw/v1/company/suspendListingCsvAndHtml"
	urlCompanies  = "https://openapi.twse.com.tw/v1/opendata/t187ap03_L"
)

// Market 是盤前雷達一次需要的全部逐日資料。
//
// 呼叫端要自己確認兩件事：Holidays.HasYear 涵蓋當年，否則交易日只扣週末；
// Halts、Disposals、Altered 只是各來源的最新一版，新不新要看 Status[來源].LastSuccess。
type Market struct {
	Series  map[string]Series // 在 LastDay 仍上市的股票
	Gaps    []time.Time       // 第一個快照日前 FinMind 涵蓋的最後一天之後、到 LastDay 之間沒有日成交快照的交易日
	LastDay time.Time         // 最後一個有日成交的交易日
	// FirstSnapshot 是第一個有日成交快照的交易日（Partial 補回的不算）。
	FirstSnapshot time.Time
	Status        map[string]rawstore.SourceStatus
	Halts         []official.Halt // 以下三項取各來源的最新一版
	Disposals     []official.Disposal
	Altered       []string
	Holidays      calendar.Holidays
	// Names 是 LastDay 那份日成交的代號對名稱。
	Names map[string]string
	// LastLimits 是 LastDay 當天的漲跌停表；那天沒有表（或解析失敗被略過）時為 nil。
	LastLimits map[string]official.LimitRow
	// Periods 是各檔的上市期間。
	Periods []listing.Period
	// SkippedLimits 是解析失敗而略過的漲跌停表版本數。
	SkippedLimits int
}

// Load 從私有庫一次載入盤前雷達需要的資料。rawRoot 底下 openapi/ 是每日快照，
// finmind/ 是 FinMind 回填；休市日檔與狀態檔不存在時分別視為只扣週末、沒有狀態。
//
// 每一檔的序列由 FinMind 歷史（取到該檔最後一天）接上每日快照。交給 Splice 的缺日逐檔計算：
// 該檔 FinMind 最後一天之後、沒有日成交快照的交易日。FinMind 各檔擷取時間不同，
// 也可能是長期停牌，兩者分不出來，一律當缺日；缺日後第一個有成交的日子，只有除權息預告表在缺日期間有該檔時才列為不可信。
// FinMind 股利政策裡除權息日晚於該檔最後一天的公司行動捨棄，前向段改由偵測處理，避免調整兩次。
func Load(rawRoot, officialManifest, finmindManifest, holidaysPath, statusPath string) (Market, error) {
	var m Market
	h, err := calendar.Load(holidaysPath)
	if err != nil {
		return m, err
	}
	m.Holidays = h
	if m.Status, err = rawstore.ReadStatus(statusPath); err != nil {
		return m, err
	}

	root := filepath.Join(rawRoot, "openapi")
	read := func(source string) ([]Snapshot, error) {
		vs, err := rawstore.Versions(officialManifest, source)
		if err != nil {
			return nil, err
		}
		ss := make([]Snapshot, 0, len(vs))
		for _, v := range vs {
			b, err := rawstore.Read(root, source, v.SHA256)
			if err != nil {
				return nil, err
			}
			ss = append(ss, Snapshot{source, v.FirstSeen, b})
		}
		return ss, nil
	}

	data, err := fm.Latest(rawRoot, finmindManifest, fm.DatasetSplit)
	if err != nil {
		return m, err
	}
	// 事件順延用的交易日曆：FinMind 價格出現過的日子（休市日檔只涵蓋近年）。
	prices := map[string][]bars.Price{}
	calSet := map[time.Time]bool{}
	for code, b := range data[fm.DatasetPrice] {
		ps, err := bars.ParseFinMind(b)
		if err != nil {
			return m, fmt.Errorf("%s %s: %w", fm.DatasetPrice, code, err)
		}
		prices[code] = ps
		for _, p := range ps {
			calSet[p.Date] = true
		}
	}
	if len(calSet) == 0 {
		return m, fmt.Errorf("%s：沒有 FinMind 價格資料", finmindManifest)
	}
	cal := slices.SortedFunc(maps.Keys(calSet), time.Time.Compare)

	// 收集兩次：第一次只為了找出第一個快照日（from 在很遠的未來，不列缺日）；
	// 缺日從 FinMind 在那一天之前涵蓋的最後一天之後算起，不用 FinMind 的最新一天，
	// 因為個別檔案可能晚幾天才擷取。Partial 只補 from 之後的缺日，所以要再收集一次。
	days, _, _, err := Collect(read, h, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		return m, err
	}
	if len(days) == 0 {
		return m, fmt.Errorf("%s：沒有日成交快照", officialManifest)
	}
	m.FirstSnapshot = days[0].Date
	from := days[0].Date
	if i, _ := slices.BinarySearchFunc(cal, from, time.Time.Compare); i > 0 {
		from = h.Next(cal[i-1])
	}
	days, m.Gaps, m.SkippedLimits, err = Collect(read, h, from)
	if err != nil {
		return m, err
	}
	// 只有缺日才會補 Partial 的 Day，而缺日一定早於最後一個有日成交的日子，所以最後一筆有 Rows 與 Limits。
	last := days[len(days)-1]
	m.LastDay, m.LastLimits = last.Date, last.Limits
	m.Names = make(map[string]string, len(last.Rows))
	for code, r := range last.Rows {
		m.Names[code] = r.Name
	}
	traded := map[time.Time]bool{} // 有日成交快照的日子
	for _, d := range days {
		if !d.Partial {
			traded[d.Date] = true
		}
	}

	periods, err := Periods(root, officialManifest)
	if err != nil {
		return m, err
	}
	m.Periods = periods
	byCode := map[string][]listing.Period{}
	for _, p := range periods {
		byCode[p.Code] = append(byCode[p.Code], p)
	}
	splits, err := Splits(data)
	if err != nil {
		return m, err
	}

	notices, err := read(srcNotice)
	if err != nil {
		return m, err
	}
	noticed := map[string]bool{}
	for _, s := range notices {
		rows, err := official.ParseNotice(s.Body)
		if err != nil {
			return m, fmt.Errorf("解析 %s（%s 擷取）：%w", srcNotice, s.FirstSeen.Format(time.DateOnly), err)
		}
		for _, r := range rows {
			noticed[r.Code+r.Date.Format(time.DateOnly)] = true
		}
	}
	isNoticed := func(code string, d time.Time) bool { return noticed[code+d.Format(time.DateOnly)] }

	m.Series = map[string]Series{}
	for code, ps := range byCode {
		if _, ok := listing.On(ps, m.LastDay); !ok {
			continue
		}
		// 沒有 FinMind 歷史（回填之後才上市，或回應沒有資料列）時，序列只有前向段。
		var hist []bars.Price
		var acts []backtest.Action
		var short map[time.Time]int64
		if len(prices[code]) > 0 {
			hh, err := History(code, data, splits[code], cal)
			if err != nil {
				return m, err
			}
			hist = hh.Prices
			last := hist[len(hist)-1].Date
			acts = slices.DeleteFunc(hh.AllActions(), func(a backtest.Action) bool { return a.ExDate.After(last) })
			if b, ok := data[fm.DatasetShort][code]; ok {
				if short, err = ParseFinMindShort(b); err != nil {
					return m, fmt.Errorf("%s %s: %w", fm.DatasetShort, code, err)
				}
			}
		}
		// 這一檔的缺日：歷史最後一天（沒有歷史時是第一個快照日）之後，沒有日成交快照的交易日。
		start := days[0].Date
		if len(hist) > 0 {
			start = h.Next(hist[len(hist)-1].Date)
		}
		g := slices.DeleteFunc(h.Between(start, m.LastDay), func(d time.Time) bool { return traded[d] })
		s, err := Splice(code, hist, acts, short, days, g, isNoticed)
		if err != nil {
			return m, err
		}
		m.Series[code] = s
	}

	// 重疊日成交股數不同的比例：少數幾檔是 FinMind 當天的資料還沒定版，
	// 同一天超過 5% 就可能是單位改變，整次載入失敗。錯誤只寫日期與比例。
	checked, mismatch := map[time.Time]int{}, map[time.Time]int{}
	for _, s := range m.Series {
		for _, d := range s.VolumeChecked {
			checked[d]++
		}
		for _, d := range s.VolumeMismatch {
			mismatch[d]++
		}
	}
	for _, d := range slices.SortedFunc(maps.Keys(mismatch), time.Time.Compare) {
		if mismatch[d]*100 > checked[d]*5 {
			return m, fmt.Errorf("%s：歷史與每日快照成交股數不同的比例 %.1f%%，超過 5%%", d.Format(time.DateOnly), float64(mismatch[d])*100/float64(checked[d]))
		}
	}

	// 暫停交易、處置、變更交易取最新一版；來源還沒有任何版本時為 nil。
	latest := func(source string) ([]byte, error) {
		ss, err := read(source)
		if err != nil || len(ss) == 0 {
			return nil, err
		}
		return ss[len(ss)-1].Body, nil
	}
	if b, err := latest(srcHalt); err != nil {
		return m, err
	} else if b != nil {
		if m.Halts, err = official.ParseHalts(b); err != nil {
			return m, fmt.Errorf("解析 %s：%w", srcHalt, err)
		}
	}
	if b, err := latest(srcPunish); err != nil {
		return m, err
	} else if b != nil {
		if m.Disposals, err = official.ParsePunish(b); err != nil {
			return m, fmt.Errorf("解析 %s：%w", srcPunish, err)
		}
	}
	if b, err := latest(srcAltered); err != nil {
		return m, err
	} else if b != nil {
		if m.Altered, err = official.ParseAltered(b); err != nil {
			return m, fmt.Errorf("解析 %s：%w", srcAltered, err)
		}
	}
	return m, nil
}

// Periods 從三份官方清單（最近上市、終止上市、上市公司基本資料）的最新一版推導上市期間。
func Periods(root, manifest string) ([]listing.Period, error) {
	seen, err := rawstore.Seen(manifest)
	if err != nil {
		return nil, err
	}
	read := func(name, u string) ([]byte, error) {
		sha, ok := seen[u]
		if !ok {
			return nil, fmt.Errorf("%s：還沒有 %s 的快照", manifest, u)
		}
		return rawstore.Read(root, name, sha)
	}
	nl, err := read("twse_newlisting", urlNewlisting)
	if err != nil {
		return nil, err
	}
	dl, err := read("twse_delisted", urlDelisted)
	if err != nil {
		return nil, err
	}
	co, err := read("twse_companies", urlCompanies)
	if err != nil {
		return nil, err
	}
	return listing.Periods(nl, dl, co)
}

// Splits 解析全市場的分割回應（存在代號 "" 底下），依代號分組；沒有回應時回傳空 map。
func Splits(data map[string]map[string][]byte) (map[string][]events.Split, error) {
	splits := map[string][]events.Split{}
	b, ok := data[fm.DatasetSplit][""]
	if !ok {
		return splits, nil
	}
	all, err := events.ParseSplit(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fm.DatasetSplit, err)
	}
	for _, x := range all {
		splits[x.Code] = append(splits[x.Code], x)
	}
	return splits, nil
}
