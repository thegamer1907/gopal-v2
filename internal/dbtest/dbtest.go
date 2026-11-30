// Package dbtest gives tests a database: a fresh SQLite file in a temp folder with the
// real migrations applied, optionally filled with the fake business from internal/seed.
// Tests must never open the app's default database path (CLAUDE.md working rules).
//
//	conn := dbtest.New(t)               // empty, migrated
//	conn, data := dbtest.Seeded(t)      // + seed data dated relative to dbtest.Today
//	id := data.Items["Rusk 300g"]
package dbtest

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"gopal-v2/internal/db"
	"gopal-v2/internal/seed"
)

// Today is the fixed "today" seeded tests use, so dates and day counts never change.
var Today = time.Date(2026, time.October, 15, 0, 0, 0, 0, time.UTC)

// New returns an empty, migrated database in t's temp folder, closed when the test ends.
func New(t testing.TB) *sql.DB {
	t.Helper()
	conn, err := db.OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// Seeded returns a new database filled by seed.Populate as of Today.
func Seeded(t testing.TB) (*sql.DB, seed.Data) {
	t.Helper()
	conn := New(t)
	data, err := seed.Populate(conn, Today)
	if err != nil {
		t.Fatalf("seed test db: %v", err)
	}
	return conn, data
}

// Date formats a date the way the app stores it (e.g. 01-Oct-26), daysAgo before Today.
func Date(daysAgo int) string { return Today.AddDate(0, 0, -daysAgo).Format(seed.DateLayout) }
