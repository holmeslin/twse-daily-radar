package radar

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// SourceLine 是頁首的一個來源狀態。
type SourceLine struct {
	Name        string
	OK          bool
	LastSuccess time.Time
}

// Page 是盤前雷達頁面的全部輸入。Entries 與 Exits 依排序傳入，頁面只顯示前 Shown 檔；ExitTotal 是有事件的總檔數。
// Excluded 是進場名單的排除統計；EntryStale 為 true 表示資料過期或出場檢查來源不新鮮，名單只供參考。
// C5Ready 為 false 表示 C5 整段算不出來（名單必然是空的）；C5From 是預計可算的資料日。
type Page struct {
	Use, DataDay time.Time
	Sources      []SourceLine
	Warnings     []Warning
	Holdings     []HoldingRow
	HoldingsErr  bool
	NoHoldings   bool
	Entries      []Entry
	Excluded     Exclusions
	EntryStale   bool
	C5Ready      bool
	C5From       time.Time
	Exits        []Exit
	ExitTotal    int
	Gaps         []time.Time
}

// Shown 是全市場進場與出場清單各顯示的檔數。
const Shown = 15

//go:embed page.html.tmpl
var pageHTML string

var pageTmpl = template.Must(template.New("page").Funcs(template.FuncMap{
	"date":     func(t time.Time) string { return t.Format(time.DateOnly) },
	"money":    money,
	"pct":      pct,
	"millions": millions,
	"score":    score,
	"excluded": excluded,
	"tone":     tone,
	"join":     strings.Join,
	"kinds": func(ks []ExitKind) string {
		s := make([]string, len(ks))
		for i, k := range ks {
			s[i] = k.String()
		}
		return strings.Join(s, "、")
	},
	"dates": func(ts []time.Time) string {
		s := make([]string, len(ts))
		for i, t := range ts {
			s[i] = t.Format(time.DateOnly)
		}
		return strings.Join(s, "、")
	},
	"inc": func(i int) int { return i + 1 },
	"source": func(id string) string {
		if n, ok := SourceNames[id]; ok {
			return n
		}
		return id
	},
}).Parse(pageHTML))

// Render 寫出頁面。內容只隨 p 改變。
func Render(w io.Writer, p Page) error {
	by := map[State][]HoldingRow{}
	for _, r := range p.Holdings {
		by[r.State] = append(by[r.State], r)
	}
	var c5 string
	if !p.C5Ready {
		c5 = "融券擁擠今天算不出來，今日不產生進場名單"
		if p.C5From.After(p.DataDay) {
			c5 = "融券擁擠尚無法計算（約 " + p.C5From.Format(time.DateOnly) + " 起可算），今日不產生進場名單"
		}
		p.Warnings = append(slices.Clone(p.Warnings), Warning{c5})
	}
	return pageTmpl.Execute(w, struct {
		Page
		Sell, Add, Hold, Unknown []HoldingRow
		ShownEntries             []Entry
		ShownExits               []Exit
		Shown                    int
		C5Msg, Params            string
	}{p, by[Sell], by[Add], by[Hold], by[Unknown], p.Entries[:min(len(p.Entries), Shown)], p.Exits[:min(len(p.Exits), Shown)], Shown, c5, params()})
}

// params 是頁尾的暫定參數，由規則常數產生。
func params() string {
	m := func(d decimal.Decimal) string { return "NT$" + d.Shift(-6).String() + "M" }
	return fmt.Sprintf("C3 門檻 %s、出場 %s、接近出場 %s · C5 排除前 %d%% · 流動性 %s／NT$%s · 一張上限 %s · 加買後單檔上限 %s · 持有上限 %d 個交易日",
		Theta.StringFixed(2), C3Exit.StringFixed(2), C3Near.StringFixed(2), CrowdedPct, m(minAvgValue), minClose, m(maxLotValue), m(addCap), MaxHoldDays)
}

// money 回傳四捨五入到元、有千分位與正負號的金額；零不加正負號。
func money(d decimal.Decimal) string {
	d = d.Round(0)
	return sign(d) + grouped(d.Abs().String())
}

// pct 把比例寫成帶正負號、一位小數的百分比。
func pct(d decimal.Decimal) string {
	d = d.Shift(2).Round(1)
	return sign(d) + d.Abs().StringFixed(1) + "%"
}

// millions 把元換成百萬元整數；算不出來寫「—」，不到 1 百萬寫「<1」，不顯示成 0。
func millions(d decimal.Decimal, ok bool) string {
	if !ok {
		return "—"
	}
	if d.LessThan(decimal.New(1, 6)) {
		return "<1"
	}
	return grouped(d.Shift(-6).Round(0).String())
}

// score 把 NEAR 無條件捨去到小數 3 位，所以 1.000 一定是真的創新高。
func score(d decimal.Decimal) string { return d.Truncate(3).StringFixed(3) }

// excluded 回傳進場名單的排除統計說明，數字為 0 的項目省略，全為 0 時回傳空字串。
func excluded(e Exclusions) string {
	var parts []string
	for _, x := range []struct {
		label string
		n     int
	}{
		{"出場事件", e.Exit}, {"最新一天缺資料", e.Missing}, {"歷史不足", e.Short}, {"52 週窗缺日過多", e.Gappy},
		{"還原價不可信", e.Untrusted}, {"流動性不足", e.Illiquid}, {"一張超過 100 萬", e.Expensive},
		{"融券擁擠", e.Crowded}, {"融券擁擠算不出來", e.NoShort},
	} {
		if x.n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", x.label, x.n))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "排除：" + strings.Join(parts, "、")
}

// tone 回傳損益的顏色 class：紅漲綠跌，以顯示的整數金額為準。
func tone(d decimal.Decimal) string {
	switch d.Round(0).Sign() {
	case 1:
		return "up"
	case -1:
		return "down"
	}
	return ""
}

func sign(d decimal.Decimal) string {
	switch d.Sign() {
	case 1:
		return "+"
	case -1:
		return "-"
	}
	return ""
}

// grouped 對非負整數字串加千分位。
func grouped(s string) string {
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
