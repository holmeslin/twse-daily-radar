package radar

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "重寫 testdata 的 golden 檔")

// samplePage 是涵蓋所有區塊的虛構頁面：兩則警示、每種持股狀態各一列、16 檔出場、兩個缺日。
func samplePage() Page {
	var exits []Exit
	for i := range 16 {
		e := Exit{Code: fmt.Sprintf("90%02d", 20+i), Name: fmt.Sprintf("虛構%02d", i), Kinds: []ExitKind{Disposal}, AvgValue: dec("123456789"), AvgOK: true}
		if i == 0 {
			e.Kinds = []ExitKind{Halt, LimitDown}
		}
		if i == 2 {
			e.AvgOK = false
		}
		if i == 3 {
			e.AvgValue = dec("400000")
		}
		exits = append(exits, e)
	}
	return Page{
		Use:     ymd("2026-12-11"),
		DataDay: ymd("2026-12-10"),
		Sources: []SourceLine{
			{Name: "twse_stock_day_all", OK: true},
			{Name: "twse_halt", OK: false, LastSuccess: ymd("2026-12-08")},
		},
		Warnings: []Warning{{"來源 暫停交易：最後成功 2026-12-08 21:00"}, {"缺日 2 天"}},
		Holdings: []HoldingRow{
			{Holding: Holding{Code: "9001", Rule: "C3"}, Name: "甲", State: Sell, Reasons: []string{"處置", "前日跌停"}, Notes: []string{"股數可能需要更新"}, PnL: dec("-12345.6"), PnLPct: dec("-0.0834"), PnLOK: true},
			{Holding: Holding{Code: "9002", Rule: "C1"}, Name: "乙", State: Add, PnL: dec("2000"), PnLPct: dec("0.02"), PnLOK: true},
			{Holding: Holding{Code: "9003", Rule: "其他"}, Name: "丙", State: Hold, Days: 12, Notes: []string{"今天除權息"}, PnL: dec("1234567"), PnLPct: dec("0.125"), PnLOK: true},
			{Holding: Holding{Code: "9004", Rule: "其他"}, Name: "丁", State: Unknown, Reasons: []string{"最新一天缺資料"}},
		},
		Exits:     exits,
		ExitTotal: 16,
		Gaps:      []time.Time{ymd("2026-11-03"), ymd("2026-11-17")},
	}
}

func render(t *testing.T, p Page) string {
	t.Helper()
	var b bytes.Buffer
	if err := Render(&b, p); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestRenderGolden(t *testing.T) {
	out := render(t, samplePage())
	const golden = "testdata/page.golden.html"
	if *update {
		if err := os.WriteFile(golden, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Errorf("輸出與 %s 不同，確認後用 -update 重寫", golden)
	}

	if !strings.Contains(out, `<html lang="zh-Hant">`) {
		t.Error(`缺 lang="zh-Hant"`)
	}
	for _, bad := range []string{"http://", "https://", "<link", "@import", "linear-gradient", "box-shadow"} {
		if strings.Contains(out, bad) {
			t.Errorf("輸出含 %q", bad)
		}
	}
	_, exitTable, _ := strings.Cut(out, `id="exits"`)
	exitTable, _, _ = strings.Cut(exitTable, "</table>")
	if n := strings.Count(exitTable, "<tr>") - 1; n != 15 {
		t.Errorf("出場表 %d 列，要 15 列", n)
	}
	for _, s := range []string{"共 16 檔有事件，顯示前 15 檔", "2026-11-03、2026-11-17", `data-use="2026-12-11" data-day="2026-12-10"`, `role="alert"`} {
		if !strings.Contains(out, s) {
			t.Errorf("輸出缺 %q", s)
		}
	}
	if !strings.Contains(out, `<li>缺日 2 天</li>`) {
		t.Error("警示列缺警示")
	}

	p := samplePage()
	p.Warnings = nil
	out = render(t, p)
	if !strings.Contains(out, `<ul id="warn" class="warn" role="alert" hidden></ul>`) {
		t.Error("沒有警示時要保留空的隱藏警示容器")
	}
}

func TestRenderNoExits(t *testing.T) {
	p := samplePage()
	p.Exits, p.ExitTotal = nil, 0
	out := render(t, p)
	if strings.Contains(out, "共 0 檔") || strings.Contains(out, `id="exits"`) {
		t.Error("沒有出場事件時只寫「無」")
	}
}

func TestRenderEscapes(t *testing.T) {
	p := samplePage()
	p.Holdings[0].Name = `<b>"甲"&`
	p.Holdings[0].Reasons = []string{`<i>"原因"&`}
	p.Warnings = []Warning{{`<u>"警示"&`}}
	out := render(t, p)
	for _, raw := range []string{`<b>`, `<i>`, `<u>`, `"甲"`, `"原因"`, `"警示"`, `"&`} {
		if strings.Contains(out, raw) {
			t.Errorf("輸出含未跳脫的 %q", raw)
		}
	}
}

func TestSourceNames(t *testing.T) {
	for _, s := range Sources {
		if SourceNames[s] == "" {
			t.Errorf("來源 %s 沒有中文名稱", s)
		}
	}
	out := render(t, samplePage())
	if !strings.Contains(out, `日成交 · <span class="fail">暫停交易 失敗</span>`) {
		t.Error("頁首要顯示來源中文名稱")
	}
}

func TestRenderNoHoldings(t *testing.T) {
	p := samplePage()
	p.Holdings, p.NoHoldings = nil, true
	out := render(t, p)
	if !strings.Contains(out, "沒有持股資料") || strings.Contains(out, `id="holdings-table"`) {
		t.Error("沒有持股時只寫「沒有持股資料」，不出現持股表")
	}
}

func TestRenderHoldingsErr(t *testing.T) {
	p := samplePage()
	p.Holdings, p.HoldingsErr = nil, true
	out := render(t, p)
	if !strings.Contains(out, "持股檔有錯誤，詳見 radar/run.log") || strings.Contains(out, `id="holdings-table"`) {
		t.Error("持股檔有錯誤時只寫錯誤說明，不出現持股表")
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"0", "0"}, {"999.4", "+999"}, {"1000", "+1,000"}, {"-1234567.5", "-1,234,568"}, {"0.4", "0"}, {"-0.4", "0"},
	} {
		if got := money(dec(c.in)); got != c.want {
			t.Errorf("money(%s) = %q，要 %q", c.in, got, c.want)
		}
	}
	for _, c := range []struct{ in, want string }{
		{"0.0834", "+8.3%"}, {"-0.0834", "-8.3%"}, {"0.0004", "0.0%"}, {"-0.0004", "0.0%"},
	} {
		if got := pct(dec(c.in)); got != c.want {
			t.Errorf("pct(%s) = %q，要 %q", c.in, got, c.want)
		}
	}
	if got := millions(dec("1234567890"), true); got != "1,235" {
		t.Errorf("millions = %q", got)
	}
	for _, v := range []string{"0", "999999"} {
		if got := millions(dec(v), true); got != "<1" {
			t.Errorf("millions(%s) = %q，要「<1」", v, got)
		}
	}
	if got := millions(dec("1000000"), true); got != "1" {
		t.Errorf("millions(1000000) = %q", got)
	}
	if got := millions(dec("1"), false); got != "—" {
		t.Errorf("millions 算不出來 = %q", got)
	}
}
