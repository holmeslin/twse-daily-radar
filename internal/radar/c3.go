package radar

import (
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/shopspring/decimal"
)

// Theta 是 C3 進場的 NEAR 門檻（暫定）；持股跌破 C3Exit 建議賣出，介於 C3Exit 與 C3Near 之間加註接近出場。
var (
	Theta  = decimal.RequireFromString("0.95")
	C3Exit = Theta.Sub(decimal.RequireFromString("0.10"))
	C3Near = Theta.Sub(decimal.RequireFromString("0.05"))
)

const (
	nearDays    = 252                      // 52 週窗長：日 K 加缺日
	nearMinBars = (95*nearDays + 99) / 100 // 窗內至少要有的日 K，252 的 95% 無條件進位
)

// NearAt 回傳第 i 根日 K 的 NEAR（還原收盤 ÷ 52 週窗內還原收盤的最高值），不四捨五入。
// why 為空表示算得出來；否則是「歷史不足」「52 週窗缺日過多」「還原價不可信」「沒有成交」之一。
// 窗從第 i 根往前數，日 K 與 Gaps 中不在 Dates 裡的缺日合計達 nearDays 時停（Partial 日只算日 K）。
// s.Gaps 必須已排序（Splice 保證）。
func NearAt(s daily.Series, i int) (near decimal.Decimal, why string) {
	k, _ := slices.BinarySearchFunc(s.Gaps, s.Dates[i], time.Time.Compare)
	if k < len(s.Gaps) && s.Gaps[k].Equal(s.Dates[i]) {
		k++
	}
	// k 是 Gaps 中不晚於第 i 根的缺日數；由後往前吃，晚於第 j 根的缺日都不在 Dates 裡。
	n, start := 0, -1
	for j := i; j >= 0 && start < 0; j-- {
		for ; k > 0 && s.Gaps[k-1].After(s.Dates[j]); k-- {
			n++
		}
		if k > 0 && s.Gaps[k-1].Equal(s.Dates[j]) {
			k-- // Partial 日：已在 Dates 裡，只算日 K
		}
		if n++; n >= nearDays {
			start = j
		}
	}
	switch {
	case start < 0:
		return decimal.Zero, "歷史不足"
	case i-start+1 < nearMinBars:
		return decimal.Zero, "52 週窗缺日過多"
	}
	for _, u := range s.Untrusted {
		if !u.Before(s.Dates[start]) && !u.After(s.Dates[i]) {
			return decimal.Zero, "還原價不可信"
		}
	}
	if !s.AdjClose[i].IsPositive() {
		return decimal.Zero, "沒有成交"
	}
	// 最後一根為正，窗內最高值必為正，除數不會是零。
	return s.AdjClose[i].Div(decimal.Max(s.AdjClose[start], s.AdjClose[start+1:i+1]...)), ""
}

// C3 是一檔股票最後一根日 K 的 C3 狀態。Signal 是 NEAR 連續不低於 Theta 的起點，
// SignalDays 是它到最後一根之間的日 K 數（最後一根當天為 0）；SignalOK 為 false 時兩者沒有意義。
type C3 struct {
	Near       decimal.Decimal
	Signal     time.Time
	SignalDays int
	SignalOK   bool
}

// C3Of 以最後一根日 K 計算；第二個回傳值同 NearAt 的 why。
// 訊號日只在 NEAR ≥ Theta 時有意義：往前找 NEAR 連續不低於 Theta 的起點，最多回看 nearDays 根。
// 前一根沒有成交算跌破；其他算不出來的原因（歷史不足、缺日、不可信）看不出有沒有跌破，SignalOK 為 false。
func C3Of(s daily.Series) (C3, string) {
	if len(s.Dates) == 0 {
		return C3{}, "歷史不足"
	}
	last := len(s.Dates) - 1
	near, why := NearAt(s, last)
	if why != "" {
		return C3{}, why
	}
	c := C3{Near: near}
	if near.LessThan(Theta) {
		return c, ""
	}
	for k := 1; k <= nearDays && last-k >= 0; k++ {
		n, why := NearAt(s, last-k)
		if why == "" && n.GreaterThanOrEqual(Theta) {
			continue
		}
		if why == "" || why == "沒有成交" {
			c.Signal, c.SignalDays, c.SignalOK = s.Dates[last-k+1], k-1, true
		}
		break
	}
	return c, ""
}
