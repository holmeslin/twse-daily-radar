package radar

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

var update = flag.Bool("update", false, "重寫 testdata 的 golden 檔")

// sampleEntries 是 16 檔虛構進場候選（9051～9066）：第 1 檔創新高，第 2 檔差一點點，第 5 檔沒有訊號日。
func sampleEntries() []Entry {
	var es []Entry
	for i := range 16 {
		near := dec("0.98").Sub(dec("0.001").Mul(decimal.NewFromInt(int64(i))))
		switch i {
		case 0:
			near = dec("1")
		case 1:
			near = dec("0.99999")
		}
		es = append(es, Entry{
			Code: fmt.Sprintf("90%02d", 51+i), Name: fmt.Sprintf("候選%02d", i), Rule: "C3", AvgValue: dec("123456789"),
			C3: C3{Near: near, Signal: ymd("2026-12-01"), SignalDays: 6 + i, SignalOK: i != 4},
		})
	}
	return es
}

// samplePage 是涵蓋所有區塊的虛構頁面：兩則警示、每種持股狀態各一列（兩檔加買）、16 檔進場、16 檔出場、兩個缺日。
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
	entries := sampleEntries()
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
			{Holding: Holding{Code: "9002", Rule: "C3"}, Entry: &entries[4], Name: "乙", State: Add, PnL: dec("2000"), PnLPct: dec("0.02"), PnLOK: true},
			{Holding: Holding{Code: "9005", Rule: "C3"}, Entry: &entries[1], Name: "戊", State: Add, Notes: []string{"融券擁擠 · 未驗證"}, PnL: dec("-300"), PnLPct: dec("-0.003"), PnLOK: true},
			{Holding: Holding{Code: "9003", Rule: "其他"}, Name: "丙", State: Hold, Days: 12, Notes: []string{"今天除權息"}, PnL: dec("1234567"), PnLPct: dec("0.125"), PnLOK: true},
			{Holding: Holding{Code: "9004", Rule: "其他"}, Name: "丁", State: Unknown, Reasons: []string{"最新一天缺資料"}},
		},
		Entries:   entries,
		C5Ready:   true,
		Excluded:  Exclusions{Exit: 3, Missing: 4, Short: 5, Gappy: 6, Untrusted: 7, Illiquid: 8, Expensive: 9, Crowded: 10},
		Exits:     exits,
		ExitTotal: 16,
		Gaps:      []time.Time{ymd("2026-11-03"), ymd("2026-11-17")},
	}
}

// rowOf 回傳含 code 那一列的 HTML。
func rowOf(t *testing.T, out, code string) string {
	t.Helper()
	_, row, ok := strings.Cut(out, "<td>"+code+"</td>")
	if !ok {
		t.Fatalf("輸出沒有代號 %s", code)
	}
	row, _, _ = strings.Cut(row, "</tr>")
	return row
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

func TestRenderEntries(t *testing.T) {
	out := render(t, samplePage())
	for _, s := range []string{"全市場進場 15 檔", "共 16 檔合格，顯示前 15 檔", "排除：出場事件 3、最新一天缺資料 4、歷史不足 5、52 週窗缺日過多 6、還原價不可信 7、流動性不足 8、一張超過 100 萬 9、融券擁擠 10", "C1 在第四段實作 · C2：缺資料"} {
		if !strings.Contains(out, s) {
			t.Errorf("輸出缺 %q", s)
		}
	}
	if strings.Contains(out, "9066") {
		t.Error("第 16 檔不該顯示")
	}
	if strings.Contains(out, "融券擁擠算不出來") {
		t.Error("數字為 0 的排除項目要省略")
	}
	_, tbl, _ := strings.Cut(out, `id="entries"`)
	tbl, _, _ = strings.Cut(tbl, "</table>")
	if n := strings.Count(tbl, "<tr>") - 1; n != 15 {
		t.Errorf("進場表 %d 列，要 15 列", n)
	}
	if row := rowOf(t, out, "9051"); !strings.Contains(row, ">1.000<") || !strings.Contains(row, ">2026-12-01<") || !strings.Contains(row, ">6<") {
		t.Errorf("第 1 檔要顯示創新高 1.000、訊號日與天數：%s", row)
	}
	if row := rowOf(t, out, "9052"); !strings.Contains(row, ">0.999<") || strings.Contains(row, "1.000") {
		t.Errorf("分數無條件捨去，0.99999 要顯示 0.999：%s", row)
	}
	if row := rowOf(t, out, "9055"); strings.Contains(row, "2026-12-01") || strings.Count(row, ">—<") != 2 {
		t.Errorf("沒有訊號日時兩欄都顯示「—」：%s", row)
	}
	// 加買表：分數取 Entry，已過天數取 SignalDays，沒有訊號日顯示「—」。
	if row := rowOf(t, out, "9005"); !strings.Contains(row, ">C3<") || !strings.Contains(row, ">0.999<") || !strings.Contains(row, ">7<") {
		t.Errorf("加買列要有規則、分數與已過天數：%s", row)
	}
	if row := rowOf(t, out, "9002"); !strings.Contains(row, ">0.976<") || strings.Count(row, ">—<") != 1 {
		t.Errorf("加買列沒有訊號日時，分數照常顯示、天數顯示「—」：%s", row)
	}
	if row := rowOf(t, out, "9005"); !strings.Contains(row, `<span class="sub">融券擁擠 · 未驗證</span>`) {
		t.Errorf("加買列要顯示註記：%s", row)
	}
	p := samplePage()
	p.Holdings = append(p.Holdings, HoldingRow{Holding: Holding{Code: "9006", Rule: "C3"}, Name: "己", State: Add, PnL: dec("1"), PnLPct: dec("0.01"), PnLOK: true})
	if row := rowOf(t, render(t, p), "9006"); strings.Count(row, ">—<") != 2 {
		t.Errorf("加買列沒有 Entry 時分數與已過交易日都顯示「—」：%s", row)
	}
	for _, s := range []string{">已過交易日<", "C3 門檻 0.95、出場 0.85、接近出場 0.90 · C5 排除前 20% · 流動性 NT$50M／NT$10 · 一張上限 NT$1M · 加買後單檔上限 NT$1M · 持有上限 40 個交易日"} {
		if !strings.Contains(out, s) {
			t.Errorf("輸出缺 %q", s)
		}
	}
	if strings.Contains(out, "N 天") {
		t.Error("天數欄位要寫「已過交易日」")
	}
	if strings.Contains(out, "名單僅供參考") {
		t.Error("來源新鮮時不顯示過期說明")
	}
	if strings.Contains(render(t, func() Page { p := samplePage(); p.Excluded = Exclusions{}; return p }()), "排除：") {
		t.Error("排除全為 0 時整行省略")
	}
}

func TestRenderNoEntries(t *testing.T) {
	p := samplePage()
	p.Entries, p.Excluded = nil, Exclusions{NoShort: 5}
	out := render(t, p)
	if strings.Contains(out, `id="entries"`) || strings.Contains(out, "檔合格") {
		t.Error("沒有候選時不畫進場表")
	}
	for _, s := range []string{"排除：融券擁擠算不出來 5", "C1 在第四段實作 · C2：缺資料"} {
		if !strings.Contains(out, s) {
			t.Errorf("輸出缺 %q", s)
		}
	}
	_, sec, _ := strings.Cut(out, "全市場進場")
	sec, _, _ = strings.Cut(sec, "全市場出場")
	if !strings.Contains(sec, `<p class="none">無</p>`) {
		t.Error("沒有候選時進場區要寫「無」")
	}
}

// C5 整段算不出來時，空名單不能看起來像「沒有合格的」：警示列與進場區都要說明。
func TestRenderC5NotReady(t *testing.T) {
	for _, c := range []struct {
		name string
		from time.Time
		want string
	}{
		{"快照不足", ymd("2026-12-15"), "融券擁擠尚無法計算（約 2026-12-15 起可算），今日不產生進場名單"},
		{"今天算不出來", ymd("2026-12-10"), "融券擁擠今天算不出來，今日不產生進場名單"},
	} {
		p := samplePage()
		p.Entries, p.C5Ready, p.C5From = nil, false, c.from
		out := render(t, p)
		if !strings.Contains(out, "<li>"+c.want+"</li>") {
			t.Errorf("%s：警示列缺 %q", c.name, c.want)
		}
		_, sec, _ := strings.Cut(out, "全市場進場")
		sec, _, _ = strings.Cut(sec, "全市場出場")
		if !strings.Contains(sec, `<p class="none">`+c.want+"</p>") || strings.Contains(sec, `<p class="none">無</p>`) {
			t.Errorf("%s：進場區要以 %q 取代「無」", c.name, c.want)
		}
	}
	if out := render(t, samplePage()); strings.Contains(out, "今日不產生進場名單") {
		t.Error("C5 可算時不該有說明")
	}
}

func TestRenderEntryStale(t *testing.T) {
	p := samplePage()
	p.EntryStale = true
	if !strings.Contains(render(t, p), "資料過期或出場檢查來源不新鮮，名單僅供參考") {
		t.Error("名單過期要加說明")
	}
}

func TestExcluded(t *testing.T) {
	got := excluded(Exclusions{1, 2, 3, 4, 5, 6, 7, 8, 9})
	const want = "排除：出場事件 1、最新一天缺資料 2、歷史不足 3、52 週窗缺日過多 4、還原價不可信 5、流動性不足 6、一張超過 100 萬 7、融券擁擠 8、融券擁擠算不出來 9"
	if got != want {
		t.Errorf("excluded = %q，要 %q", got, want)
	}
	if got := excluded(Exclusions{}); got != "" {
		t.Errorf("全為 0 時要空字串，得到 %q", got)
	}
}

func TestScore(t *testing.T) {
	for _, c := range []struct{ in, want string }{{"1", "1.000"}, {"0.99999", "0.999"}, {"0.9505", "0.950"}, {"0.95", "0.950"}} {
		if got := score(dec(c.in)); got != c.want {
			t.Errorf("score(%s) = %q，要 %q", c.in, got, c.want)
		}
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
