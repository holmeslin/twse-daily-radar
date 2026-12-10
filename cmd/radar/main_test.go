package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/radar"
	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，代號、股數、價格皆為虛構。

const header = "code,shares,first_buy_date,avg_cost,rule\n"

// market 回傳只有 9001 一檔、最後一天是 2026-12-21 的市場。
func market() daily.Market {
	last := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	var s daily.Series
	for i := range 20 {
		c := decimal.NewFromInt(60)
		s.Dates = append(s.Dates, last.AddDate(0, 0, i-19))
		s.Close = append(s.Close, c)
		s.High = append(s.High, c)
		s.AdjClose = append(s.AdjClose, c)
		s.Volume = append(s.Volume, 1000)
		s.Value = append(s.Value, 60000)
		s.Short = append(s.Short, 0)
		s.ShortOK = append(s.ShortOK, true)
		s.Partial = append(s.Partial, false)
	}
	return daily.Market{LastDay: last, Series: map[string]daily.Series{"9001": s}, Names: map[string]string{"9001": "虛構"}}
}

func fake(m daily.Market) func(_, _, _, _, _ string) (daily.Market, error) {
	return func(_, _, _, _, _ string) (daily.Market, error) { return m, nil }
}

// now 是臺北 2026-12-21（週一）21:47，預期使用日是 2026-12-22。
var now = time.Date(2026, 12, 21, 21, 47, 0, 0, radar.Taipei)

func TestRunPrivacy(t *testing.T) {
	dir := t.TempDir()
	hp := filepath.Join(dir, "holdings.csv")
	if err := os.WriteFile(hp, []byte(header+"9001,abc,2026-12-01,50,其他\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	var stdout, stderr bytes.Buffer
	err := run([]string{"-holdings", hp, "-out", out}, now, fake(market()), &stdout, &stderr)
	if err == nil {
		t.Fatal("持股檔有錯誤時要回傳錯誤")
	}
	logs := stdout.String() + stderr.String() + err.Error()
	for _, bad := range []string{"9001", "abc", "50"} {
		if strings.Contains(logs, bad) {
			t.Errorf("輸出含持股內容 %q：%s", bad, logs)
		}
	}
	if !strings.Contains(stderr.String(), "第 2 列") || !strings.Contains(stderr.String(), "shares") {
		t.Errorf("stderr 要寫列號與欄位：%q", stderr.String())
	}
	page, err := os.ReadFile(filepath.Join(out, "latest.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "持股檔有錯誤") {
		t.Error("頁面要顯示「持股檔有錯誤」")
	}
}

func TestRunWritesDatedFile(t *testing.T) {
	dir := t.TempDir()
	hp := filepath.Join(dir, "holdings.csv")
	if err := os.WriteFile(hp, []byte(header+"9001,1000,2026-12-01,50,其他\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	args := []string{"-holdings", hp, "-out", out}
	var stdout, stderr bytes.Buffer
	if err := run(args, now, fake(market()), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "完成\n" || stderr.Len() != 0 {
		t.Errorf("stdout %q、stderr %q，要只有「完成」", stdout.String(), stderr.String())
	}
	latest, dated := filepath.Join(out, "latest.html"), filepath.Join(out, "2026-12-22.html")
	a, err := os.ReadFile(latest)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dated)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("latest.html 與 2026-12-22.html 內容不同")
	}

	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, p := range []string{latest, dated} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(args, now, fake(market()), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{latest, dated} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.ModTime().Equal(old) {
			t.Errorf("%s 內容相同卻被改寫", filepath.Base(p))
		}
	}
}

func TestRunNoHoldings(t *testing.T) {
	dir := t.TempDir()
	headerOnly := filepath.Join(dir, "header.csv")
	if err := os.WriteFile(headerOnly, []byte(header), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, hp := range []string{filepath.Join(dir, "none.csv"), headerOnly} {
		out := filepath.Join(dir, "out")
		var stdout, stderr bytes.Buffer
		if err := run([]string{"-holdings", hp, "-out", out}, now, fake(market()), &stdout, &stderr); err != nil {
			t.Fatal(err)
		}
		page, err := os.ReadFile(filepath.Join(out, "latest.html"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), "沒有持股資料") {
			t.Errorf("%s：頁面要顯示「沒有持股資料」", filepath.Base(hp))
		}
	}
}

// TestNoPublicWrites 確保頁面與持股不會經由 rawstore 或 manifest 進到公開的雜湊清單。
func TestNoPublicWrites(t *testing.T) {
	for _, dir := range []string{".", "../../internal/radar"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s：%v", dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(b), "\n") {
				if strings.Contains(line, "rawstore.Put") || strings.Contains(line, "rawstore.Hash") ||
					(strings.Contains(line, "os.OpenFile(") && strings.Contains(line, "manifest")) {
					t.Errorf("%s 第 %d 行寫入公開路徑", f, i+1)
				}
			}
		}
	}
}

func TestWriteRemovesTmpOnRenameFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "latest.html")
	// 目標是非空目錄，改名一定失敗。
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := write(path, []byte("頁面")); err == nil {
		t.Fatal("改名失敗要回傳錯誤")
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf(".tmp 沒有移除：%v", err)
	}
}
