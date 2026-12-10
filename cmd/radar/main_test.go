package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/holmeslin/twse-daily-radar/internal/radar"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
	"github.com/shopspring/decimal"
)

// 測試資料一律手寫，代號、股數、價格皆為虛構。

const header = "code,shares,first_buy_date,avg_cost,rule\n"

// market 回傳只有 9001 一檔、最後一天是 2026-12-21 的市場：260 根日 K 收盤不變（NEAR 為 1），
// 成交金額足夠，上市中，出場檢查來源都新鮮；進場名單裡有 9001。
func market() daily.Market {
	last := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	var s daily.Series
	for i := range 260 {
		c := decimal.NewFromInt(60)
		s.Dates = append(s.Dates, last.AddDate(0, 0, i-259))
		s.Close = append(s.Close, c)
		s.High = append(s.High, c)
		s.AdjClose = append(s.AdjClose, c)
		s.Volume = append(s.Volume, 1000)
		s.Value = append(s.Value, 60_000_000)
		s.Short = append(s.Short, 0)
		s.ShortOK = append(s.ShortOK, true)
		s.Partial = append(s.Partial, false)
	}
	status := map[string]rawstore.SourceStatus{}
	for _, src := range exitSources {
		status[src] = rawstore.SourceStatus{LastSuccess: now}
	}
	return daily.Market{
		LastDay: last, Series: map[string]daily.Series{"9001": s}, Names: map[string]string{"9001": "虛構"},
		Periods: []listing.Period{{Code: "9001"}}, Status: status,
	}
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

// TestRunEntries 確認進場名單與加買判斷有串進頁面；出場來源不新鮮時名單加註「僅供參考」，持股不進建議加買（加買表的欄位「已過交易日」只在有加買時出現）。
func TestRunEntries(t *testing.T) {
	const addHeader = `已過交易日</th><th scope="col" class="num">損益` // 進場表也有「已過交易日」，加買表的後面接損益
	hp := filepath.Join(t.TempDir(), "holdings.csv")
	if err := os.WriteFile(hp, []byte(header+"9001,1000,2026-12-01,50,C3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := market()
	stale.Status = nil
	for _, c := range []struct {
		name string
		m    daily.Market
		want []string
		not  []string
	}{
		{"新鮮", market(), []string{`id="entries"`, "共 1 檔合格", addHeader}, []string{"僅供參考"}},
		{"不新鮮", stale, []string{`id="entries"`, "名單僅供參考"}, []string{addHeader}},
	} {
		out := filepath.Join(t.TempDir(), "out")
		var stdout, stderr bytes.Buffer
		if err := run([]string{"-holdings", hp, "-out", out}, now, fake(c.m), &stdout, &stderr); err != nil {
			t.Fatalf("%s：%v", c.name, err)
		}
		b, err := os.ReadFile(filepath.Join(out, "latest.html"))
		if err != nil {
			t.Fatal(err)
		}
		page := string(b)
		for _, w := range c.want {
			if !strings.Contains(page, w) {
				t.Errorf("%s：頁面缺 %q", c.name, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(page, w) {
				t.Errorf("%s：頁面不該有 %q", c.name, w)
			}
		}
	}
}

// TestRunC5NotReady 確認 C5 整段算不出來時，頁面說明今日不產生進場名單，快照不足時附上預計可算日。
func TestRunC5NotReady(t *testing.T) {
	young := market()
	young.FirstSnapshot = young.LastDay // 往前 5 個交易日早於快照起始日；12-21 之後第 5 個交易日是 12-28
	noTable := market()
	noTable.Series["9001"].ShortOK[259] = false // 最後一天沒有融券表
	for _, c := range []struct {
		name string
		m    daily.Market
		want string
	}{
		{"快照不足", young, "融券擁擠尚無法計算（約 2026-12-28 起可算），今日不產生進場名單"},
		{"今天算不出來", noTable, "融券擁擠今天算不出來，今日不產生進場名單"},
		{"可算", market(), ""},
	} {
		out := filepath.Join(t.TempDir(), "out")
		var stdout, stderr bytes.Buffer
		if err := run([]string{"-holdings", filepath.Join(t.TempDir(), "none.csv"), "-out", out}, now, fake(c.m), &stdout, &stderr); err != nil {
			t.Fatalf("%s：%v", c.name, err)
		}
		b, err := os.ReadFile(filepath.Join(out, "latest.html"))
		if err != nil {
			t.Fatal(err)
		}
		page := string(b)
		if c.want == "" {
			if strings.Contains(page, "今日不產生進場名單") {
				t.Errorf("%s：不該有說明", c.name)
			}
			continue
		}
		if strings.Count(page, c.want) != 2 {
			t.Errorf("%s：警示列與進場區都要寫 %q", c.name, c.want)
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
