// Command snapshot fetches the latest snapshot of each official OpenAPI
// endpoint and stores new bodies with rawstore. With -dry-run it is the
// access probe: it fetches and validates but stores nothing.
//
// The log prints status, latency, size and hash only; response bodies must
// never reach the Actions log, which is public.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
)

// Endpoints verified against the official swagger files on 2026-12-08;
// see docs/data-sources.md. All are latest-snapshot only (no parameters).
var sources = []struct{ name, url string }{
	{"twse_stock_day_all", "https://openapi.twse.com.tw/v1/exchangeReport/STOCK_DAY_ALL"},
	{"twse_mi_index", "https://openapi.twse.com.tw/v1/exchangeReport/MI_INDEX"},
	{"twse_mi_margn", "https://openapi.twse.com.tw/v1/exchangeReport/MI_MARGN"},
	{"twse_punish", "https://openapi.twse.com.tw/v1/announcement/punish"},
	{"twse_delisted", "https://openapi.twse.com.tw/v1/company/suspendListingCsvAndHtml"},
	{"twse_newlisting", "https://openapi.twse.com.tw/v1/company/newlisting"},
	{"twse_exdiv_notice", "https://openapi.twse.com.tw/v1/exchangeReport/TWT48U_ALL"},
	{"twse_halt", "https://openapi.twse.com.tw/v1/exchangeReport/TWTAWU"},
	{"twse_revenue_listed", "https://openapi.twse.com.tw/v1/opendata/t187ap05_L"},
	{"twse_tai50i", "https://openapi.twse.com.tw/v1/indicesReport/TAI50I"},
	{"twse_price_limits", "https://openapi.twse.com.tw/v1/exchangeReport/TWT84U"},
	{"twse_companies", "https://openapi.twse.com.tw/v1/opendata/t187ap03_L"},
	{"twse_altered_trading", "https://openapi.twse.com.tw/v1/exchangeReport/TWT85U"},
	{"tpex_daily_close", "https://www.tpex.org.tw/openapi/v1/tpex_mainboard_daily_close_quotes"},
	{"tpex_margin", "https://www.tpex.org.tw/openapi/v1/tpex_mainboard_margin_balance"},
	{"tpex_exright", "https://www.tpex.org.tw/openapi/v1/tpex_exright_daily"},
	{"tpex_disposal", "https://www.tpex.org.tw/openapi/v1/tpex_disposal_information"},
	{"tpex_3insti", "https://www.tpex.org.tw/openapi/v1/tpex_3insti_daily_trading"},
	{"tpex_revenue_otc", "https://www.tpex.org.tw/openapi/v1/mopsfin_t187ap05_O"},
	{"tpex_companies", "https://www.tpex.org.tw/openapi/v1/mopsfin_t187ap03_O"},
	{"tpex_emerging_companies", "https://www.tpex.org.tw/openapi/v1/mopsfin_t187ap03_R"},
	{"tpex_cmode", "https://www.tpex.org.tw/openapi/v1/tpex_cmode"},
}

// Community reports put the TWSE limit near 3 requests per 5 s; stay well under.
const spacing = 3 * time.Second

// 每個來源最多抓 3 次，失敗後等 30 秒再試。
const (
	attempts  = 3
	retryWait = 30 * time.Second
)

func main() {
	raw := flag.String("raw", "raw", "root of the private raw store")
	manifest := flag.String("manifest", "data/manifest.jsonl", "public hash manifest")
	status := flag.String("status", "raw/status/sources.json", "per-source last-success file in the private store")
	dryRun := flag.Bool("dry-run", false, "probe only: fetch and validate, store nothing")
	flag.Parse()

	client := &http.Client{Timeout: 60 * time.Second}
	failed := 0
	for i, s := range sources {
		if i > 0 {
			time.Sleep(spacing)
		}
		// 偶發逾時（例如 tpex_daily_close 讀取回應超過 60 秒）重試；存檔依雜湊、重複寫入無害。
		var (
			err   error
			isNew bool
		)
		for try := 1; try <= attempts; try++ {
			if try > 1 {
				log.Printf("RETRY %s (%d/%d) after: %v", s.name, try, attempts, err)
				time.Sleep(retryWait)
			}
			if isNew, err = fetch(client, s.name, s.url, *raw, *manifest, *dryRun); err == nil {
				break
			}
		}
		if err != nil {
			failed++
			log.Printf("FAIL %s: %v", s.name, err)
		}
		// 重試結束後每個來源記一次；dry-run 什麼都不存。錯誤字串只含狀態碼、大小、雜湊，不含回應內容。
		if !*dryRun {
			errMsg := ""
			if err != nil {
				errMsg = err.Error()
			}
			if serr := rawstore.UpdateStatus(*status, s.name, time.Now(), err == nil, isNew, errMsg); serr != nil {
				failed++
				log.Printf("FAIL %s: status: %v", s.name, serr)
			}
		}
	}
	if failed > 0 {
		log.Printf("%d of %d sources failed", failed, len(sources))
		os.Exit(1)
	}
}

func fetch(client *http.Client, name, url, raw, manifest string, dryRun bool) (bool, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; research-snapshot/0.1)")
	req.Header.Set("Accept", "application/json")

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	latency := time.Since(start).Round(time.Millisecond)
	if err != nil {
		return false, err
	}
	// Errors below name status, size and hash, never the body.
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("status %d, %d bytes, %v", resp.StatusCode, len(body), latency)
	}
	rows, err := rawstore.Validate(body)
	if err != nil {
		return false, fmt.Errorf("status 200 but %d bytes are %v (sha256 %s)", len(body), err, rawstore.Hash(body))
	}

	state, isNew := "probe", false
	if !dryRun {
		var err error
		if _, isNew, err = rawstore.Put(raw, manifest, name, url, body, time.Now()); err != nil {
			return false, err
		}
		state = map[bool]string{true: "new", false: "unchanged"}[isNew]
	}
	log.Printf("OK   %-20s %s rows=%d bytes=%d latency=%v sha256=%s", name, state, rows, len(body), latency, rawstore.Hash(body))
	return isNew, nil
}
