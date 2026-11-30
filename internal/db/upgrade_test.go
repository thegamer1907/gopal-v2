package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestUpgradeFromReleaseSnapshots is the upgrade check: every file in
// testdata/upgrade is a database exactly as a past release left it (fake seed data,
// written by `go run ./cmd/seed -snapshot vX.Y.Z` at release time). Each must open
// with today's migrations without losing a row and stay readable by the app, because
// that's what happens to the client's real database when he updates.
func TestUpgradeFromReleaseSnapshots(t *testing.T) {
	snaps, err := filepath.Glob(filepath.Join("testdata", "upgrade", "v*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) == 0 {
		t.Fatal("no release snapshots in testdata/upgrade: the upgrade check would test nothing")
	}
	for _, snap := range snaps {
		t.Run(filepath.Base(snap), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "old.db")
			before := loadSnapshot(t, snap, path)

			conn, err := OpenAt(path) // runs today's migrations on the old database
			if err != nil {
				t.Fatalf("upgrading %s: %v", filepath.Base(snap), err)
			}
			defer conn.Close()
			after := rowCounts(t, conn)
			for table, n := range before {
				if table == "schema_migrations" {
					if after[table] < n {
						t.Errorf("schema_migrations shrank: %d → %d", n, after[table])
					}
					continue
				}
				if after[table] != n {
					t.Errorf("%s: %d rows before upgrade, %d after", table, n, after[table])
				}
			}

			// The app's own reads still work on the upgraded data.
			reads := map[string]func() (int, error){
				"companies":      func() (int, error) { x, err := ListCompanies(conn); return len(x), err },
				"items":          func() (int, error) { x, err := ListItems(conn); return len(x), err },
				"customers":      func() (int, error) { x, err := ListCustomers(conn); return len(x), err },
				"purchase_bills": func() (int, error) { x, err := ListPurchaseBills(conn); return len(x), err },
				"sales_orders":   func() (int, error) { x, err := ListSalesOrders(conn); return len(x), err },
			}
			for table, read := range reads {
				n, err := read()
				if err != nil {
					t.Errorf("reading %s after upgrade: %v", table, err)
				} else if n != before[table] || n == 0 {
					t.Errorf("%s: the app reads %d rows after upgrade, the snapshot had %d", table, n, before[table])
				}
			}
		})
	}
}

// loadSnapshot recreates a snapshot at path without running migrations, and returns
// its row count per table.
func loadSnapshot(t *testing.T, snap, path string) map[string]int {
	t.Helper()
	text, err := os.ReadFile(snap)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(string(text)); err != nil {
		t.Fatalf("load %s: %v", snap, err)
	}
	return rowCounts(t, raw)
}

func rowCounts(t *testing.T, conn *sql.DB) map[string]int {
	t.Helper()
	rows, err := conn.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		rows.Scan(&name)
		tables = append(tables, name)
	}
	rows.Close()
	sort.Strings(tables)
	out := map[string]int{}
	for _, name := range tables {
		var n int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM "` + strings.ReplaceAll(name, `"`, `""`) + `"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out[name] = n
	}
	return out
}
