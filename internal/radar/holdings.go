package radar

import (
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/shopspring/decimal"
)

// Holding 是持股檔的一列。Rule 是 C1、C3 或「其他」。
type Holding struct {
	Code     string
	Shares   int64
	FirstBuy time.Time
	AvgCost  decimal.Decimal
	Rule     string
}

var holdingsHeader = []string{"code", "shares", "first_buy_date", "avg_cost", "rule"}

// ParseHoldings 讀 holdings.csv。任何一列有錯就整份拒絕；錯誤訊息只寫列號與欄位名稱，不寫欄位值。
// 列號是檔案的實際行號，空白行也算在內。
func ParseHoldings(r io.Reader) ([]Holding, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	var out []Holding
	seen := map[string]int{}
	for first := true; ; first = false {
		rec, err := cr.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return nil, fmt.Errorf("holdings.csv 第 %d 列：CSV 格式錯誤", pe.StartLine)
			}
			return nil, errors.New("holdings.csv：讀取失敗")
		}
		n, _ := cr.FieldPos(0)
		for i := range rec {
			rec[i] = strings.TrimSpace(rec[i])
		}
		if first {
			rec[0] = strings.TrimPrefix(rec[0], "\ufeff") // Excel 存檔會加 BOM
			if !slices.Equal(rec, holdingsHeader) {
				return nil, fmt.Errorf("holdings.csv 第 %d 列：表頭應為 %s", n, strings.Join(holdingsHeader, ","))
			}
			continue
		}
		if len(rec) != len(holdingsHeader) {
			return nil, fmt.Errorf("holdings.csv 第 %d 列：欄位數應為 %d", n, len(holdingsHeader))
		}
		bad := func(field string) error {
			return fmt.Errorf("holdings.csv 第 %d 列：欄位 %s 格式錯誤", n, field)
		}
		h := Holding{Code: rec[0], Rule: rec[4]}
		if h.Code == "" {
			return nil, bad("code")
		}
		if first, ok := seen[h.Code]; ok {
			return nil, fmt.Errorf("holdings.csv 第 %d 列：欄位 code 與第 %d 列重複", n, first)
		}
		seen[h.Code] = n
		if h.Shares, err = strconv.ParseInt(rec[1], 10, 64); err != nil || h.Shares <= 0 {
			return nil, bad("shares")
		}
		if h.FirstBuy, err = time.Parse(time.DateOnly, rec[2]); err != nil {
			return nil, bad("first_buy_date")
		}
		if h.AvgCost, err = decimal.NewFromString(rec[3]); err != nil || !h.AvgCost.IsPositive() {
			return nil, bad("avg_cost")
		}
		if h.Rule != "C1" && h.Rule != "C3" && h.Rule != "其他" {
			return nil, bad("rule")
		}
		out = append(out, h)
	}
}

// State 是持股的建議狀態。
type State int

const (
	Unknown State = iota
	Sell
	Add
	Hold
)

func (s State) String() string {
	return [...]string{"無法判斷", "建議賣出", "建議加買", "續抱"}[s]
}

// HoldingRow 是一檔持股的判斷結果。Days 是 FirstBuy 到預期使用日的交易日數（FirstBuy 當天算 0）。
// 損益用最新未還原收盤；算不出來時 PnLOK 為 false。Entry 在進場名單裡時指向該列的複本，否則為 nil。
type HoldingRow struct {
	Holding
	Entry          *Entry
	Name           string
	State          State
	Reasons, Notes []string
	Days           int
	PnL, PnLPct    decimal.Decimal
	PnLOK          bool
}

// MaxHoldDays 是 C1、C3 的最長持有交易日數。
const MaxHoldDays = 40

// addCap 是加買一張後單檔市值的上限。
var addCap = decimal.NewFromInt(1_000_000)

// Classify 依序判斷每檔持股：資料面的無法判斷、建議賣出（出場事件、持有天數上限、C3 的 NEAR 跌破 C3Exit）、
// 規則算不出來或尚未實作的無法判斷、出場來源不新鮮的無法判斷、建議加買（代號在 entries 裡）、續抱。
// staleSources 是有警示的出場檢查來源名稱；entries 是頁面顯示的進場名單。
// crowded 是 C5 融券擁擠的代號，computable 是 C5 算得出來的代號；computable 為 nil 表示沒算，不加註記。
// 結果依狀態（賣出、加買、續抱、無法判斷）再依代號排序。
func Classify(hs []Holding, m daily.Market, use time.Time, fresh bool, staleSources []string, exits []Exit, entries []Entry, crowded, computable map[string]bool) []HoldingRow {
	exitBy := map[string]Exit{}
	for _, e := range exits {
		exitBy[e.Code] = e
	}
	periods := map[string][]listing.Period{}
	for _, p := range m.Periods {
		periods[p.Code] = append(periods[p.Code], p)
	}
	out := make([]HoldingRow, 0, len(hs))
	for _, h := range hs {
		r := HoldingRow{Holding: h, Name: m.Names[h.Code], Days: max(0, len(m.Holidays.Between(h.FirstBuy, use))-1)}
		s, ok := m.Series[h.Code]
		n := len(s.Dates)
		if ok && n > 0 && s.Close[n-1].IsPositive() {
			c := s.Close[n-1]
			r.PnL = c.Sub(h.AvgCost).Mul(decimal.NewFromInt(h.Shares))
			r.PnLPct = c.Div(h.AvgCost).Sub(decimal.NewFromInt(1))
			r.PnLOK = true
		}
		var c3 C3
		var c3Why string
		if h.Rule == "C3" {
			c3, c3Why = C3Of(s)
		}
		r.Notes = notes(s, h.FirstBuy, use)
		if h.Rule == "C3" && c3Why == "" && !c3.Near.LessThan(C3Exit) && c3.Near.LessThan(C3Near) {
			r.Notes = append(r.Notes, "接近出場 · 未驗證")
		}
		if crowded[h.Code] {
			r.Notes = append(r.Notes, "融券擁擠 · 未驗證")
		}
		if computable != nil && !computable[h.Code] {
			r.Notes = append(r.Notes, "融券擁擠算不出來")
		}
		if i := slices.IndexFunc(entries, func(e Entry) bool { return e.Code == h.Code }); i >= 0 {
			e := entries[i]
			r.Entry = &e
		}
		_, listed := listing.On(periods[h.Code], use)
		r.State, r.Reasons = classify(h, s, r.Days, ok && Common(h.Code), listed, m.LastDay, use, fresh, staleSources, exitBy[h.Code], r.Entry != nil, c3, c3Why)
		out = append(out, r)
	}
	rank := [...]int{Unknown: 3, Sell: 0, Add: 1, Hold: 2}
	slices.SortFunc(out, func(a, b HoldingRow) int {
		return cmp.Or(cmp.Compare(rank[a.State], rank[b.State]), cmp.Compare(a.Code, b.Code))
	})
	return out
}

func classify(h Holding, s daily.Series, days int, covered, listed bool, lastDay, use time.Time, fresh bool, staleSources []string, e Exit, entry bool, c3 C3, c3Why string) (State, []string) {
	var unknown []string
	n := len(s.Dates)
	switch {
	case !covered:
		unknown = append(unknown, "不在涵蓋範圍")
	case !listed: // 與 Exits 同一規則：預期使用日不在上市期間就不檢查出場事件
		unknown = append(unknown, "預期使用日不在上市期間")
	case n == 0 || !s.Dates[n-1].Equal(lastDay) || s.Partial[n-1]:
		unknown = append(unknown, "最新一天缺資料")
	case slices.ContainsFunc(s.Untrusted, lastDay.Equal):
		unknown = append(unknown, "還原價不可信")
	}
	if h.FirstBuy.After(use) {
		unknown = append(unknown, "首次買進日晚於預期使用日")
	}
	if !fresh {
		unknown = append(unknown, "資料過期")
	}
	var kinds []string
	for _, k := range e.Kinds {
		kinds = append(kinds, k.String())
	}
	if len(unknown) > 0 {
		if len(kinds) > 0 { // 無法判斷仍要讓人看到出場事件
			unknown = append(unknown, "另有出場事件："+strings.Join(kinds, "、"))
		}
		return Unknown, unknown
	}

	sell := kinds
	if (h.Rule == "C1" || h.Rule == "C3") && days >= MaxHoldDays {
		sell = append(sell, fmt.Sprintf("持有達 %d 個交易日 · 未驗證", MaxHoldDays))
	}
	if h.Rule == "C3" && c3Why == "" && c3.Near.LessThan(C3Exit) {
		sell = append(sell, "NEAR 跌破 "+C3Exit.StringFixed(2)+" · 未驗證")
	}
	if len(sell) > 0 {
		return Sell, sell
	}
	switch {
	case h.Rule == "C1": // 第四段實作 C1 後移除。
		return Unknown, []string{"C1 尚未實作"}
	case h.Rule == "C3" && c3Why != "":
		return Unknown, []string{"C3 算不出來：" + c3Why}
	}
	if len(staleSources) > 0 {
		return Unknown, []string{"來源 " + strings.Join(staleSources, "、") + " 不新鮮，出場檢查不完整"}
	}
	if entry && s.Close[n-1].IsPositive() && decimal.NewFromInt(h.Shares+1000).Mul(s.Close[n-1]).LessThanOrEqual(addCap) {
		return Add, nil
	}
	return Hold, nil
}

// notes 回傳不影響狀態的註記：FirstBuy 之後有公司行動、預期使用日除權息。
func notes(s daily.Series, firstBuy, use time.Time) []string {
	var out []string
	n := len(s.Dates)
	if n > 0 && len(s.AdjClose) == n {
		i, _ := slices.BinarySearchFunc(s.Dates, firstBuy, time.Time.Compare)
		// 還原比例 AdjClose/Close 改變代表中間有公司行動；交叉相乘避免除法。
		if i < n-1 && s.Close[i].IsPositive() && s.Close[n-1].IsPositive() &&
			!s.AdjClose[i].Mul(s.Close[n-1]).Equal(s.AdjClose[n-1].Mul(s.Close[i])) {
			out = append(out, "股數可能需要更新")
		}
	}
	if slices.ContainsFunc(s.Events, func(e daily.Event) bool { return e.ExDate.Equal(use) }) {
		out = append(out, "今天除權息")
	}
	return out
}
