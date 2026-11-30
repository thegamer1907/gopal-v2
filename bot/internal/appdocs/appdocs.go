// Package appdocs keeps a local, read-only copy of gopal-v2's docs and source so the
// agent can answer "how do I…" questions (tools search_app_docs / read_repo_file).
//
// The copy comes from the public repo's tarball (plain HTTPS, no git needed in the
// image), filtered to text the agent should see, and is swapped in atomically. If a
// refresh fails the previous copy keeps serving.
package appdocs

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Index is an immutable in-memory snapshot of the filtered repo.
type Index struct {
	files     map[string][]string // repo-relative path → lines
	paths     []string            // sorted
	FetchedAt time.Time
}

const (
	maxFileBytes  = 512 << 10
	maxReadLines  = 400
	digestDocs    = "docs/FEATURES.md,docs/UI.md"
	snippetMaxLen = 220
)

// Include reports whether a repo path is worth indexing: product docs, frontend
// source, and Go source — not the bot itself, generated bindings, tests, or tooling.
func Include(p string) bool {
	p = path.Clean(p)
	for _, skip := range []string{"bot/", "graft/", ".github/", "frontend/wailsjs/", "frontend/node_modules/", "build/"} {
		if strings.HasPrefix(p, skip) {
			return false
		}
	}
	if strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, ".test.ts") {
		return false
	}
	switch {
	case strings.HasPrefix(p, "docs/") && strings.HasSuffix(p, ".md"):
		return true
	case p == "README.md":
		return true
	case strings.HasPrefix(p, "frontend/src/") && (strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".tsx")):
		return true
	case strings.HasSuffix(p, ".go"):
		return true
	}
	return false
}

// Fetch downloads tarballURL (a gzipped tar whose entries share one top-level
// directory, as GitHub's codeload serves them), keeps the files Include accepts, and
// atomically replaces dir/current. It returns the freshly loaded Index.
func Fetch(ctx context.Context, client *http.Client, tarballURL, dir string) (*Index, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tarballURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", tarballURL, resp.StatusCode)
	}

	next := filepath.Join(dir, fmt.Sprintf("next-%d", time.Now().UnixNano()))
	if err := extract(resp.Body, next); err != nil {
		os.RemoveAll(next)
		return nil, err
	}
	idx, err := Load(next)
	if err != nil || len(idx.files) == 0 {
		os.RemoveAll(next)
		if err == nil {
			err = errors.New("tarball contained no indexable files")
		}
		return nil, err
	}
	current := filepath.Join(dir, "current")
	old := filepath.Join(dir, fmt.Sprintf("old-%d", time.Now().UnixNano()))
	if _, err := os.Stat(current); err == nil {
		if err := os.Rename(current, old); err != nil {
			os.RemoveAll(next)
			return nil, err
		}
	}
	if err := os.Rename(next, current); err != nil {
		os.Rename(old, current) // best-effort restore
		return nil, err
	}
	os.RemoveAll(old)
	return Load(current)
}

func extract(r io.Reader, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("gunzip: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("untar: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		// Strip the "<repo>-<ref>/" prefix; reject anything that escapes dst.
		name := path.Clean(h.Name)
		if i := strings.IndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		} else {
			continue
		}
		if !Include(name) || h.Size > maxFileBytes || strings.HasPrefix(name, "../") || path.IsAbs(name) {
			continue
		}
		out := filepath.Join(dst, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, io.LimitReader(tr, maxFileBytes))
		f.Close()
		if err != nil {
			return err
		}
	}
}

// Load builds an Index from an extracted directory.
func Load(dir string) (*Index, error) {
	idx := &Index{files: map[string][]string{}}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	idx.FetchedAt = st.ModTime()
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !Include(rel) {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		var lines []string
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			lines = append(lines, sc.Text())
		}
		if err := sc.Err(); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		idx.files[rel] = lines
		idx.paths = append(idx.paths, rel)
		return nil
	})
	sort.Strings(idx.paths)
	return idx, err
}

// FileCount is for logs and status.
func (x *Index) FileCount() int { return len(x.files) }

// Digest returns the docs that are always in the agent's (cached) context: what the
// app does and how its screens work.
func (x *Index) Digest() string {
	var b strings.Builder
	for _, p := range strings.Split(digestDocs, ",") {
		lines, ok := x.files[p]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "<doc path=%q>\n%s\n</doc>\n", p, strings.Join(lines, "\n"))
	}
	return b.String()
}

// Hit is one search result.
type Hit struct {
	Path    string `json:"path"`
	Line    int    `json:"line"` // 1-based
	Section string `json:"section,omitempty"`
	Snippet string `json:"snippet"`
}

// Search finds lines matching the query's words (case-insensitive), ranked by how
// many distinct words a line contains, docs before code. scope: docs|frontend|go|all.
func (x *Index) Search(query, scope string, limit int) []Hit {
	terms := terms(query)
	if len(terms) == 0 || limit <= 0 {
		return nil
	}
	need := 1
	if len(terms) >= 3 {
		need = (len(terms) + 1) / 2
	}
	type scored struct {
		Hit
		score, prio int
	}
	var all []scored
	for _, p := range x.paths {
		prio, ok := scopePriority(p, scope)
		if !ok {
			continue
		}
		section := ""
		perFile := 0
		for i, line := range x.files[p] {
			if strings.HasPrefix(p, "docs/") && strings.HasPrefix(line, "#") {
				section = strings.TrimSpace(strings.TrimLeft(line, "#"))
			}
			low := strings.ToLower(line)
			s := 0
			for _, t := range terms {
				if strings.Contains(low, t) {
					s++
				}
			}
			if s < need || perFile >= 5 {
				continue
			}
			perFile++
			all = append(all, scored{Hit{Path: p, Line: i + 1, Section: section, Snippet: clip(strings.TrimSpace(line))}, s, prio})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].prio < all[j].prio
	})
	out := make([]Hit, 0, min(limit, len(all)))
	for _, s := range all[:min(limit, len(all))] {
		out = append(out, s.Hit)
	}
	return out
}

func scopePriority(p, scope string) (int, bool) {
	isDocs := strings.HasPrefix(p, "docs/") || p == "README.md"
	isFront := strings.HasPrefix(p, "frontend/")
	isGo := strings.HasSuffix(p, ".go")
	switch scope {
	case "docs":
		return 0, isDocs
	case "frontend":
		return 0, isFront
	case "go":
		return 0, isGo
	}
	switch {
	case isDocs:
		return 0, true
	case isFront:
		return 1, true
	default:
		return 2, true
	}
}

var stop = map[string]bool{"the": true, "and": true, "how": true, "kaise": true, "kya": true, "hai": true, "me": true,
	"mein": true, "ka": true, "ki": true, "ke": true, "to": true, "in": true, "of": true, "do": true, "is": true, "a": true}

func terms(q string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r == '_' || r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r > 127)
	}) {
		if len(f) < 2 || stop[f] || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func clip(s string) string {
	if len(s) <= snippetMaxLen {
		return s
	}
	cut := snippetMaxLen
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// ErrNotFound is returned by Read for paths outside the index.
var ErrNotFound = errors.New("file not in the indexed repo copy")

// Read returns lines [start, end] (1-based, inclusive) of an indexed file, numbered,
// at most maxReadLines. start/end ≤ 0 mean "from the beginning" / "as far as allowed".
func (x *Index) Read(p string, start, end int) (string, error) {
	p = path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "/"))
	lines, ok := x.files[p]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrNotFound, p)
	}
	if start <= 0 {
		start = 1
	}
	if end <= 0 || end > len(lines) {
		end = len(lines)
	}
	if end-start+1 > maxReadLines {
		end = start + maxReadLines - 1
	}
	if start > len(lines) {
		return fmt.Sprintf("(%s has only %d lines)", p, len(lines)), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s lines %d-%d of %d\n", p, start, end, len(lines))
	for i := start; i <= end; i++ {
		fmt.Fprintf(&b, "%d\t%s\n", i, lines[i-1])
	}
	return b.String(), nil
}
