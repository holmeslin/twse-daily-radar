package rawstore

import (
	"bytes"
	"compress/gzip"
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
