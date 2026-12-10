package backtest

import (
	"fmt"
	"sort"
	"time"
)

// 滾動驗證：訓練 3 年、測試 1 年（擁有者決定，2026-12-08）。
const (
	trainYears = 3
	testYears  = 1
)

// Window 是一段交易日，From 與 To 都含在內。
type Window struct{ From, To time.Time }

// Fold 是一次滾動驗證：Train 結束後空出 gap 個交易日，Test 才開始。
type Fold struct{ Train, Test Window }

// Folds 從 start（第一個訓練窗的起點）切出所有完整的訓練／測試窗。
// 邊界一律由 start 加整年推算，不從上一窗的交易日累加，避免逐窗漂移。
// gap 是訓練窗最後一天與測試窗第一天「之間」的交易日數，應等於最長持有期：
// 訓練窗內進場的部位，最晚在進場後第 gap 個交易日開盤賣出，落在測試窗之前。
// 資料不足一整年的最後一個測試窗不切（窗長會隨資料每天變動）。
// shortcut: 跌停或停牌賣不掉的部位可能抱超過最長持有期，空窗擋不住；要嚴格時改成依實際出場日排除。
func Folds(days []time.Time, start time.Time, gap int) ([]Fold, error) {
	if gap < 1 {
		return nil, fmt.Errorf("gap %d: must be at least 1 session", gap)
	}
	first := func(t time.Time) int { return sort.Search(len(days), func(i int) bool { return !days[i].Before(t) }) }
	var out []Fold
	for k := trainYears; ; k += testYears {
		testFrom, testEnd := start.AddDate(k, 0, 0), start.AddDate(k+testYears, 0, 0)
		if len(days) == 0 || days[len(days)-1].Before(testEnd) {
			return out, nil // 最後一年不完整
		}
		a, b := first(testFrom), first(testEnd)-1
		trainFrom := first(start.AddDate(k-trainYears, 0, 0))
		trainTo := a - 1 - gap
		if trainTo < trainFrom {
			return nil, fmt.Errorf("fold testing from %s: gap %d leaves no training days", testFrom.Format(time.DateOnly), gap)
		}
		out = append(out, Fold{
			Train: Window{days[trainFrom], days[trainTo]},
			Test:  Window{days[a], days[b]},
		})
	}
}
