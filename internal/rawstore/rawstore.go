// Package rawstore keeps official responses byte-for-byte, named by the
// sha256 of the raw body, and appends one manifest line per new body.
package rawstore

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Entry is one manifest line. FirstSeen is when this exact body was first
// fetched: the fetch-time axis. The publication-date axis lives inside the
// body (e.g. the Date column) and is parsed later.
type Entry struct {
	SHA256    string    `json:"sha256"`
	Source    string    `json:"source"`
	URL       string    `json:"url"`
	Bytes     int       `json:"bytes"`
	FirstSeen time.Time `json:"first_seen"`
}

// Hash returns the hex sha256 of body.
func Hash(body []byte) string {
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:])
}

// Validate rejects anything that is not a JSON array. Block pages often come
// back as HTTP 200 with HTML, so status alone proves nothing.
func Validate(body []byte) (rows int, err error) {
	var arr []json.RawMessage
	if err := json.Unmarshal(body, &arr); err != nil {
		return 0, fmt.Errorf("not a JSON array: %w", err)
	}
	return len(arr), nil
}

// Put stores body under root/source/<sha256>.json.gz, unless it is already
// stored, and appends an Entry to manifest unless the manifest already maps url
// to this body. It reports whether the body was new to the store.
// The store is append-only: existing files are never rewritten.
func Put(root, manifest, source, url string, body []byte, now time.Time) (Entry, bool, error) {
	e := Entry{SHA256: Hash(body), Source: source, URL: url, Bytes: len(body), FirstSeen: now.UTC()}
	path := filepath.Join(root, source, e.SHA256+".json.gz")
	if _, err := os.Stat(path); err == nil {
		// Another URL with the same body, or a manifest push that failed after the store was pushed.
		seen, err := Seen(manifest)
		if err != nil || seen[url] == e.SHA256 {
			return e, false, err
		}
		return e, false, Record(manifest, e)
	} else if !errors.Is(err, os.ErrNotExist) {
		return e, false, err
	}

	var gz bytes.Buffer
	w := gzip.NewWriter(&gz) // zero header ModTime keeps the output deterministic
	if _, err := w.Write(body); err != nil {
		return e, false, err
	}
	if err := w.Close(); err != nil {
		return e, false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return e, false, err
	}
	// Write to a temp file and rename, so a crash never leaves a truncated body.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, gz.Bytes(), 0o644); err != nil {
		return e, false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return e, false, err
	}

	return e, true, Record(manifest, e)
}

// Record appends one manifest line for e.
func Record(manifest string, e Entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(manifest, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// SameRun is how far apart two sources' fetches can be and still belong to one
// snapshot run.
const SameRun = 10 * time.Minute

// entries parses every manifest line in file order.
func entries(manifest string) ([]Entry, error) {
	b, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	var es []Entry
	for i, line := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", manifest, i+1, err)
		}
		es = append(es, e)
	}
	return es, nil
}

// Seen maps each URL recorded in manifest to its latest sha256. A missing
// manifest means nothing has been stored yet.
func Seen(manifest string) (map[string]string, error) {
	seen := map[string]string{}
	es, err := entries(manifest)
	if errors.Is(err, os.ErrNotExist) {
		return seen, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		seen[e.URL] = e.SHA256
	}
	return seen, nil
}

// Versions returns every manifest line of source, oldest FirstSeen first. A
// missing manifest is an error: callers read history, not first-run state.
func Versions(manifest, source string) ([]Entry, error) {
	es, err := entries(manifest)
	if err != nil {
		return nil, err
	}
	vs := slices.DeleteFunc(es, func(e Entry) bool { return e.Source != source })
	slices.SortStableFunc(vs, func(a, b Entry) int { return a.FirstSeen.Compare(b.FirstSeen) })
	return vs, nil
}

// AsOf returns the last version in vs (sorted by Versions) first seen no later
// than t, and false when t is before the first one.
func AsOf(vs []Entry, t time.Time) (Entry, bool) {
	for i := len(vs) - 1; i >= 0; i-- {
		if !vs[i].FirstSeen.After(t) {
			return vs[i], true
		}
	}
	return Entry{}, false
}

// Read returns the raw body stored under root/source/<sha256>.json.gz.
func Read(root, source, sha string) ([]byte, error) {
	f, err := os.Open(filepath.Join(root, source, sha+".json.gz"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}
