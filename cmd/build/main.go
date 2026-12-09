// Command build assembles the backtest market from the private raw store:
// listed periods from the official TWSE lists, bars and events from the
// FinMind backfill. It validates the result with backtest.NewMarket and
// writes three reports to -out (private: they contain FinMind values):
//
//   - issues.csv: rows that disagree with themselves (bars.Issue)
//   - exright.csv: own ex-rights reference price vs the published one
//   - gaps.csv: runs of missing rows, and whether a capital reduction explains them
//
// Only counts go to stdout, so a public log never carries FinMind data.
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/holmeslin/twse-daily-radar/internal/backtest"
	"github.com/holmeslin/twse-daily-radar/internal/bars"
	"github.com/holmeslin/twse-daily-radar/internal/events"
	"github.com/holmeslin/twse-daily-radar/internal/listing"
	"github.com/holmeslin/twse-daily-radar/internal/rawstore"
	"github.com/shopspring/decimal"
)

const (
	dsPrice     = "TaiwanStockPrice"
	dsExRight   = "TaiwanStockDividendResult"
	dsReduction = "TaiwanStockCapitalReductionReferencePrice"
	dsDividend  = "TaiwanStockDividend"
	dsRevenue   = "TaiwanStockMonthRevenue"
	dsSplit     = "TaiwanStockSplitPrice" // full-market query, stored under id ""
)

func main() {
	official := flag.String("official", "raw/openapi", "raw store of the daily OpenAPI snapshots")
	officialManifest := flag.String("official-manifest", "data/manifest.jsonl", "manifest of the daily snapshots")
	finmindRaw := flag.String("finmind", "raw", "raw store root holding finmind/<dataset>")
	finmindManifest := flag.String("finmind-manifest", "data/manifest-finmind.jsonl", "manifest of the FinMind backfill")
	from := flag.String("from", "2011-01-01", "first day of the calendar")
	to := flag.String("to", "", "last day of the calendar (default: last day in the data); set it to the last day every stock was fetched after, or later-fetched stocks create false gaps")
	out := flag.String("out", "raw/derived", "directory for the reports (keep it private)")
	flag.Parse()
	start, err := time.Parse(time.DateOnly, *from)
	if err != nil {
		log.Fatal(err)
	}
	end := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	if *to != "" {
		if end, err = time.Parse(time.DateOnly, *to); err != nil {
			log.Fatal(err)
		}
	}

	periods, err := loadPeriods(*official, *officialManifest)
	if err != nil {
		log.Fatal(err)
	}
	fm, err := loadFinMind(*finmindRaw, *finmindManifest)
	if err != nil {
		log.Fatal(err)
	}

	prices := map[string][]bars.Price{}
	days := map[time.Time]bool{}
	for code, body := range fm[dsPrice] {
		ps, err := bars.ParseFinMind(body)
		if err != nil {
			log.Fatalf("%s %s: %v", dsPrice, code, err)
		}
		prices[code] = ps
		for _, x := range ps {
			if !x.Date.Before(start) && !x.Date.After(end) {
				days[x.Date] = true
			}
		}
	}
	cal := slices.SortedFunc(func(yield func(time.Time) bool) {
		for d := range days {
			if !yield(d) {
				return
			}
		}
	}, func(a, b time.Time) int { return a.Compare(b) })
	if len(cal) == 0 {
		log.Fatal("no price data")
	}

	byCode := map[string][]listing.Period{}
	for _, p := range periods {
		if p.To.IsZero() || p.To.After(start) {
			byCode[p.Code] = append(byCode[p.Code], p)
		}
	}

	splits := map[string][]events.Split{}
	if b, ok := fm[dsSplit][""]; ok {
		all, err := events.ParseSplit(b)
		if err != nil {
			log.Fatalf("%s: %v", dsSplit, err)
		}
		for _, x := range all {
			splits[x.Code] = append(splits[x.Code], x)
		}
	}

	data := backtest.Data{Days: cal, Delisted: map[string]time.Time{}}
	var issues []bars.Issue
	var exRows, gapRows [][]string
	missing := 0
	counts := map[string]int{}
	for _, code := range slices.Sorted(func(yield func(string) bool) {
		for c := range byCode {
			if !yield(c) {
				return
			}
		}
	}) {
		ps, ok := prices[code]
		if !ok {
			missing++
			continue
		}
		var exr []events.ExRight
		var reds []events.Reduction
		var acts []backtest.Action
		if b, ok := fm[dsExRight][code]; ok {
			if exr, err = events.ParseDividendResult(b); err != nil {
				log.Fatalf("%s %s: %v", dsExRight, code, err)
			}
		}
		if b, ok := fm[dsReduction][code]; ok {
			if reds, err = events.ParseCapitalReduction(b); err != nil {
				log.Fatalf("%s %s: %v", dsReduction, code, err)
			}
		}
		if b, ok := fm[dsDividend][code]; ok {
			if acts, err = events.ParseDividend(b); err != nil {
				log.Fatalf("%s %s: %v", dsDividend, code, err)
			}
		}
		roll := func(day *time.Time) {
			if t, ok := events.NextTradingDay(cal, *day); ok && !t.Equal(*day) {
				*day = t
				counts["event moved to next trading day"]++
			}
		}
		for i := range exr {
			roll(&exr[i].Date)
		}
		for i := range reds {
			roll(&reds[i].Date)
		}
		spl := splits[code]
		for i := range spl {
			roll(&spl[i].Date)
		}
		for i := range acts {
			roll(&acts[i].ExDate)
		}
		// Ex-days the policy table lacks take their adjustment from the published reference price.
		policy := map[time.Time]bool{}
		for _, a := range acts {
			policy[a.ExDate] = true
		}
		filled := map[time.Time]backtest.Action{}
		for _, x := range exr {
			if !policy[x.Date] && x.Reference.IsPositive() && !x.Reference.Equal(x.Before) {
				filled[x.Date] = x.Action()
			}
		}
		pub := map[string]bars.Limit{}
		for _, x := range exr {
			pub[x.Date.Format(time.DateOnly)] = bars.Limit{Up: x.Up, Down: x.Down}
		}
		for _, x := range reds {
			pub[x.Date.Format(time.DateOnly)] = bars.Limit{Up: x.Up, Down: x.Down}
			acts = append(acts, x.Action())
		}
		resume := make([]time.Time, 0, len(reds)+len(spl))
		for _, x := range reds {
			resume = append(resume, x.Date)
		}
		for _, x := range spl {
			pub[x.Date.Format(time.DateOnly)] = bars.Limit{Up: x.Up, Down: x.Down}
			acts = append(acts, x.Action())
			resume = append(resume, x.Date)
		}
		for _, p := range byCode[code] {
			bs, is := bars.Build(cal, ps, pub, p)
			if len(bs) == 0 {
				continue
			}
			data.Bars = append(data.Bars, bs...)
			issues = append(issues, is...)
			if !p.To.IsZero() {
				data.Delisted[code] = bs[len(bs)-1].Date
			}
			first, last := bs[0].Date, bs[len(bs)-1].Date
			for _, a := range slices.Concat(acts, slices.Collect(maps.Values(filled))) {
				if !a.ExDate.Before(first) && !a.ExDate.After(last) {
					data.Actions = append(data.Actions, a)
				}
			}
			exRows = append(exRows, reconcile(code, ps, exr, acts, filled, first, last, counts)...)
			gapRows = append(gapRows, gapRuns(code, bs, is, resume, counts)...)
		}
		if b, ok := fm[dsRevenue][code]; ok {
			fs, err := events.ParseRevenue(b, cal)
			if err != nil {
				log.Fatalf("%s %s: %v", dsRevenue, code, err)
			}
			data.Facts = append(data.Facts, fs...)
		}
	}

	if _, err := backtest.NewMarket(data); err != nil {
		log.Fatalf("NewMarket: %v", err)
	}
	for _, i := range issues {
		counts["issue "+i.Kind]++
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	issueRows := [][]string{{"code", "date", "kind", "detail"}}
	for _, i := range issues {
		issueRows = append(issueRows, []string{i.Code, i.Date.Format(time.DateOnly), i.Kind, i.Detail})
	}
	for name, rows := range map[string][][]string{
		"issues.csv":  issueRows,
		"exright.csv": append([][]string{{"code", "date", "kind", "prev_close", "cash", "ratio", "own", "published", "result"}}, exRows...),
		"gaps.csv":    append([][]string{{"code", "first", "last", "days", "explained_by_resumption"}}, gapRows...),
	} {
		if err := writeCSV(filepath.Join(*out, name), rows); err != nil {
			log.Fatal(err)
		}
	}

	fmt.Printf("calendar %s..%s (%d days)\n", cal[0].Format(time.DateOnly), cal[len(cal)-1].Format(time.DateOnly), len(cal))
	fmt.Printf("periods %d, without price data %d, bars %d, delisted %d, actions %d, facts %d\n",
		len(periods), missing, len(data.Bars), len(data.Delisted), len(data.Actions), len(data.Facts))
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k := range counts {
			if !yield(k) {
				return
			}
		}
	}) {
		fmt.Printf("%s: %d\n", k, counts[k])
	}
	fmt.Println("NewMarket: ok")
}

// reconcile compares the published ex-rights reference price with one
// computed from the previous close and the dividend policy:
// (close − cash) / (1 + stock dividend / par). Ex-days without a policy row
// are not reconciled: filled ones took their adjustment from the published
// price, the rest (mostly cash capital increases) left the price unchanged.
func reconcile(code string, ps []bars.Price, exr []events.ExRight, acts []backtest.Action, filled map[time.Time]backtest.Action, first, last time.Time, counts map[string]int) [][]string {
	var rows [][]string
	for _, x := range exr {
		if x.Date.Before(first) || x.Date.After(last) {
			continue
		}
		var prev decimal.Decimal
		for _, p := range ps {
			if !p.Date.Before(x.Date) {
				break
			}
			if p.Close.IsPositive() {
				prev = p.Close
			}
		}
		cash, ratio := decimal.Zero, decimal.NewFromInt(1)
		found := false
		for _, a := range acts {
			if a.ExDate.Equal(x.Date) {
				found = true
				cash = cash.Add(a.Cash)
				if !a.Ratio.IsZero() {
					ratio = ratio.Mul(a.Ratio)
				}
			}
		}
		own := prev.Sub(cash).Div(ratio).Round(2)
		result := "match"
		switch {
		case !found:
			result = "no_policy_row_no_effect"
			if _, ok := filled[x.Date]; ok {
				result = "no_policy_row_filled"
			}
		case own.Sub(x.Reference).Abs().GreaterThan(decimal.RequireFromString("0.01")):
			result = "mismatch"
		}
		counts["exright "+result]++
		rows = append(rows, []string{code, x.Date.Format(time.DateOnly), x.Kind, prev.String(), cash.String(), ratio.String(), own.String(), x.Reference.String(), result})
	}
	return rows
}

// gapRuns groups gap issues into runs of consecutive bars and marks a run
// explained when trading resumes on a capital-reduction or split date.
func gapRuns(code string, bs []backtest.Bar, is []bars.Issue, resumeDays []time.Time, counts map[string]int) [][]string {
	gap := map[time.Time]bool{}
	for _, i := range is {
		if i.Kind == bars.KindGap {
			gap[i.Date] = true
		}
	}
	resume := map[time.Time]bool{}
	for _, d := range resumeDays {
		resume[d] = true
	}
	var rows [][]string
	for i := 0; i < len(bs); i++ {
		if !gap[bs[i].Date] {
			continue
		}
		j := i
		for j+1 < len(bs) && gap[bs[j+1].Date] {
			j++
		}
		explained := j+1 < len(bs) && resume[bs[j+1].Date]
		counts[fmt.Sprintf("gap runs explained=%v", explained)]++
		rows = append(rows, []string{code, bs[i].Date.Format(time.DateOnly), bs[j].Date.Format(time.DateOnly), fmt.Sprint(j - i + 1), fmt.Sprint(explained)})
		i = j
	}
	return rows
}

// loadPeriods reads the latest snapshot of each official list.
func loadPeriods(root, manifest string) ([]listing.Period, error) {
	seen, err := rawstore.Seen(manifest)
	if err != nil {
		return nil, err
	}
	read := func(name, u string) ([]byte, error) {
		sha, ok := seen[u]
		if !ok {
			return nil, fmt.Errorf("%s: no snapshot of %s yet", manifest, u)
		}
		return rawstore.Read(root, name, sha)
	}
	nl, err := read("twse_newlisting", "https://openapi.twse.com.tw/v1/company/newlisting")
	if err != nil {
		return nil, err
	}
	dl, err := read("twse_delisted", "https://openapi.twse.com.tw/v1/company/suspendListingCsvAndHtml")
	if err != nil {
		return nil, err
	}
	co, err := read("twse_companies", "https://openapi.twse.com.tw/v1/opendata/t187ap03_L")
	if err != nil {
		return nil, err
	}
	return listing.Periods(nl, dl, co)
}

// loadFinMind returns the latest body per dataset and stock id.
func loadFinMind(root, manifest string) (map[string]map[string][]byte, error) {
	seen, err := rawstore.Seen(manifest)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string][]byte{}
	for u, sha := range seen {
		q, err := url.Parse(u)
		if err != nil {
			return nil, err
		}
		ds, id := q.Query().Get("dataset"), q.Query().Get("data_id")
		if id == "" && ds != dsSplit {
			continue // list-type datasets
		}
		body, err := rawstore.Read(root, "finmind/"+ds, sha)
		if err != nil {
			return nil, err
		}
		if out[ds] == nil {
			out[ds] = map[string][]byte{}
		}
		out[ds][id] = body
	}
	return out, nil
}

func writeCSV(path string, rows [][]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	if err := w.WriteAll(rows); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
