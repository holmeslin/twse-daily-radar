package radar

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
)

// 測試資料一律手寫，代號、股數、價格皆為虛構。

const header = "code,shares,first_buy_date,avg_cost,rule\n"

func TestParseHoldings(t *testing.T) {
	hs, err := ParseHoldings(strings.NewReader(header + "9001,1000,2026-12-01,50.5,其他\n9002,2000,2026-11-30,30,C3\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 2 || hs[0].Code != "9001" || hs[0].Shares != 1000 || !hs[0].FirstBuy.Equal(ymd("2026-12-01")) ||
		!hs[0].AvgCost.Equal(dec("50.5")) || hs[0].Rule != "其他" || hs[1].Rule != "C3" {
		t.Errorf("ParseHoldings = %+v", hs)
	}

	for _, in := range []string{"", header} {
		if hs, err := ParseHoldings(strings.NewReader(in)); err != nil || len(hs) != 0 {
			t.Errorf("空檔 %q：%v %v，要空切片、無錯誤", in, hs, err)
		}
	}

	for _, c := range []struct{ row, field, bad string }{
		{"9001,abc,2026-12-01,50,其他", "shares", "abc"},
		{"9001,1000,2026/12/01,50,其他", "first_buy_date", "2026/12/01"},
		{"9001,1000,2026-12-01,50,C9", "rule", "C9"},
		{"9001,1000,2026-12-01,-5,其他", "avg_cost", "-5"},
		{"9001,0,2026-12-01,50,其他", "shares", ",0,"},
	} {
		_, err := ParseHoldings(strings.NewReader(header + c.row + "\n9002,1000,2026-12-01,50,其他\n"))
		if err == nil || !strings.Contains(err.Error(), "第 2 列") || !strings.Contains(err.Error(), c.field) || strings.Contains(err.Error(), c.bad) {
			t.Errorf("%s：錯誤 %v，要含「第 2 列」與 %s、不含欄位值", c.row, err, c.field)
		}
	}

	_, err = ParseHoldings(strings.NewReader(header + "9001,1000,2026-12-01,50,其他\n9001,2000,2026-12-02,60,其他\n"))
	if err == nil || !strings.Contains(err.Error(), "第 2 列") || !strings.Contains(err.Error(), "code") {
		t.Errorf("代號重複：錯誤 %v", err)
	}

	// 空白行不算列，但列號要對應檔案的實際行號。
	_, err = ParseHoldings(strings.NewReader(header + "9001,1000,2026-12-01,50,其他\n\n9002,abc,2026-12-01,50,其他\n"))
	if err == nil || !strings.Contains(err.Error(), "第 4 列") {
		t.Errorf("空白行之後的錯誤列：錯誤 %v，要含「第 4 列」", err)
	}

	if _, err := ParseHoldings(strings.NewReader("code,shares\n9001,1000\n")); err == nil {
		t.Error("表頭不對應該回傳錯誤")
	}
}

// withAdj 讓還原價等於收盤價。
func withAdj(s daily.Series) daily.Series {
	s.AdjClose = slices.Clone(s.Close)
	return s
}

func TestClassify(t *testing.T) {
	use, last := ymd("2026-12-22"), ymd("2026-12-21")
	buy := ymd("2026-12-18") // 週五，到 12-22 是第 2 個交易日
	s := func(close string) daily.Series { return withAdj(mkSeries(20, last, 100, close, close)) }

	untrusted := s("50")
	untrusted.Untrusted = []time.Time{last}
	adjusted := s("50")
	for i := range 5 { // FirstBuy 之後才除權息：FirstBuy 當天的還原比例與最後一天不同
		adjusted.AdjClose[i+12] = dec("45")
	}
	exDiv := s("50")
	exDiv.Events = []daily.Event{{Action: backtest.Action{Code: "9012", ExDate: use}}}

	m := daily.Market{
		LastDay: last,
		Names:   map[string]string{"9002": "虛構加買"},
		Series: map[string]daily.Series{
			"9001": s("50"), "9002": s("50"), "9003": s("50"), "9004": s("600"), "9005": s("50"),
			"9006": untrusted, "9007": adjusted, "9008": s("55"), "9009": s("50"), "9010": s("50"),
			"9011": withAdj(mkSeries(20, ymd("2026-12-18"), 100, "50", "50")), "9012": exDiv,
			"0050": s("50"), "9013": s("50"), "9014": s("0"),
		},
	}
	for code := range m.Series {
		if code != "9013" { // 9013 沒有上市期間
			m.Periods = append(m.Periods, listing.Period{Code: code, From: ymd("2020-01-01")})
		}
	}
	h := func(code, rule string) Holding {
		return Holding{Code: code, Shares: 1000, FirstBuy: buy, AvgCost: dec("50"), Rule: rule}
	}
	hs := []Holding{
		h("9001", "其他"), h("9002", "其他"), h("9003", "其他"), h("9004", "其他"), h("9005", "C3"),
		h("9006", "其他"), h("9007", "其他"), h("9008", "其他"), h("9009", "C3"), h("9012", "其他"),
		h("9011", "其他"), h("0050", "其他"), h("9013", "其他"), h("9014", "其他"),
	}
	c1 := h("9010", "C1")
	c1.FirstBuy = ymd("2026-10-01")
	hs = append(hs, c1)
	exits := []Exit{{Code: "9001", Kinds: []ExitKind{Disposal}}, {Code: "9003", Kinds: []ExitKind{Halt}}, {Code: "9009", Kinds: []ExitKind{Halt, Altered}}, {Code: "9013", Kinds: []ExitKind{Disposal}}}
	entries := []string{"9002", "9003", "9004", "9014"}

	rows := Classify(hs, m, use, true, nil, exits, entries)
	by := map[string]HoldingRow{}
	var order []string
	for _, r := range rows {
		by[r.Code] = r
		order = append(order, r.Code)
	}
	for code, want := range map[string]struct {
		state  State
		reason string
	}{
		"9001": {Sell, "處置"},
		"9002": {Add, ""},
		"9003": {Sell, "暫停交易"},
		"9004": {Hold, ""},
		"9005": {Unknown, "C3 尚未實作"},
		"9006": {Unknown, "還原價不可信"},
		"9009": {Sell, "變更交易"}, // C3 有出場事件仍是賣出
		"9010": {Sell, "持有達 40 個交易日 · 未驗證"},
		"9011": {Unknown, "最新一天缺資料"},
		"0050": {Unknown, "不在涵蓋範圍"},
		"9013": {Unknown, "預期使用日不在上市期間"}, // 有處置也不能續抱或賣出
		"9014": {Hold, ""},               // 收盤不是正數時不算加買
	} {
		r := by[code]
		if r.State != want.state || want.reason != "" && !slices.Contains(r.Reasons, want.reason) {
			t.Errorf("%s：%v %v，要 %v 且原因含 %q", code, r.State, r.Reasons, want.state, want.reason)
		}
	}
	if r := by["9002"]; r.Days != 2 || r.Name != "虛構加買" {
		t.Errorf("9002 Days = %d、Name = %q，要 2 與虛構加買", r.Days, r.Name)
	}
	future := h("9002", "其他")
	future.FirstBuy = ymd("2026-12-23")
	if r := Classify([]Holding{future}, m, use, true, nil, nil, entries)[0]; r.State != Unknown || r.Days != 0 ||
		!slices.Contains(r.Reasons, "首次買進日晚於預期使用日") {
		t.Errorf("首次買進日晚於預期使用日：%v %v Days=%d，要無法判斷且 Days=0", r.State, r.Reasons, r.Days)
	}
	if r := by["9007"]; !slices.Contains(r.Notes, "股數可能需要更新") {
		t.Errorf("9007 Notes = %v，要含股數可能需要更新", r.Notes)
	}
	if r := by["9001"]; slices.Contains(r.Notes, "股數可能需要更新") {
		t.Errorf("9001 沒有公司行動，Notes = %v", r.Notes)
	}
	if r := by["9012"]; !slices.Contains(r.Notes, "今天除權息") {
		t.Errorf("9012 Notes = %v，要含今天除權息", r.Notes)
	}
	if r := by["9008"]; !r.PnLOK || !r.PnL.Equal(dec("5000")) || !r.PnLPct.Equal(dec("0.1")) {
		t.Errorf("9008 損益 %v %v %v，要 5000 0.1 true", r.PnL, r.PnLPct, r.PnLOK)
	}
	if r := by["0050"]; r.PnLOK != true { // 有序列就算得出損益，與狀態無關
		t.Errorf("0050 PnLOK = %v", r.PnLOK)
	}
	if r := by["9013"]; !slices.Contains(r.Reasons, "另有出場事件：處置") {
		t.Errorf("9013 Reasons = %v，要含另有出場事件：處置", r.Reasons)
	}
	wantOrder := []string{"9001", "9003", "9009", "9010", "9002", "9004", "9007", "9008", "9012", "9014", "0050", "9005", "9006", "9011", "9013"}
	if !slices.Equal(order, wantOrder) {
		t.Errorf("順序 %v，要 %v", order, wantOrder)
	}

	for _, r := range Classify(hs, m, use, false, nil, exits, entries) {
		if r.State != Unknown || !slices.Contains(r.Reasons, "資料過期") {
			t.Errorf("資料過期時 %s 是 %v %v，要無法判斷「資料過期」", r.Code, r.State, r.Reasons)
		}
		if r.Code == "9009" && !slices.Contains(r.Reasons, "另有出場事件：暫停交易、變更交易") {
			t.Errorf("資料過期時 9009 Reasons = %v，要列出出場事件", r.Reasons)
		}
	}

	stale := Classify(hs, m, use, true, []string{"twse_halt", "twse_punish"}, exits, entries)
	for _, r := range stale {
		switch r.Code {
		case "9001", "9003":
			if r.State != Sell {
				t.Errorf("來源不新鮮時 %s 仍應賣出，得 %v", r.Code, r.State)
			}
		case "9002", "9004":
			if r.State != Unknown || !slices.Contains(r.Reasons, "來源 twse_halt、twse_punish 不新鮮，出場檢查不完整") {
				t.Errorf("來源不新鮮時 %s 是 %v %v，要無法判斷", r.Code, r.State, r.Reasons)
			}
		}
	}
}

func TestStateString(t *testing.T) {
	for s, want := range map[State]string{Unknown: "無法判斷", Sell: "建議賣出", Add: "建議加買", Hold: "續抱"} {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q，要 %q", s, got, want)
		}
	}
}
