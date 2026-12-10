package daily

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/bars"
	"github.com/holmeslin/twse-daily-radar/internal/events"
	fm "github.com/holmeslin/twse-daily-radar/internal/finmind"
)

// Hist 是一檔股票從 FinMind 組出的歷史價格與公司行動。
type Hist struct {
	Prices []bars.Price
	// Actions 是股利政策、減資、分割的公司行動，不含 Filled。
	Actions []backtest.Action
	// Filled 是股利政策表缺列、改由公告參考價推算的除權息。
	Filled map[time.Time]backtest.Action
	// ExRights 是除權息結果表（日期已順延）。
	ExRights []events.ExRight
	// Limits 是除權息、減資、分割當天公告的漲跌停，以 YYYY-MM-DD 為鍵。
	Limits map[string]bars.Limit
	// Resume 是減資、分割後恢復交易的日子。
	Resume []time.Time
	// Moved 是遇休市順延到下一個交易日的事件數。
	Moved int
}

// AllActions 回傳 Actions 加上 Filled（依日期排序）。
func (h Hist) AllActions() []backtest.Action {
	filled := slices.SortedFunc(maps.Values(h.Filled), func(a, b backtest.Action) int { return a.ExDate.Compare(b.ExDate) })
	return slices.Concat(h.Actions, filled)
}

// History 從各 dataset 的最新回應組出一檔股票的歷史：事件日遇休市順延到 cal 的下一個交易日；
// 股利政策表缺列的除權息日，用公告參考價推算調整。splits 是這一檔的分割，不會被修改。
func History(code string, data map[string]map[string][]byte, splits []events.Split, cal []time.Time) (Hist, error) {
	var h Hist
	b, ok := data[fm.DatasetPrice][code]
	if !ok {
		return h, fmt.Errorf("%s %s: 沒有回應", fm.DatasetPrice, code)
	}
	ps, err := bars.ParseFinMind(b)
	if err != nil {
		return h, fmt.Errorf("%s %s: %w", fm.DatasetPrice, code, err)
	}
	h.Prices = ps
	var exr []events.ExRight
	var reds []events.Reduction
	var acts []backtest.Action
	if b, ok := data[fm.DatasetExRight][code]; ok {
		if exr, err = events.ParseDividendResult(b); err != nil {
			return h, fmt.Errorf("%s %s: %w", fm.DatasetExRight, code, err)
		}
	}
	if b, ok := data[fm.DatasetReduction][code]; ok {
		if reds, err = events.ParseCapitalReduction(b); err != nil {
			return h, fmt.Errorf("%s %s: %w", fm.DatasetReduction, code, err)
		}
	}
	if b, ok := data[fm.DatasetDividend][code]; ok {
		if acts, err = events.ParseDividend(b); err != nil {
			return h, fmt.Errorf("%s %s: %w", fm.DatasetDividend, code, err)
		}
	}
	roll := func(day *time.Time) {
		if t, ok := events.NextTradingDay(cal, *day); ok && !t.Equal(*day) {
			*day = t
			h.Moved++
		}
	}
	for i := range exr {
		roll(&exr[i].Date)
	}
	for i := range reds {
		roll(&reds[i].Date)
	}
	spl := slices.Clone(splits)
	for i := range spl {
		roll(&spl[i].Date)
	}
	for i := range acts {
		roll(&acts[i].ExDate)
	}
	// 股利政策表沒有的除權息日，從公告參考價取得調整。
	policy := map[time.Time]bool{}
	for _, a := range acts {
		policy[a.ExDate] = true
	}
	filled := map[time.Time]backtest.Action{}
	for _, x := range exr {
		if !policy[x.Date] && x.Reference.IsPositive() && !x.Reference.Equal(x.Before) {
			filled[x.Date] = x.Action()
		}
	}
	pub := map[string]bars.Limit{}
	for _, x := range exr {
		pub[x.Date.Format(time.DateOnly)] = bars.Limit{Up: x.Up, Down: x.Down}
	}
	for _, x := range reds {
		pub[x.Date.Format(time.DateOnly)] = bars.Limit{Up: x.Up, Down: x.Down}
		acts = append(acts, x.Action())
	}
	resume := make([]time.Time, 0, len(reds)+len(spl))
	for _, x := range reds {
		resume = append(resume, x.Date)
	}
	for _, x := range spl {
		pub[x.Date.Format(time.DateOnly)] = bars.Limit{Up: x.Up, Down: x.Down}
		acts = append(acts, x.Action())
		resume = append(resume, x.Date)
	}
	h.Actions, h.Filled, h.ExRights, h.Limits, h.Resume = acts, filled, exr, pub, resume
	return h, nil
}
