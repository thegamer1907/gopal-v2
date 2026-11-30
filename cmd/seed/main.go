// Command seed writes a demo database filled with the fake business from internal/seed:
// for CI's demo screenshots, or a clean local demo.
//
//	go run ./cmd/seed -out /tmp/demo.db                 # dated relative to today
//	go run ./cmd/seed -out /tmp/demo.db -today 2026-10-15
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
	"time"

	"gopal-v2/internal/db"
	"gopal-v2/internal/seed"
)

func main() {
	out := flag.String("out", "", "path of the database file to create (required; must not exist)")
	todayFlag := flag.String("today", "", "date to seed relative to, YYYY-MM-DD (default: today)")
	flag.Parse()
	if err := run(*out, *todayFlag); err != nil {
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
