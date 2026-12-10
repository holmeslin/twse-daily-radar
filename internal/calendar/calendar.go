// Package calendar 提供臺灣證券交易所的交易日判斷：
// 週一到週五，扣掉休市日檔（每行一個 YYYY-MM-DD）列出的日子。
package calendar

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
)

// Holidays 是休市日集合。零值是空集合，只扣週末。
type Holidays struct {
	days  map[time.Time]bool
	years map[int]bool // 檔案裡出現過的年份，讓呼叫端確認該年的休市日有維護
}

// day 把任意時間正規化成該日期的 UTC 零時，與 time.Parse 的結果一致。
func day(d time.Time) time.Time {
	y, m, dd := d.Date()
	return time.Date(y, m, dd, 0, 0, 0, 0, time.UTC)
}

// Parse 讀休市日清單：每行一個 YYYY-MM-DD，空行與 # 開頭的行忽略。
// 格式錯誤時回傳的錯誤帶行號。
func Parse(r io.Reader) (Holidays, error) {
	h := Holidays{days: map[time.Time]bool{}, years: map[int]bool{}}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		d, err := time.Parse(time.DateOnly, line)
		if err != nil {
			return Holidays{}, fmt.Errorf("休市日清單第 %d 行格式錯誤，應為 YYYY-MM-DD", n)
		}
		h.days[d] = true
		h.years[d.Year()] = true
	}
	if err := sc.Err(); err != nil {
		return Holidays{}, err
	}
	return h, nil
}

// Load 讀休市日檔。檔案不存在視為空集合，不報錯。
func Load(path string) (Holidays, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Holidays{}, nil
	}
	if err != nil {
		return Holidays{}, err
	}
	defer f.Close()
	h, err := Parse(f)
	if err != nil {
		return Holidays{}, fmt.Errorf("%s：%w", path, err)
	}
	return h, nil
}

// IsTradingDay 回報 d 是否為交易日。
func (h Holidays) IsTradingDay(d time.Time) bool {
	d = day(d)
	return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday && !h.days[d]
}

// Next 回傳 d 之後（不含 d）的第一個交易日。
func (h Holidays) Next(d time.Time) time.Time {
	for d = day(d).AddDate(0, 0, 1); !h.IsTradingDay(d); d = d.AddDate(0, 0, 1) {
	}
	return d
}

// Prev 回傳 d 之前（不含 d）的最後一個交易日。
func (h Holidays) Prev(d time.Time) time.Time {
	for d = day(d).AddDate(0, 0, -1); !h.IsTradingDay(d); d = d.AddDate(0, 0, -1) {
	}
	return d
}

// HasYear 回報休市日檔裡是否有任何一天屬於 y 年。
func (h Holidays) HasYear(y int) bool { return h.years[y] }

// Between 回傳 from 到 to 之間（含頭含尾）的所有交易日，由舊到新。
func (h Holidays) Between(from, to time.Time) []time.Time {
	var out []time.Time
	for d := day(from); !d.After(day(to)); d = d.AddDate(0, 0, 1) {
		if h.IsTradingDay(d) {
			out = append(out, d)
		}
	}
	return out
}
