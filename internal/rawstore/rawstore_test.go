package rawstore

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPutIsIdempotentAndByteExact(t *testing.T) {
	dir := t.TempDir()
	root, manifest := filepath.Join(dir, "raw"), filepath.Join(dir, "manifest.jsonl")
	body := []byte(`[{"Code":"2330","Date":"1151208"}]`)
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)

	e, isNew, err := Put(root, manifest, "twse_stock_day_all", "u", body, now)
	if err != nil || !isNew {
		t.Fatalf("first put: new=%v err=%v", isNew, err)
	}
	if _, isNew, err = Put(root, manifest, "twse_stock_day_all", "u", body, now.Add(time.Hour)); err != nil || isNew {
		t.Fatalf("second put: new=%v err=%v", isNew, err)
	}

	m, _ := os.ReadFile(manifest)
	if n := strings.Count(string(m), "\n"); n != 1 {
		t.Fatalf("manifest lines = %d, want 1", n)
	}

	gz, err := os.ReadFile(filepath.Join(root, "twse_stock_day_all", e.SHA256+".json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	if !bytes.Equal(got, body) || Hash(got) != e.SHA256 {
		t.Fatal("stored body differs from fetched body")
	}

	// A corrected body is a new version; the old one stays.
	if _, isNew, _ := Put(root, manifest, "twse_stock_day_all", "u", []byte(`[]`), now); !isNew {
		t.Fatal("changed body should be stored as a new version")
	}
}

func TestValidateRejectsBlockPages(t *testing.T) {
	for _, body := range []string{"<html>FOR SECURITY REASONS</html>", "", `{"stat":"error"}`} {
		if _, err := Validate([]byte(body)); err == nil {
			t.Errorf("Validate(%q) accepted a non-array body", body)
		}
	}
	if n, err := Validate([]byte(`[{},{}]`)); err != nil || n != 2 {
		t.Errorf("Validate array: n=%d err=%v", n, err)
	}
}

func TestSeenListsStoredURLs(t *testing.T) {
	dir := t.TempDir()
	root, manifest := filepath.Join(dir, "raw"), filepath.Join(dir, "manifest.jsonl")
	if seen, err := Seen(manifest); err != nil || len(seen) != 0 {
		t.Fatalf("missing manifest: seen=%v err=%v", seen, err)
	}
	now := time.Now()
	Put(root, manifest, "s", "u1", []byte(`[1]`), now)
	Put(root, manifest, "s", "u2", []byte(`[2]`), now)
	seen, err := Seen(manifest)
	if err != nil || seen["u1"] != Hash([]byte(`[1]`)) || seen["u2"] == "" || len(seen) != 2 {
		t.Fatalf("seen = %v, err = %v", seen, err)
	}
	body, err := Read(root, "s", seen["u1"])
	if err != nil || string(body) != `[1]` {
		t.Fatalf("Read = %q, %v", body, err)
	}
}

// Two URLs can return the same body (e.g. two empty days). The manifest
// must still map both URLs, or a rerun would fetch the second one again.
func TestPutMapsAnotherURLToAStoredBody(t *testing.T) {
	dir := t.TempDir()
	root, manifest := filepath.Join(dir, "raw"), filepath.Join(dir, "manifest.jsonl")
	e, _, _ := Put(root, manifest, "s", "u1", []byte(`[]`), time.Now())
	if _, isNew, _ := Put(root, manifest, "s", "u2", []byte(`[]`), time.Now()); isNew {
		t.Fatal("same body should not be stored twice")
	}
	if seen, _ := Seen(manifest); seen["u2"] != e.SHA256 {
		t.Fatalf("seen = %v, want u2 mapped", seen)
	}
}

// The private store can be pushed while the public manifest push fails; the
// next run sees the body already stored and must still record it.
func TestPutRecordsAStoredBodyMissingFromTheManifest(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "raw")
	Put(root, filepath.Join(dir, "lost.jsonl"), "s", "u", []byte(`[1]`), time.Now())
	manifest := filepath.Join(dir, "manifest.jsonl")
	if _, isNew, err := Put(root, manifest, "s", "u", []byte(`[1]`), time.Now()); err != nil || isNew {
		t.Fatalf("rerun: new=%v err=%v", isNew, err)
	}
	if seen, _ := Seen(manifest); seen["u"] != Hash([]byte(`[1]`)) {
		t.Fatalf("seen = %v, want u recorded", seen)
	}
}

func TestAsOf(t *testing.T) {
	d := func(h, m int) time.Time { return time.Date(2026, 12, 8, h, m, 0, 0, time.UTC) }
	vs := []Entry{
		{SHA256: "aaa", FirstSeen: d(10, 0)},
		{SHA256: "bbb", FirstSeen: d(12, 0)},
		{SHA256: "ccc", FirstSeen: d(14, 0)},
	}
	if _, ok := AsOf(vs, d(9, 59)); ok {
		t.Fatal("before the first version should report false")
	}
	for _, c := range []struct {
		at   time.Time
		want string
	}{{d(10, 0), "aaa"}, {d(12, 0), "bbb"}, {d(13, 59), "bbb"}, {d(23, 0), "ccc"}} {
		if got, ok := AsOf(vs, c.at); !ok || got.SHA256 != c.want {
			t.Errorf("AsOf(%v) = %q, %v; want %q", c.at, got.SHA256, ok, c.want)
		}
	}
	if _, ok := AsOf(nil, d(12, 0)); ok {
		t.Fatal("no versions should report false")
	}
}

func TestVersionsFiltersAndSorts(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.jsonl")
	d := func(h int) time.Time { return time.Date(2026, 12, 8, h, 0, 0, 0, time.UTC) }
	// 兩個來源、順序打亂，附一個空行
	for _, e := range []Entry{
		{SHA256: "s3", Source: "src_a", FirstSeen: d(14)},
		{SHA256: "t1", Source: "src_b", FirstSeen: d(11)},
		{SHA256: "s1", Source: "src_a", FirstSeen: d(10)},
		{SHA256: "s2", Source: "src_a", FirstSeen: d(12)},
	} {
		if err := Record(manifest, e); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.OpenFile(manifest, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	vs, err := Versions(manifest, "src_a")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range vs {
		got = append(got, e.SHA256)
	}
	if strings.Join(got, ",") != "s1,s2,s3" {
		t.Fatalf("versions = %v, want s1,s2,s3", got)
	}
	if _, err := Versions(filepath.Join(dir, "missing.jsonl"), "src_a"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing manifest: err = %v, want ErrNotExist", err)
	}
}
