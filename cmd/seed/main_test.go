package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopal-v2/internal/db"
)

func TestRunWritesSeededDatabase(t *testing.T) {
	out := filepath.Join(t.TempDir(), "demo.db")
	if err := run(out, "2026-10-15"); err != nil {
		t.Fatal(err)
	}
	conn, err := db.OpenAt(out)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	orders, err := db.ListSalesOrders(conn)
	if err != nil || len(orders) != 10 {
		t.Fatalf("orders %d %v", len(orders), err)
	}
}

func TestRunRefusesExistingFileAndBadInput(t *testing.T) {
	existing := filepath.Join(t.TempDir(), "real.db")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(existing, ""); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("existing file: %v", err)
	}
	if b, _ := os.ReadFile(existing); string(b) != "x" {
		t.Fatal("existing file was modified")
	}
	if err := run("", ""); err == nil {
		t.Fatal("missing -out accepted")
	}
	if err := run(filepath.Join(t.TempDir(), "x.db"), "15-10-2026"); err == nil {
		t.Fatal("bad -today accepted")
	}
}

func TestWriteSnapshotGuards(t *testing.T) {
	dir := t.TempDir()
	if err := writeSnapshot("v9.9.9", dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "v9.9.9.sql"))
	if err != nil || !strings.Contains(string(b), "CREATE TABLE companies") {
		t.Fatalf("snapshot: %v", err)
	}
	if err := writeSnapshot("v9.9.9", dir); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("overwrite: %v", err)
	}
	if err := writeSnapshot("latest", dir); err == nil {
		t.Fatal("non-version name accepted")
	}
}
