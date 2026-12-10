// Command radar 從私有庫產生盤前雷達頁面，寫到 -out 的 latest.html 與「預期使用日.html」。
//
// 頁面含持股內容，只能放在私有路徑。stdout 只印「完成」；錯誤寫 stderr，
// 只寫列號、欄位名稱與來源名稱，不寫代號、股數、成本或筆數。
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/daily"
	"github.com/holmeslin/twse-daily-radar/internal/radar"
)

// exitSources 是出場檢查用到的來源；任一不新鮮時持股不能判為續抱。
var exitSources = []string{"twse_halt", "twse_punish", "twse_altered_trading", "twse_price_limits"}

func main() {
	if run(os.Args[1:], time.Now(), daily.Load, os.Stdout, os.Stderr) != nil {
		os.Exit(1)
	}
}

// run 產生頁面。load 與 daily.Load 同形，測試傳入回傳手寫資料的函式。
// 錯誤由 run 自己寫到 stderr（main 不再印），持股檔有錯時頁面照樣產生，最後回傳錯誤。
func run(args []string, now time.Time, load func(rawRoot, officialManifest, finmindManifest, holidaysPath, statusPath string) (daily.Market, error), stdout, stderr io.Writer) (err error) {
	defer func() {
		if err != nil {
			fmt.Fprintln(stderr, err)
		}
	}()
	fl := flag.NewFlagSet("radar", flag.ContinueOnError)
	fl.SetOutput(stderr)
	raw := fl.String("raw", "raw", "私有庫根目錄")
	officialManifest := fl.String("official-manifest", "data/manifest.jsonl", "每日快照的清單")
	finmindManifest := fl.String("finmind-manifest", "data/manifest-finmind.jsonl", "FinMind 回填的清單")
	holidays := fl.String("holidays", "raw/holidays.txt", "休市日檔")
	status := fl.String("status", "raw/status/sources.json", "來源狀態檔")
	holdingsPath := fl.String("holdings", "raw/holdings.csv", "持股檔")
	out := fl.String("out", "raw/radar", "頁面輸出目錄（必須是私有路徑）")
	if err := fl.Parse(args); err != nil {
		return err
	}

	m, err := load(*raw, *officialManifest, *finmindManifest, *holidays, *status)
	if err != nil {
		// stderr 只進私有的 run.log；載入錯誤不含持股內容，原樣寫出以便診斷。
		return fmt.Errorf("載入資料失敗：%w", err)
	}
	use := radar.UseDay(now, m.Holidays)
	fresh, warns := radar.Check(m, use)
	exits := radar.Exits(m, use)
	entries, excluded, crowded, computable := radar.Entries(m, use, exits)
	c5From := m.FirstSnapshot // C5 要快照起始日之後再過 5 個交易日才算得出來
	for range 5 {
		c5From = m.Holidays.Next(c5From)
	}

	var stale []string
	for _, s := range exitSources {
		if !radar.SourceFresh(m, s, use) {
			stale = append(stale, radar.SourceNames[s])
		}
	}
	p := radar.Page{
		Use: use, DataDay: m.LastDay, Warnings: warns, Exits: exits, ExitTotal: len(exits), Gaps: m.Gaps,
		Entries: entries, Excluded: excluded, EntryStale: len(stale) > 0 || !fresh,
		C5Ready: len(computable) > 0, C5From: c5From,
	}
	for _, s := range radar.Sources {
		p.Sources = append(p.Sources, radar.SourceLine{Name: s, OK: radar.SourceFresh(m, s, use), LastSuccess: m.Status[s].LastSuccess})
	}

	hs, holdErr := readHoldings(*holdingsPath)
	switch {
	case errors.Is(holdErr, fs.ErrNotExist):
		p.NoHoldings, holdErr = true, nil
	case holdErr != nil:
		p.HoldingsErr = true
	case len(hs) == 0: // 空檔或只有表頭
		p.NoHoldings = true
	default:
		p.Holdings = radar.Classify(hs, m, use, fresh, stale, exits, entries[:min(radar.Shown, len(entries))], crowded, computable)
	}

	var buf bytes.Buffer
	if err := radar.Render(&buf, p); err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	for _, name := range []string{"latest.html", use.Format(time.DateOnly) + ".html"} {
		if err := write(filepath.Join(*out, name), buf.Bytes()); err != nil {
			return err
		}
	}
	if holdErr != nil {
		return holdErr
	}
	fmt.Fprintln(stdout, "完成")
	return nil
}

// readHoldings 讀持股檔；檔案不存在時回傳的錯誤符合 fs.ErrNotExist。
func readHoldings(path string) ([]radar.Holding, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return radar.ParseHoldings(f)
}

// write 先寫 .tmp 再改名；內容相同時不改寫，保留修改時間。
func write(path string, b []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
