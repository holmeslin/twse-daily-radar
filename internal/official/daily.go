package official

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/shopspring/decimal"
)

// 每日快照端點的解析器。欄位名稱取自官方 swagger，一列是欄位名到字串的對照。
// 錯誤訊息只寫代號與欄位名稱，不寫欄位值，讓之後公開 log 不會帶出原始資料。

// DayRow 是 STOCK_DAY_ALL 的一列。沒有成交的價格欄解析成零。
type DayRow struct {
	Code, Name                     string
	Open, High, Low, Close, Change decimal.Decimal
	Volume, Value                  int64
}

// LimitRow 是 TWT84U（漲跌停表）的一列。
type LimitRow struct {
	Code                     string
	Up, Down, Ref, PrevClose decimal.Decimal
}

// MarginRow 是 MI_MARGN 的一列，只取融券餘額。
type MarginRow struct {
	Code                  string
	ShortPrev, ShortToday int64
}

// Halt 是一檔暫停交易的股票。Until 為零表示未定恢復日。
type Halt struct {
	Code        string
	From, Until time.Time
}

// Disposal 是一檔處置股票的處置期間，含頭含尾。
type Disposal struct {
	Code     string
	From, To time.Time
}

type row map[string]string

// cols 逐欄讀同一列。只保留第一個錯誤，之後的欄位照樣解析；讀完再看 err。
type cols struct {
	r    row
	code string
	err  error
}

func newCols(r row, i int, codeKey string) *cols {
	c := &cols{r: r, code: strings.TrimSpace(r[codeKey])}
	if c.code == "" {
		c.err = fmt.Errorf("第 %d 列缺少 %s", i+1, codeKey)
	}
	return c
}

func (c *cols) fail(field, why string) {
	if c.err == nil {
		c.err = fmt.Errorf("代號 %s 的欄位 %s %s", c.code, field, why)
	}
}

func (c *cols) str(field string) string {
	v, ok := c.r[field]
	if !ok {
		c.fail(field, "不存在")
	}
	return strings.TrimSpace(v)
}

// number 讀數字欄：去掉千分位，空字串與 "--"（沒有數值）當作 "0"。
func (c *cols) number(field string) string {
	s := strings.ReplaceAll(c.str(field), ",", "")
	if s == "" || s == "--" {
		return "0"
	}
	return s
}

func (c *cols) dec(field string) decimal.Decimal {
	d, err := decimal.NewFromString(c.number(field))
	if err != nil {
		c.fail(field, "格式錯誤")
	}
	return d
}

func (c *cols) int(field string) int64 {
	v, err := strconv.ParseInt(c.number(field), 10, 64)
	if err != nil {
		c.fail(field, "格式錯誤")
	}
	return v
}

// date 讀民國年日期（1151209）。
func (c *cols) date(field string) time.Time {
	return c.rocDate(field, c.str(field))
}

func (c *cols) rocDate(field, s string) time.Time {
	d, err := roc(s)
	if err != nil {
		c.fail(field, "格式錯誤")
	}
	return d
}

// roc 解析民國年日期 YYYMMDD，也接受處置期間用的 YYY/MM/DD。錯誤不帶原值。
func roc(s string) (time.Time, error) {
	s = strings.ReplaceAll(s, "/", "")
	if len(s) < 6 {
		return time.Time{}, errors.New("民國年日期格式錯誤")
	}
	y, err := strconv.Atoi(s[:len(s)-4])
	if err != nil {
		return time.Time{}, errors.New("民國年日期格式錯誤")
	}
	d, err := time.Parse("20060102", fmt.Sprintf("%04d%s", y+1911, s[len(s)-4:]))
	if err != nil {
		return time.Time{}, errors.New("民國年日期格式錯誤")
	}
	return d, nil
}

// decode 把回應解成逐列的欄位表。空陣列不算錯，有沒有資料交給呼叫端判斷。
func decode(body []byte) ([]row, error) {
	var rs []row
	if err := json.Unmarshal(body, &rs); err != nil {
		return nil, errors.New("回應不是字串欄位的 JSON 陣列")
	}
	return rs, nil
}

// parse 對每一列呼叫 f，f 讀完欄位後，有錯就整份回應失敗。
func parse[T any](body []byte, codeKey string, f func(c *cols) T) ([]T, error) {
	rs, err := decode(body)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(rs))
	for i, r := range rs {
		c := newCols(r, i, codeKey)
		v := f(c)
		if c.err != nil {
			return nil, c.err
		}
		out = append(out, v)
	}
	return out, nil
}

// ParseStockDayAll 解析 STOCK_DAY_ALL，回傳整份回應共同的交易日。
// 各列的 Date 不一致，或是沒有任何一列，都回傳錯誤。
func ParseStockDayAll(body []byte) (time.Time, []DayRow, error) {
	var day time.Time
	rows, err := parse(body, "Code", func(c *cols) DayRow {
		d := c.date("Date")
		if day.IsZero() {
			day = d
		} else if !d.Equal(day) {
			c.fail("Date", "與其他列不一致")
		}
		return DayRow{Code: c.code, Name: c.str("Name"),
			Open: c.dec("OpeningPrice"), High: c.dec("HighestPrice"), Low: c.dec("LowestPrice"),
			Close: c.dec("ClosingPrice"), Change: c.dec("Change"),
			Volume: c.int("TradeVolume"), Value: c.int("TradeValue")}
	})
	if err == nil && len(rows) == 0 {
		err = errors.New("日成交回應沒有任何資料列")
	}
	if err != nil {
		return time.Time{}, nil, err
	}
	return day, rows, nil
}

// ParseLimits 解析 TWT84U。回應沒有日期，只有每檔的 LastTradingDay；表的交易日是
// 其中最新一天之後的下一個交易日（停牌股的日期會停在很久以前，所以取最大值）。
func ParseLimits(body []byte, h calendar.Holidays) (time.Time, []LimitRow, error) {
	var last time.Time
	rows, err := parse(body, "Code", func(c *cols) LimitRow {
		if d := c.date("LastTradingDay"); d.After(last) {
			last = d
		}
		return LimitRow{Code: c.code,
			Up: c.dec("TodayLimitUp"), Down: c.dec("TodayLimitDown"),
			Ref: c.dec("TodayOpeningRefPrice"), PrevClose: c.dec("PreviousDayPrice")}
	})
	if err != nil {
		return time.Time{}, nil, err
	}
	if len(rows) == 0 {
		return time.Time{}, nil, errors.New("漲跌停表沒有任何資料列，無法推定日期")
	}
	return h.Next(last), rows, nil
}

// ParseMargin 解析 MI_MARGN。回應沒有日期，串接靠前日餘額對上一版的今日餘額。
func ParseMargin(body []byte) ([]MarginRow, error) {
	return parse(body, "股票代號", func(c *cols) MarginRow {
		return MarginRow{Code: c.code, ShortPrev: c.int("融券前日餘額"), ShortToday: c.int("融券今日餘額")}
	})
}

// ParseHalts 解析暫停交易表。恢復日是空字串時，Until 為零。
func ParseHalts(body []byte) ([]Halt, error) {
	return parse(body, "Code", func(c *cols) Halt {
		h := Halt{Code: c.code, From: c.date("TradingHaltDate")}
		if c.str("TradingResumptionDate") != "" {
			h.Until = c.date("TradingResumptionDate")
		}
		return h
	})
}

// ParsePunish 解析處置表。DispositionPeriod 是「起～迄」，兩端都是 YYY/MM/DD。
func ParsePunish(body []byte) ([]Disposal, error) {
	return parse(body, "Code", func(c *cols) Disposal {
		from, to, ok := strings.Cut(c.str("DispositionPeriod"), "～")
		if !ok {
			c.fail("DispositionPeriod", "格式錯誤")
		}
		return Disposal{Code: c.code,
			From: c.rocDate("DispositionPeriod", strings.TrimSpace(from)),
			To:   c.rocDate("DispositionPeriod", strings.TrimSpace(to))}
	})
}

// ParseAltered 解析 TWT85U（變更交易），只取代號。
func ParseAltered(body []byte) ([]string, error) {
	return parse(body, "Code", func(c *cols) string { return c.code })
}

// NoticeRow 是 TWT48U_ALL（除權息預告表）的一列，只取代號與除權息日。
type NoticeRow struct {
	Code string
	Date time.Time
}

// ParseNotice 解析 TWT48U_ALL，只讀 Code 與 Date。代號空白的列略過，不讓整份表失敗。
func ParseNotice(body []byte) ([]NoticeRow, error) {
	rs, err := decode(body)
	if err != nil {
		return nil, err
	}
	var out []NoticeRow
	for i, r := range rs {
		if strings.TrimSpace(r["Code"]) == "" {
			continue
		}
		c := newCols(r, i, "Code")
		n := NoticeRow{Code: c.code, Date: c.date("Date")}
		if c.err != nil {
			return nil, c.err
		}
		out = append(out, n)
	}
	return out, nil
}
