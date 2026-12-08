// Package listing derives each TWSE common stock's listed periods from three
// official OpenAPI lists: 最近上市公司 (newlisting, a dated listing for every
// company listed since 2011), 終止上市公司 (every delisting since 2001) and
// 上市公司基本資料 (current companies, for listings older than newlisting).
package listing

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Period is one listed spell of a code. From is the first trading day on
// TWSE; zero means listed before the lists' coverage. To is the delisting
// date, exclusive; zero means still listed. Transfer marks a move from TPEx
// (櫃轉市): no IPO window without price limits, and the base carries over.
type Period struct {
	Code     string
	From, To time.Time
	Transfer bool
}

// Periods parses the three OpenAPI responses. Codes are joined on dates, not
// codes alone, because TWSE reuses codes of delisted companies.
//
// Out of scope: TDRs (codes starting with 91) and anything that was ever on
// the innovation board (創新板), which only qualified investors may trade and
// whose move to the main board has no dated official list.
func Periods(newlisting, delisted, companies []byte) ([]Period, error) {
	var nl []struct{ Code, ApprovedListingDate, Note string }
	var dl []struct{ Code, DelistingDate string }
	var co []struct {
		Code string `json:"公司代號"`
		Date string `json:"上市日期"`
	}
	for _, x := range []struct {
		b []byte
		v any
	}{{newlisting, &nl}, {delisted, &dl}, {companies, &co}} {
		if err := json.Unmarshal(x.b, x.v); err != nil {
			return nil, err
		}
	}

	type event struct {
		day      time.Time
		listing  bool
		transfer bool
	}
	events := map[string][]event{}
	excluded := map[string]bool{}
	dated := map[string]bool{}
	for _, x := range nl {
		if strings.Contains(x.Note, "創新板") {
			excluded[x.Code] = true
		}
		if x.ApprovedListingDate == "" {
			continue
		}
		day, err := roc(x.ApprovedListingDate)
		if err != nil {
			return nil, fmt.Errorf("newlisting %s: %w", x.Code, err)
		}
		events[x.Code] = append(events[x.Code], event{day, true, strings.Contains(x.Note, "櫃轉市")})
		dated[x.Code] = true
	}
	lastDelisting := map[string]time.Time{}
	for _, x := range dl {
		day, err := roc(strings.ReplaceAll(x.DelistingDate, "/", ""))
		if err != nil {
			return nil, fmt.Errorf("delisted %s: %w", x.Code, err)
		}
		events[x.Code] = append(events[x.Code], event{day: day})
		if day.After(lastDelisting[x.Code]) {
			lastDelisting[x.Code] = day
		}
	}
	for _, x := range co {
		if dated[x.Code] {
			continue
		}
		day, err := time.Parse("20060102", x.Date)
		if err != nil {
			return nil, fmt.Errorf("companies %s: %w", x.Code, err)
		}
		// A current company on a reused code can carry a date older than the
		// old company's delisting (2301): its spell starts at that delisting.
		// Appended after delistings, so the stable sort closes the old spell first.
		if day.Before(lastDelisting[x.Code]) {
			day = lastDelisting[x.Code]
		}
		events[x.Code] = append(events[x.Code], event{day: day, listing: true})
	}

	var out []Period
	for code, es := range events {
		if !inScope(code) || excluded[code] {
			continue
		}
		slices.SortStableFunc(es, func(a, b event) int { return a.day.Compare(b.day) })
		var open *Period
		for _, e := range es {
			switch {
			case e.listing && open != nil:
				return nil, fmt.Errorf("%s listed on %s while already listed since %s", code, e.day.Format(time.DateOnly), open.From.Format(time.DateOnly))
			case e.listing:
				open = &Period{Code: code, From: e.day, Transfer: e.transfer}
			case open != nil:
				open.To = e.day
				out = append(out, *open)
				open = nil
			default: // delisted with no listing in the lists: listed before their coverage
				out = append(out, Period{Code: code, To: e.day})
			}
		}
		if open != nil {
			out = append(out, *open)
		}
	}
	isOpen := map[string]bool{}
	for _, p := range out {
		if p.To.IsZero() {
			isOpen[p.Code] = true
		}
	}
	for _, x := range co {
		if inScope(x.Code) && !excluded[x.Code] && !isOpen[x.Code] {
			return nil, fmt.Errorf("%s is a current company but its last period ended", x.Code)
		}
	}
	slices.SortFunc(out, func(a, b Period) int { return cmp.Or(cmp.Compare(a.Code, b.Code), a.From.Compare(b.From)) })
	return out, nil
}

// inScope keeps 4-digit codes and drops TDRs (91xx).
func inScope(code string) bool { return len(code) == 4 && !strings.HasPrefix(code, "91") }

// On returns the period of ps that covers day.
func On(ps []Period, day time.Time) (Period, bool) {
	for _, p := range ps {
		if !day.Before(p.From) && (p.To.IsZero() || day.Before(p.To)) {
			return p, true
		}
	}
	return Period{}, false
}

// roc parses an ROC date YYYMMDD (or YYMMDD) into a Gregorian date.
func roc(s string) (time.Time, error) {
	if len(s) < 6 {
		return time.Time{}, fmt.Errorf("bad ROC date %q", s)
	}
	y, err := strconv.Atoi(s[:len(s)-4])
	if err != nil {
		return time.Time{}, fmt.Errorf("bad ROC date %q", s)
	}
	return time.Parse("20060102", strconv.Itoa(y+1911)+s[len(s)-4:])
}
