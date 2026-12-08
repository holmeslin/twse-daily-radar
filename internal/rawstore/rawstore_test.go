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
