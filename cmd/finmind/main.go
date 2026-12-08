// Command finmind backfills history from FinMind into the private raw store.
//
// With -per-date it fetches the trading calendar for the range, then one
// full-market request per trading day (Backer plan or above). Without it, it
// sends one request for the whole range (per stock with -data-id, or for
// list-type datasets); with -ids-file, one range request per stock id (the
// free plan allows that). URLs already in the manifest are skipped, so an
// interrupted run can simply be restarted. It stops at the first failure:
// FinMind bans an IP after repeated 4xx replies.
//
// The token is read from FINMIND_TOKEN and sent as a header, never logged.
// Response bodies are never printed.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/finmind"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
)

func main() {
	dataset := flag.String("dataset", "", "FinMind dataset, e.g. TaiwanStockPrice")
	dataID := flag.String("data-id", "", "optional stock id")
	idsFile := flag.String("ids-file", "", "file of stock ids, one per line: one range request per id (free plan)")
	start := flag.String("start", "", "start date YYYY-MM-DD")
	end := flag.String("end", "", "end date YYYY-MM-DD")
	perDate := flag.Bool("per-date", false, "one full-market request per trading day")
	raw := flag.String("raw", "raw", "root of the private raw store (a clone of twse-daily-radar-raw)")
	manifest := flag.String("manifest", "data/manifest-finmind.jsonl", "public hash manifest (separate from the daily one, so backfill PRs never conflict with bot commits)")
	spacing := flag.Duration("spacing", 2500*time.Millisecond, "pause between requests (Backer: 1,600/hour)")
	flag.Parse()
	if *dataset == "" {
		log.Fatal("-dataset is required")
	}

	f := fetcher{token: os.Getenv("FINMIND_TOKEN"), raw: *raw, manifest: *manifest, spacing: *spacing,
		client: &http.Client{Timeout: 120 * time.Second}}
	seen, err := rawstore.Seen(*manifest)
	if err != nil {
		log.Fatal(err)
	}
	f.seen = seen

	if *idsFile != "" {
		b, err := os.ReadFile(*idsFile)
		if err != nil {
			log.Fatal(err)
		}
		ids := strings.Fields(string(b))
		for i, id := range ids {
			if _, err := f.get(*dataset, finmind.URL(*dataset, id, *start, *end)); err != nil {
				log.Fatal(err)
			}
			if (i+1)%100 == 0 {
				log.Printf("progress %s %d/%d", *dataset, i+1, len(ids))
			}
		}
		return
	}
	if !*perDate {
		if _, err := f.get(*dataset, finmind.URL(*dataset, *dataID, *start, *end)); err != nil {
			log.Fatal(err)
		}
		return
	}

	body, err := f.get("TaiwanStockTradingDate", finmind.URL("TaiwanStockTradingDate", "", *start, *end))
	if err != nil {
		log.Fatal(err)
	}
	var cal struct {
		Data []struct {
			Date string `json:"date"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &cal); err != nil {
		log.Fatal(err)
	}
	for _, d := range cal.Data {
		if _, err := f.get(*dataset, finmind.URL(*dataset, *dataID, d.Date, d.Date)); err != nil {
			log.Fatal(err)
		}
	}
}

type fetcher struct {
	token, raw, manifest string
	spacing              time.Duration
	client               *http.Client
	seen                 map[string]string // url -> sha256
	last                 time.Time
}

// rateLimitWait is how long to back off after FinMind's hourly quota reply.
const rateLimitWait = 65 * time.Minute

// get is fetch with one retry after a rate-limit reply: the quota is hourly,
// so waiting it out is safe; a second failure stops the run.
func (f *fetcher) get(dataset, url string) ([]byte, error) {
	body, err := f.fetch(dataset, url)
	if errors.Is(err, finmind.ErrRateLimit) {
		log.Printf("rate limited; waiting %v before one retry", rateLimitWait)
		time.Sleep(rateLimitWait)
		body, err = f.fetch(dataset, url)
	}
	return body, err
}

// fetch returns the body for url: from the raw store if already fetched,
// otherwise fetched, validated and stored.
func (f *fetcher) fetch(dataset, url string) ([]byte, error) {
	source := "finmind/" + dataset
	if sha, ok := f.seen[url]; ok {
		log.Printf("skip %s", url)
		return rawstore.Read(f.raw, source, sha)
	}
	if wait := f.spacing - time.Since(f.last); wait > 0 {
		time.Sleep(wait)
	}
	f.last = time.Now()

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if f.token != "" {
		req.Header.Set("Authorization", "Bearer "+f.token)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	rows, err := finmind.Validate(body)
	if err != nil {
		return nil, fmt.Errorf("%s: HTTP %d, %w", url, resp.StatusCode, err)
	}
	e, isNew, err := rawstore.Put(f.raw, f.manifest, source, url, body, time.Now())
	if err != nil {
		return nil, err
	}
	if !isNew { // same body as another URL: still map this URL in the manifest
		if err := rawstore.Record(f.manifest, e); err != nil {
			return nil, err
		}
	}
	f.seen[url] = e.SHA256
	log.Printf("OK %s rows=%d bytes=%d new=%v sha256=%s", url, rows, len(body), isNew, e.SHA256)
	return body, nil
}
