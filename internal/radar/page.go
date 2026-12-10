package radar

import (
	_ "embed"
	"html/template"
	"io"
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

// Page 是盤前雷達頁面的全部輸入。Exits 依排序傳入，頁面只顯示前 15 檔；ExitTotal 是有事件的總檔數。
type Page struct {
	Use, DataDay time.Time
	Sources      []SourceLine
	Warnings     []Warning
	Holdings     []HoldingRow
	HoldingsErr  bool
	NoHoldings   bool
	Exits        []Exit
	ExitTotal    int
	Gaps         []time.Time
}

// exitShown 是全市場出場清單顯示的檔數。
const exitShown = 15

//go:embed page.html.tmpl
var pageHTML string

var pageTmpl = template.Must(template.New("page").Funcs(template.FuncMap{
	"date":     func(t time.Time) string { return t.Format(time.DateOnly) },
	"money":    money,
	"pct":      pct,
	"millions": millions,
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
	return pageTmpl.Execute(w, struct {
		Page
		Sell, Add, Hold, Unknown []HoldingRow
		ShownExits               []Exit
		Shown, MaxHoldDays       int
	}{p, by[Sell], by[Add], by[Hold], by[Unknown], p.Exits[:min(len(p.Exits), exitShown)], exitShown, MaxHoldDays})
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
