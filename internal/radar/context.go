// Package radar 是盤前雷達：由 daily.Market 與持股檔產生當天的出場事件與持股建議。
package radar

import (
	"fmt"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/holmeslin/twse-daily-radar/internal/daily"
)

// Taipei 是臺北時間。臺灣沒有夏令時間，固定時區讓 CI 不依賴 tzdata。
var Taipei = time.FixedZone("Asia/Taipei", 8*3600)

// Sources 是雷達用到的來源，頁首只列這些。
var Sources = []string{
	"twse_stock_day_all", "twse_price_limits", "twse_mi_margn", "twse_halt",
	"twse_punish", "twse_altered_trading", "twse_exdiv_notice",
}

// SourceNames 是來源在警示與頁首顯示的中文名稱。
var SourceNames = map[string]string{
	"twse_stock_day_all": "日成交", "twse_price_limits": "漲跌停表", "twse_mi_margn": "融券", "twse_halt": "暫停交易",
	"twse_punish": "處置", "twse_altered_trading": "變更交易", "twse_exdiv_notice": "除權息預告",
}

// Warning 是頁首的一則警示。
type Warning struct{ Text string }

// UseDay 回傳預期使用日（UTC 午夜）：臺北時間 15:00 以後是下一個交易日，
// 否則是當天；當天不是交易日時也是下一個交易日。
func UseDay(now time.Time, h calendar.Holidays) time.Time {
	t := now.In(Taipei)
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	if t.Hour() >= 15 || !h.IsTradingDay(d) {
		return h.Next(d)
	}
	return d
}

// Check 檢查資料新鮮度與來源狀態。fresh 為真當且僅當最後一天正好是預期使用日的前一個交易日。
// 警示順序固定：資料過期、休市日、來源（依 Sources 順序）、缺日（只算最近 20 個交易日）、漲跌停表。
func Check(m daily.Market, use time.Time) (fresh bool, warns []Warning) {
	warn := func(format string, a ...any) { warns = append(warns, Warning{fmt.Sprintf(format, a...)}) }

	prev := m.Holidays.Prev(use)
	fresh = m.LastDay.Equal(prev)
	if !fresh {
		warn("資料過期：最新資料是 %s，預期使用日是 %s", m.LastDay.Format(time.DateOnly), use.Format(time.DateOnly))
	}
	if !m.Holidays.HasYear(use.Year()) {
		warn("休市日檔沒有 %d 年的資料，交易日只扣週末", use.Year())
	}
	for _, s := range Sources {
		if SourceFresh(m, s, use) {
			continue
		}
		st := m.Status[s]
		if st.LastSuccess.IsZero() {
			warn("來源 %s：從未成功", SourceNames[s])
		} else {
			warn("來源 %s：最後成功 %s", SourceNames[s], st.LastSuccess.In(Taipei).Format("2006-01-02 15:04"))
		}
	}
	// 只算最後 avgDays 個交易日內的缺日（與均成交金額同一個窗）；更早的缺日只列在頁尾。
	from := m.LastDay
	for range avgDays - 1 {
		from = m.Holidays.Prev(from)
	}
	recent := 0
	for _, g := range m.Gaps {
		if !g.Before(from) && !g.After(m.LastDay) {
			recent++
		}
	}
	if recent > 0 {
		warn("缺日 %d 天", recent)
	}
	if m.SkippedLimits > 0 {
		warn("漲跌停表有 %d 個版本解析失敗", m.SkippedLimits)
	}
	return fresh, warns
}

// SourceFresh 回報來源 s 是否趕得上預期使用日 use：前一個交易日臺北 14:00 之後有成功的擷取，
// 且最近一次沒有錯誤。趕得上那天收盤後的資料才算。
func SourceFresh(m daily.Market, s string, use time.Time) bool {
	prev := m.Holidays.Prev(use)
	due := time.Date(prev.Year(), prev.Month(), prev.Day(), 14, 0, 0, 0, Taipei)
	st, ok := m.Status[s]
	return ok && st.LastError == "" && !st.LastSuccess.Before(due)
}
