package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func int64p(v int64) *int64 { return &v }

// Reminder days (issue #10) is optional: nil (blank, standard rule) must round-trip as nil,
// a number as that number, and editing can set or clear it. Below 1 is refused.
func TestCustomerReminderDaysRoundTrip(t *testing.T) {
	conn, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}
	defer conn.Close()

	blank, err := AddCustomer(conn, Customer{Name: "Amber Traders", City: "Meerut"})
	if err != nil {
		t.Fatalf("AddCustomer blank: %v", err)
	}
	seven, err := AddCustomer(conn, Customer{Name: "Bharat Stores", City: "Agra", ReminderDays: int64p(7)})
	if err != nil {
		t.Fatalf("AddCustomer 7: %v", err)
	}

	byID := func() map[int64]Customer {
		t.Helper()
		cs, err := ListCustomers(conn)
		if err != nil {
			t.Fatalf("ListCustomers: %v", err)
		}
		m := map[int64]Customer{}
		for _, c := range cs {
			m[c.ID] = c
		}
		return m
	}
	got := byID()
	if got[blank.ID].ReminderDays != nil {
		t.Fatalf("blank reminder days should read back nil, got %v", *got[blank.ID].ReminderDays)
	}
	if d := got[seven.ID].ReminderDays; d == nil || *d != 7 {
		t.Fatalf("reminder days 7 should read back 7, got %v", d)
	}

	// Edit: set the blank one, clear the other.
	blank.ReminderDays = int64p(30)
	if _, err := UpdateCustomer(conn, blank); err != nil {
		t.Fatalf("UpdateCustomer set: %v", err)
	}
	seven.ReminderDays = nil
	if _, err := UpdateCustomer(conn, seven); err != nil {
		t.Fatalf("UpdateCustomer clear: %v", err)
	}
	got = byID()
	if d := got[blank.ID].ReminderDays; d == nil || *d != 30 {
		t.Fatalf("after edit want 30, got %v", d)
	}
	if got[seven.ID].ReminderDays != nil {
		t.Fatalf("cleared reminder days should be nil, got %v", *got[seven.ID].ReminderDays)
	}

	for _, bad := range []int64{0, -3} {
		if _, err := AddCustomer(conn, Customer{Name: "X", City: "Y", ReminderDays: int64p(bad)}); err == nil {
			t.Errorf("AddCustomer with reminder days %d should fail", bad)
		}
		seven.ReminderDays = int64p(bad)
		if _, err := UpdateCustomer(conn, seven); err == nil {
			t.Errorf("UpdateCustomer with reminder days %d should fail", bad)
		}
	}
}

// Migration 17 adds customers.reminder_days to a database that already has customers:
// existing rows keep every field and read back with blank (nil) Reminder days.
func TestMigration17KeepsExistingCustomers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	conn, err := OpenAt(path)
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}
	if _, err := AddCustomer(conn, Customer{Name: "Amber Traders", City: "Meerut", Mobile: "9000000001"}); err != nil {
		t.Fatalf("AddCustomer: %v", err)
	}
	// Roll the database back to how it was before migration 17.
	for _, stmt := range []string{
		`ALTER TABLE customers DROP COLUMN reminder_days`,
		`DELETE FROM schema_migrations WHERE id = 17`,
	} {
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	conn.Close()

	conn, err = OpenAt(path) // re-applies migration 17
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer conn.Close()
	var applied int
	if err := conn.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE id = 17`).Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("migration 17 not recorded: %d %v", applied, err)
	}
	cs, err := ListCustomers(conn)
	if err != nil {
		t.Fatalf("ListCustomers: %v", err)
	}
	if len(cs) != 1 || cs[0].Name != "Amber Traders" || cs[0].City != "Meerut" || cs[0].Mobile != "9000000001" {
		t.Fatalf("customer changed by migration: %+v", cs)
	}
	if cs[0].ReminderDays != nil {
		t.Fatalf("existing customer should get blank reminder days, got %v", *cs[0].ReminderDays)
	}
	var raw sql.NullInt64
	if err := conn.QueryRow(`SELECT reminder_days FROM customers`).Scan(&raw); err != nil || raw.Valid {
		t.Fatalf("reminder_days should be NULL: %+v %v", raw, err)
	}
}

// Notes (issue #12) is optional free text: blank round-trips as empty, text is saved trimmed,
// editing can set, change or clear it, and more than NotesMaxLen characters is refused
// (counted in characters, so 500 Hindi letters fit).
func TestCustomerNotesRoundTrip(t *testing.T) {
	conn, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}
	defer conn.Close()

	blank, err := AddCustomer(conn, Customer{Name: "Amber Traders", City: "Meerut"})
	if err != nil {
		t.Fatalf("AddCustomer blank: %v", err)
	}
	noted, err := AddCustomer(conn, Customer{Name: "Bharat Stores", City: "Agra", Notes: "  Pays on Monday\nCall first  "})
	if err != nil {
		t.Fatalf("AddCustomer noted: %v", err)
	}
	if noted.Notes != "Pays on Monday\nCall first" {
		t.Fatalf("AddCustomer should return trimmed notes, got %q", noted.Notes)
	}

	byID := func() map[int64]Customer {
		t.Helper()
		cs, err := ListCustomers(conn)
		if err != nil {
			t.Fatalf("ListCustomers: %v", err)
		}
		m := map[int64]Customer{}
		for _, c := range cs {
			m[c.ID] = c
		}
		return m
	}
	got := byID()
	if got[blank.ID].Notes != "" {
		t.Fatalf("blank notes should read back '', got %q", got[blank.ID].Notes)
	}
	if got[noted.ID].Notes != "Pays on Monday\nCall first" {
		t.Fatalf("notes should read back trimmed with the line break kept, got %q", got[noted.ID].Notes)
	}

	blank.Notes = "New shop opening"
	if _, err := UpdateCustomer(conn, blank); err != nil {
		t.Fatalf("UpdateCustomer set: %v", err)
	}
	noted.Notes = "   "
	if _, err := UpdateCustomer(conn, noted); err != nil {
		t.Fatalf("UpdateCustomer clear: %v", err)
	}
	got = byID()
	if got[blank.ID].Notes != "New shop opening" {
		t.Fatalf("after edit want notes set, got %q", got[blank.ID].Notes)
	}
	if got[noted.ID].Notes != "" {
		t.Fatalf("whitespace-only notes should clear to '', got %q", got[noted.ID].Notes)
	}

	// Exactly the cap is fine (in characters: Devanagari letters are 3 bytes each).
	full := strings.Repeat("न", NotesMaxLen)
	if _, err := AddCustomer(conn, Customer{Name: "Cap", City: "X", Notes: full}); err != nil {
		t.Fatalf("notes of exactly %d characters should save: %v", NotesMaxLen, err)
	}
	over := strings.Repeat("a", NotesMaxLen+1)
	if _, err := AddCustomer(conn, Customer{Name: "Over", City: "X", Notes: over}); err == nil {
		t.Error("AddCustomer with notes over the cap should fail")
	}
	blank.Notes = over
	if _, err := UpdateCustomer(conn, blank); err == nil {
		t.Error("UpdateCustomer with notes over the cap should fail")
	}
	if got := byID()[blank.ID].Notes; got != "New shop opening" {
		t.Errorf("a refused update must not change notes, got %q", got)
	}
}

// Migration 18 adds customers.notes to a database that already has customers: existing
// rows keep every field and read back with empty notes.
func TestMigration18KeepsExistingCustomers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	conn, err := OpenAt(path)
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}
	if _, err := AddCustomer(conn, Customer{Name: "Amber Traders", City: "Meerut", Mobile: "9000000001", ReminderDays: int64p(9)}); err != nil {
		t.Fatalf("AddCustomer: %v", err)
	}
	// Roll the database back to how it was before migration 18.
	for _, stmt := range []string{
		`ALTER TABLE customers DROP COLUMN notes`,
		`DELETE FROM schema_migrations WHERE id = 18`,
	} {
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	conn.Close()

	conn, err = OpenAt(path) // re-applies migration 18
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer conn.Close()
	var applied int
	if err := conn.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE id = 18`).Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("migration 18 not recorded: %d %v", applied, err)
	}
	cs, err := ListCustomers(conn)
	if err != nil {
		t.Fatalf("ListCustomers: %v", err)
	}
	if len(cs) != 1 || cs[0].Name != "Amber Traders" || cs[0].City != "Meerut" || cs[0].Mobile != "9000000001" ||
		cs[0].ReminderDays == nil || *cs[0].ReminderDays != 9 {
		t.Fatalf("customer changed by migration: %+v", cs)
	}
	if cs[0].Notes != "" {
		t.Fatalf("existing customer should get empty notes, got %q", cs[0].Notes)
	}
}
