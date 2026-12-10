// Command forward reconciles ex-rights reference prices going forward: for
// every captured version of TWSE's limits table (TWT84U) it takes the
// ex-rights notice (TWT48U_ALL) captured in the same snapshot run and
// compares the published opening reference with the computed one. Results
// accumulate as the daily snapshot runs; each day is reported once.
package main

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/calendar"
	"github.com/holmeslin/twse-daily-radar/internal/official"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
)

// sameRun is how far apart two fetches of one snapshot run can be.
const sameRun = 10 * time.Minute

func main() {
	root := flag.String("official", "raw/openapi", "raw store of the daily OpenAPI snapshots")
	manifest := flag.String("official-manifest", "data/manifest.jsonl", "manifest of the daily snapshots")
	out := flag.String("out", "raw/derived", "directory for exright-forward.csv")
	holidays := flag.String("holidays", "raw/holidays.txt", "list of market holidays, one YYYY-MM-DD per line; a missing file means none")
	flag.Parse()

	h, err := calendar.Load(*holidays)
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.Open(*manifest)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var notices, tables []rawstore.Entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e rawstore.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			log.Fatal(err)
		}
		switch e.Source {
		case "twse_exdiv_notice":
			notices = append(notices, e)
		case "twse_price_limits":
			tables = append(tables, e)
		}
	}
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}

	seen := map[string]bool{}
	rows := [][]string{{"date", "code", "kind", "prev_close", "cash", "stock_ratio", "sub_ratio", "sub_price", "own", "published", "diff", "match"}}
	counts := map[bool]int{}
	for _, t := range tables {
		// The notice as it stood in the same run: the latest version first seen no later than shortly after t.
		var n *rawstore.Entry
		for i := range notices {
			if !notices[i].FirstSeen.After(t.FirstSeen.Add(sameRun)) {
				n = &notices[i]
			}
		}
		if n == nil {
			continue
		}
		nb, err := rawstore.Read(*root, n.Source, n.SHA256)
		if err != nil {
			log.Fatal(err)
		}
		tb, err := rawstore.Read(*root, t.Source, t.SHA256)
		if err != nil {
			log.Fatal(err)
		}
		rs, err := official.ExRights(nb, tb, h)
		if err != nil {
			log.Fatalf("%s: %v", t.SHA256, err)
		}
		for _, r := range rs {
			k := r.Date.Format(time.DateOnly) + " " + r.Code
			if seen[k] {
				continue
			}
			seen[k] = true
			counts[r.Match]++
			rows = append(rows, []string{r.Date.Format(time.DateOnly), r.Code, r.Kind, r.PrevClose.String(), r.Cash.String(),
				r.StockRatio.String(), r.SubRatio.String(), r.SubPrice.String(), r.Own.String(), r.Published.String(), r.Diff.String(), fmt.Sprint(r.Match)})
		}
	}
	slices.SortFunc(rows[1:], func(a, b []string) int { return slices.Compare(a, b) })

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	w, err := os.Create(filepath.Join(*out, "exright-forward.csv"))
	if err != nil {
		log.Fatal(err)
	}
	if err := csv.NewWriter(w).WriteAll(rows); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("limits versions %d, notice versions %d, ex days matched %d, mismatched %d\n", len(tables), len(notices), counts[true], counts[false])
}
