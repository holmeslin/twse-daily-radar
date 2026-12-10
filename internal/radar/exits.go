package radar

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/limits"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/shopspring/decimal"
)

// ExitKind 是出場事件的種類，數值愈小優先順序愈高。
type ExitKind int

const (
	Halt ExitKind = iota
	Disposal
	Altered
	LimitDown
)

func (k ExitKind) String() string {
	return [...]string{"暫停交易", "處置", "變更交易", "前日跌停"}[k]
}

// Common 回傳代號是不是普通股：4 碼、第一碼 1～9，且不是 91 開頭（排除 ETF 與 TDR）。
func Common(code string) bool {
	return len(code) == 4 && code[0] >= '1' && code[0] <= '9' && !strings.HasPrefix(code, "91")
}

// AvgValue 回傳最後 n 個交易日中非 Partial 日的成交金額平均。
// 有效天數少於 ceil(0.95*n) 時算不出來，回傳 false。
func AvgValue(s daily.Series, n int) (decimal.Decimal, bool) {
	return windowMean(s.Value, s.Partial, len(s.Dates), n)
}

// windowMean 回傳 vals[end-n:end]（不足 n 根時從頭算）中非 Partial 日的平均，兩個切片同長。
// 有效天數為零或少於 ceil(0.95*n) 時算不出來，回傳 false。
func windowMean(vals []int64, partial []bool, end, n int) (decimal.Decimal, bool) {
	var sum, days int64
	for i := max(0, end-n); i < end; i++ {
		if !partial[i] {
			sum += vals[i]
			days++
		}
	}
	if days == 0 || days < int64((95*n+99)/100) {
		return decimal.Zero, false
	}
	return decimal.NewFromInt(sum).Div(decimal.NewFromInt(days)), true
}

// Exit 是一檔有出場事件的股票。Kinds 依優先順序列出全部事件。
type Exit struct {
	Code, Name string
	Kinds      []ExitKind
	AvgValue   decimal.Decimal // 20 日均成交金額
	AvgOK      bool
}

// avgDays 是均成交金額的窗長，也是 Check 缺日警示的窗長。
const avgDays = 20

// scope 回傳以預期使用日 use 判斷、仍上市而且有序列的普通股代號，順序不定。
func scope(m daily.Market, use time.Time) []string {
	periods := map[string][]listing.Period{}
	for _, p := range m.Periods {
		periods[p.Code] = append(periods[p.Code], p)
	}
	var codes []string
	for code := range m.Series {
		if _, ok := listing.On(periods[code], use); ok && Common(code) {
			codes = append(codes, code)
		}
	}
	return codes
}

// Exits 回傳以預期使用日 use 判斷、有出場事件的全部普通股（只含 use 仍上市、且有序列的股票）。
// 排序：最優先事件的等級，同級依均成交金額由大到小（算不出來的排同級最後），再依代號。
func Exits(m daily.Market, use time.Time) []Exit {
	halted, disposed, altered := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, h := range m.Halts {
		if !h.From.After(use) && (h.Until.IsZero() || use.Before(h.Until)) {
			halted[h.Code] = true
		}
	}
	for _, d := range m.Disposals {
		if !d.From.After(use) && !use.After(d.To) {
			disposed[d.Code] = true
		}
	}
	for _, c := range m.Altered {
		altered[c] = true
	}

	var out []Exit
	for _, code := range scope(m, use) {
		s := m.Series[code]
		var kinds []ExitKind
		for _, k := range []struct {
			kind ExitKind
			on   bool
		}{{Halt, halted[code]}, {Disposal, disposed[code]}, {Altered, altered[code]}, {LimitDown, limitDown(m, code, s)}} {
			if k.on {
				kinds = append(kinds, k.kind)
			}
		}
		if len(kinds) == 0 {
			continue
		}
		e := Exit{Code: code, Name: m.Names[code], Kinds: kinds}
		e.AvgValue, e.AvgOK = AvgValue(s, avgDays)
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Exit) int {
		if c := cmp.Compare(a.Kinds[0], b.Kinds[0]); c != 0 {
			return c
		}
		if a.AvgOK != b.AvgOK {
			if a.AvgOK {
				return -1
			}
			return 1
		}
		return cmp.Or(b.AvgValue.Cmp(a.AvgValue), cmp.Compare(a.Code, b.Code))
	})
	return out
}

// limitDown 判斷這一檔 LastDay 的收盤是不是跌停價。跌停價取當天漲跌停表，
// 沒有表或表上為零時，用序列中前一筆正的收盤算。
func limitDown(m daily.Market, code string, s daily.Series) bool {
	n := len(s.Dates)
	if n == 0 || !s.Dates[n-1].Equal(m.LastDay) || s.Partial[n-1] {
		return false
	}
	down := m.LastLimits[code].Down
	if !down.IsPositive() {
		i := n - 2
		for i >= 0 && !s.Close[i].IsPositive() {
			i--
		}
		if i < 0 {
			return false
		}
		// shortcut: 以前收當參考價，除權息日的參考價不是前收，會誤判跌停；之後若常缺漲跌停表，改用除權息參考價。
		_, down = limits.Compute(m.LastDay, s.Close[i], s.Close[i])
	}
	return s.Close[n-1].Equal(down)
}
