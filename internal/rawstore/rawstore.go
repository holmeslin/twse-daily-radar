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
	"os"
	"path/filepath"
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

// Put stores body under root/source/<sha256>.json.gz and appends an Entry to
// manifest, unless that body is already stored. It reports whether it was new.
// The store is append-only: existing files are never rewritten.
func Put(root, manifest, source, url string, body []byte, now time.Time) (Entry, bool, error) {
	e := Entry{SHA256: Hash(body), Source: source, URL: url, Bytes: len(body), FirstSeen: now.UTC()}
	path := filepath.Join(root, source, e.SHA256+".json.gz")
	if _, err := os.Stat(path); err == nil {
		return e, false, nil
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

	line, err := json.Marshal(e)
	if err != nil {
		return e, false, err
	}
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		return e, false, err
	}
	f, err := os.OpenFile(manifest, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return e, false, err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return e, false, err
	}
	return e, true, f.Close()
}
