// Command seed writes a demo database filled with the fake business from internal/seed:
// for CI's demo screenshots, or a clean local demo.
//
//	go run ./cmd/seed -out /tmp/demo.db                 # dated relative to today
//	go run ./cmd/seed -out /tmp/demo.db -today 2026-10-15
//	go run ./cmd/seed -snapshot v0.16.0               # release snapshot for the upgrade test
//
// It only ever writes the path given with -out, and refuses an existing file: it can't
// touch the app's own database by accident. To open the result in the app, point
// Settings → Database at it (or, in CI, a temp config dir; see bot/docs/DESIGN.md).
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"gopal-v2/internal/db"
	"gopal-v2/internal/seed"
)

func main() {
	out := flag.String("out", "", "path of the database file to create (required; must not exist)")
	todayFlag := flag.String("today", "", "date to seed relative to, YYYY-MM-DD (default: today)")
	snapshot := flag.String("snapshot", "", "release version: write internal/db/testdata/upgrade/<version>.sql instead of a .db")
	flag.Parse()
	var err error
	if *snapshot != "" {
		err = writeSnapshot(*snapshot, "internal/db/testdata/upgrade")
	} else {
		err = run(*out, *todayFlag)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(out, todayFlag string) error {
	if out == "" {
		return errors.New("-out is required")
	}
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite it", out)
	}
	today := time.Now()
	if todayFlag != "" {
		t, err := time.Parse("2006-01-02", todayFlag)
		if err != nil {
			return fmt.Errorf("-today: %w", err)
		}
		today = t
	}
	conn, err := db.OpenAt(out)
	if err != nil {
		return err
	}
	defer conn.Close()
	d, err := seed.Populate(conn, today)
	if err != nil {
		return err
	}
	fmt.Printf("seeded %s as of %s: %d companies, %d items, %d customers, %d bills, %d orders (%d delivered)\n",
		out, today.Format(seed.DateLayout), len(d.Companies), len(d.Items), len(d.Customers), len(d.Bills), len(d.Orders), len(d.Delivered))
	return nil
}

// SnapshotToday is the fixed date release snapshots are seeded as of, so a snapshot
// only differs from the previous one where the schema did.
var SnapshotToday = time.Date(2026, time.October, 15, 0, 0, 0, 0, time.UTC)

var versionRe = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// writeSnapshot seeds a temp database with the current code's migrations and writes
// it as SQL to dir/<version>.sql: the shape of a database as that release leaves it.
func writeSnapshot(version, dir string) error {
	if !versionRe.MatchString(version) {
		return fmt.Errorf("-snapshot wants a release version like v0.16.0, got %q", version)
	}
	path := filepath.Join(dir, version+".sql")
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite a release snapshot", path)
	}
	tmp, err := os.MkdirTemp("", "gopal-snapshot")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	conn, err := db.OpenAt(filepath.Join(tmp, "snap.db"))
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := seed.Populate(conn, SnapshotToday); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := seed.Dump(conn, f); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n", path)
	return nil
}
