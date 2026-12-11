package db

import (
	"database/sql"
	"path/filepath"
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

// customerColumns lists the customers table's columns in table order.
func customerColumns(t *testing.T, conn *sql.DB) []string {
	t.Helper()
	rows, err := conn.Query(`SELECT name FROM pragma_table_info('customers') ORDER BY cid`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	return cols
}

// wantCustomerColumns is the customers table after migration 19 (issue #14): no notes.
var wantCustomerColumns = []string{"id", "name", "nick_name", "address1", "address2", "city", "state", "pincode", "gstin", "mobile", "reminder_days"}

func checkCustomerColumns(t *testing.T, conn *sql.DB) {
	t.Helper()
	got := customerColumns(t, conn)
	if len(got) != len(wantCustomerColumns) {
		t.Fatalf("customers columns = %v, want %v", got, wantCustomerColumns)
	}
	for i := range got {
		if got[i] != wantCustomerColumns[i] {
			t.Fatalf("customers columns = %v, want %v", got, wantCustomerColumns)
		}
	}
}

// Issue #14: migration 18 (add notes, shipped in v0.15.6) stays in the list because v0.15.6
// installs recorded it, and migration 19 drops the column again.
func TestMigrations18And19StayInTheList(t *testing.T) {
	ids := map[int]string{}
	for _, m := range migrations {
		ids[m.id] = m.sql
	}
	if ids[18] != `ALTER TABLE customers ADD COLUMN notes TEXT NOT NULL DEFAULT '';` {
		t.Errorf("migration 18 must stay unchanged, got %q", ids[18])
	}
	if ids[19] != `ALTER TABLE customers DROP COLUMN notes;` {
		t.Errorf("migration 19 should drop customers.notes, got %q", ids[19])
	}
}

// A fresh database runs 18 then 19 and ends up without customers.notes; customers still
// add, edit and list.
func TestMigration19FreshDatabaseHasNoNotes(t *testing.T) {
	conn, err := OpenAt(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}
	defer conn.Close()
	var applied int
	if err := conn.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE id IN (18, 19)`).Scan(&applied); err != nil || applied != 2 {
		t.Fatalf("migrations 18 and 19 not both recorded: %d %v", applied, err)
	}
	checkCustomerColumns(t, conn)

	c, err := AddCustomer(conn, Customer{Name: "Amber Traders", City: "Meerut", Mobile: "9000000001"})
	if err != nil {
		t.Fatalf("AddCustomer: %v", err)
	}
	c.City = "Agra"
	if _, err := UpdateCustomer(conn, c); err != nil {
		t.Fatalf("UpdateCustomer: %v", err)
	}
	cs, err := ListCustomers(conn)
	if err != nil || len(cs) != 1 || cs[0].City != "Agra" {
		t.Fatalf("ListCustomers = %+v, %v", cs, err)
	}
}

// A database exactly as v0.15.6 left it (with customers.notes, one customer having notes)
// upgrades to one without the column; every customer keeps every other field.
func TestMigration19UpgradesV0156(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v0.15.6.db")
	loadSnapshot(t, filepath.Join("testdata", "upgrade", "v0.15.6.sql"), path)

	type row struct {
		name, nick, a1, a2, city, state, pin, gstin, mobile string
		reminder                                            sql.NullInt64
	}
	read := func(conn *sql.DB) map[int64]row {
		t.Helper()
		rs, err := conn.Query(`SELECT id, name, nick_name, address1, address2, city, state, pincode, gstin, mobile, reminder_days FROM customers`)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		out := map[int64]row{}
		for rs.Next() {
			var id int64
			var r row
			if err := rs.Scan(&id, &r.name, &r.nick, &r.a1, &r.a2, &r.city, &r.state, &r.pin, &r.gstin, &r.mobile, &r.reminder); err != nil {
				t.Fatal(err)
			}
			out[id] = r
		}
		return out
	}

	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	cols := customerColumns(t, raw)
	if cols[len(cols)-1] != "notes" {
		t.Fatalf("the v0.15.6 snapshot should have customers.notes, got %v", cols)
	}
	before := read(raw)
	var noted int
	if err := raw.QueryRow(`SELECT COUNT(1) FROM customers WHERE notes <> ''`).Scan(&noted); err != nil || noted == 0 {
		t.Fatalf("the snapshot should have a customer with notes: %d %v", noted, err)
	}
	raw.Close()

	conn, err := OpenAt(path) // applies migration 19
	if err != nil {
		t.Fatalf("upgrading v0.15.6: %v", err)
	}
	defer conn.Close()
	checkCustomerColumns(t, conn)
	after := read(conn)
	if len(before) == 0 || len(after) != len(before) {
		t.Fatalf("customers: %d before, %d after", len(before), len(after))
	}
	for id, b := range before {
		if after[id] != b {
			t.Errorf("customer %d changed: %+v → %+v", id, b, after[id])
		}
	}
}
