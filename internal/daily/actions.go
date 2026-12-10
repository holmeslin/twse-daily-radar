// Package daily 把每日快照整理成逐日資料：公司行動、前向還原收盤、缺日清單。
package daily

import (
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/limits"
	"github.com/shopspring/decimal"
)

const (
	// KindExRight 表示預告表（TWT48U）有這一天的除權息。
	KindExRight = "exright"
	// KindImplied 表示預告表沒有，但參考價與前收相差一個 tick 以上，例如減資、面額變更、分割。
	KindImplied = "implied"
)

// Event 是一筆公司行動，Cash 恆為零：一律用隱含比例還原。
type Event struct {
	backtest.Action
	Kind string
}

// Detect 比較當日參考價與前一日收盤，相差至少一個 tick 就是公司行動。
// 比例是前收 ÷ 參考價，現金股利、減資、分割都用同一個式子還原。
// prevClose 或 ref 不是正數時回傳 false。
func Detect(code string, date time.Time, prevClose, ref decimal.Decimal, noticed bool) (Event, bool) {
	if !prevClose.IsPositive() || !ref.IsPositive() {
		return Event{}, false
	}
	if ref.Sub(prevClose).Abs().LessThan(limits.Tick(prevClose, date)) {
		return Event{}, false
	}
	kind := KindImplied
	if noticed {
		kind = KindExRight
	}
	// 16 位小數，與 adjust.Forward 的除法精度一致。
	return Event{Action: backtest.Action{Code: code, ExDate: date, Ratio: prevClose.DivRound(ref, 16)}, Kind: kind}, true
}
