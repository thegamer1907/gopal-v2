package appdocs

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: "gopal-v2-main/" + name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

var repo = map[string]string{
	"docs/FEATURES.md":                 "# Features\n## Shipped\n- Purchase Bill with Final Rate column\n",
	"docs/UI.md":                       "# UI\n### Reports (`/reports`)\nSales Report shows Final Amount and Company.\n",
	"docs/DECISIONS.md":                "# Decision Log\n### Sales Report column order\nQty before Item.\n",
	"frontend/src/pages/Reports.tsx":   "export function Reports() {\n  // Sales Report\n}\n",
	"internal/reports/order_report.go": "package reports\n// WriteOrderReport writes the Sales Report\n",
	"internal/reports/x_test.go":       "package reports // sales report test\n",
	"bot/docs/DESIGN.md":               "# gopal-bot sales report secret plans\n",
	"frontend/wailsjs/go/main/App.js":  "// generated sales report\n",
	"frontend/src/logo.png":            "binary",
}

func fetch(t *testing.T) (*Index, string) {
	t.Helper()
	body := tarball(t, repo)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	dir := t.TempDir()
	idx, err := Fetch(context.Background(), srv.Client(), srv.URL, dir)
	if err != nil {
		t.Fatal(err)
	}
	return idx, dir
}

func TestFetchFiltersAndSwaps(t *testing.T) {
	idx, dir := fetch(t)
	if idx.FileCount() != 5 {
		t.Fatalf("indexed %d files: %v", idx.FileCount(), idx.paths)
	}
	for _, p := range idx.paths {
		if strings.HasPrefix(p, "bot/") || strings.Contains(p, "wailsjs") || strings.HasSuffix(p, "_test.go") {
			t.Errorf("should not be indexed: %s", p)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "current" {
		t.Fatalf("leftover dirs after swap: %v", entries)
	}
	// Reload from disk gives the same content.
	again, err := Load(filepath.Join(dir, "current"))
	if err != nil || again.FileCount() != 5 {
		t.Fatalf("reload: %v %d", err, again.FileCount())
	}
}

func TestFetchFailureKeepsOldCopy(t *testing.T) {
	_, dir := fetch(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL, dir); err == nil {
		t.Fatal("want error on 502")
	}
	idx, err := Load(filepath.Join(dir, "current"))
	if err != nil || idx.FileCount() != 5 {
		t.Fatalf("old copy damaged: %v", err)
	}
}

func TestSearchRanksDocsFirstWithSection(t *testing.T) {
	idx, _ := fetch(t)
	hits := idx.Search("sales report kaise", "all", 10)
	if len(hits) < 3 {
		t.Fatalf("hits: %+v", hits)
	}
	if !strings.HasPrefix(hits[0].Path, "docs/") {
		t.Errorf("docs should rank first, got %s", hits[0].Path)
	}
	var found bool
	for _, h := range hits {
		if h.Path == "docs/DECISIONS.md" && h.Section == "Sales Report column order" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected DECISIONS hit with its section heading: %+v", hits)
	}
	if got := idx.Search("sales", "go", 10); len(got) != 1 || got[0].Path != "internal/reports/order_report.go" {
		t.Errorf("go scope: %+v", got)
	}
	if got := idx.Search("kaise kya", "all", 10); got != nil {
		t.Errorf("stop words only should give no hits: %+v", got)
	}
}

func TestReadSandboxAndRanges(t *testing.T) {
	idx, _ := fetch(t)
	out, err := idx.Read("docs/UI.md", 2, 3)
	if err != nil || !strings.Contains(out, "2\t### Reports") || !strings.Contains(out, "3\tSales Report") {
		t.Fatalf("read: %q %v", out, err)
	}
	for _, bad := range []string{"../etc/passwd", "bot/docs/DESIGN.md", "/docs/../../x", "frontend/wailsjs/go/main/App.js"} {
		if _, err := idx.Read(bad, 0, 0); !errors.Is(err, ErrNotFound) {
			t.Errorf("Read(%q) = %v, want ErrNotFound", bad, err)
		}
	}
	if _, err := idx.Read("/docs/UI.md", 0, 0); err != nil {
		t.Errorf("leading slash should be tolerated: %v", err)
	}
}

func TestDigest(t *testing.T) {
	idx, _ := fetch(t)
	d := idx.Digest()
	if !strings.Contains(d, `<doc path="docs/FEATURES.md">`) || !strings.Contains(d, `<doc path="docs/UI.md">`) ||
		strings.Contains(d, "DECISIONS") {
		t.Fatalf("digest: %s", d)
	}
}
