package seed_test

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopal-v2/internal/db"
	"gopal-v2/internal/dbtest"
	"gopal-v2/internal/seed"
)

// The seed is read back through the app's own list functions: if a future schema or
// code change makes it unreadable, this fails before CI's demo does.
func TestSeedReadsBackThroughTheApp(t *testing.T) {
	conn, data := dbtest.Seeded(t)

	cs, err := db.ListCompanies(conn)
	if err != nil || len(cs) != 5 {
		t.Fatalf("companies: %d %v", len(cs), err)
	}
	its, err := db.ListItems(conn)
	if err != nil || len(its) != 13 {
		t.Fatalf("items: %d %v", len(its), err)
	}
	for _, it := range its {
		if it.StockDelivered < 0 || it.StockInclUndelivered < 0 {
			t.Errorf("%s has negative stock (%v / %v): the demo would look broken", it.Name, it.StockDelivered, it.StockInclUndelivered)
		}
	}
	custs, err := db.ListCustomers(conn)
	if err != nil || len(custs) != 5 {
		t.Fatalf("customers: %d %v", len(custs), err)
	}
	bills, err := db.ListPurchaseBills(conn)
	if err != nil || len(bills) != len(data.Bills) || len(bills) != 8 {
		t.Fatalf("bills: %d %v", len(bills), err)
	}
	orders, err := db.ListSalesOrders(conn)
	if err != nil || len(orders) != 10 {
		t.Fatalf("orders: %d %v", len(orders), err)
	}
	delivered := 0
	for _, o := range orders {
		if o.Delivered {
			delivered++
			if o.DeliveryNo == 0 {
				t.Errorf("order %d delivered without a delivery number", o.ID)
			}
		}
	}
	if delivered != len(data.Delivered) || len(data.Pending) != 3 {
		t.Fatalf("delivered %d (want %d), pending %d", delivered, len(data.Delivered), len(data.Pending))
	}

	// Markup: the company's applies unless the item overrides it (0 = explicitly none).
	var chana *db.Item
	for i := range its {
		if its[i].ID == data.Items["Roasted Chana 500g"] {
			chana = &its[i]
		}
	}
	if chana == nil || chana.MarkupPercent == nil || *chana.MarkupPercent != 0 || chana.CompanyMarkupPercent == nil || *chana.CompanyMarkupPercent != 5 {
		t.Fatalf("Roasted Chana must override its company's 5%% markup with an explicit 0: %+v", chana)
	}
}

func TestLapsedCustomerAndDates(t *testing.T) {
	conn, data := dbtest.Seeded(t)
	orders, _ := db.ListSalesOrders(conn)
	last := map[string]string{}
	for _, o := range orders {
		d, err := time.Parse(seed.DateLayout, o.Date)
		if err != nil {
			t.Fatalf("order date %q isn't in the app's format: %v", o.Date, err)
		}
		if d.After(data.Today) {
			t.Fatalf("order dated in the future: %s", o.Date)
		}
		if prev, ok := last[o.CustomerName]; !ok || prev < d.Format("2006-01-02") {
			last[o.CustomerName] = d.Format("2006-01-02")
		}
	}
	want := data.Today.AddDate(0, 0, -seed.LapsedDays).Format("2006-01-02")
	if last[seed.LapsedCustomer] != want {
		t.Fatalf("%s last ordered %s, want %s", seed.LapsedCustomer, last[seed.LapsedCustomer], want)
	}
	for name, d := range last {
		if name != seed.LapsedCustomer && d < data.Today.AddDate(0, 0, -30).Format("2006-01-02") {
			t.Errorf("%s also looks lapsed (%s): only %s should", name, d, seed.LapsedCustomer)
		}
	}
	if dbtest.Date(0) != "15-Oct-26" {
		t.Fatalf("dbtest.Date(0) = %s", dbtest.Date(0))
	}
}

// The demo for issue #10 relies on these Reminder days: Chaudhary (last order 12 days
// ago, 10 days) is due on the Dashboard card, Dixit (2 days ago, 7 days) isn't, and the
// others are blank (standard rule).
func TestSeedReminderDays(t *testing.T) {
	conn, _ := dbtest.Seeded(t)
	custs, err := db.ListCustomers(conn)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"Chaudhary Provisions": 10, "Dixit Super Mart": 7}
	for _, c := range custs {
		w, ok := want[c.Name]
		switch {
		case ok && (c.ReminderDays == nil || *c.ReminderDays != w):
			t.Errorf("%s: reminder days %v, want %d", c.Name, c.ReminderDays, w)
		case !ok && c.ReminderDays != nil:
			t.Errorf("%s: reminder days %d, want blank", c.Name, *c.ReminderDays)
		}
	}
}

// The demo for issue #12 relies on Agarwal General Store having Notes and the others none.
func TestSeedCustomerNotes(t *testing.T) {
	conn, _ := dbtest.Seeded(t)
	custs, err := db.ListCustomers(conn)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range custs {
		want := ""
		if c.Name == "Agarwal General Store" {
			want = seed.AgarwalNotes
		}
		if c.Notes != want {
			t.Errorf("%s: notes %q, want %q", c.Name, c.Notes, want)
		}
	}
}

func TestSeedIsDeterministic(t *testing.T) {
	a, _ := dbtest.Seeded(t)
	b, _ := dbtest.Seeded(t)
	ba, _ := db.ListPurchaseBills(a)
	bb, _ := db.ListPurchaseBills(b)
	oa, _ := db.ListSalesOrders(a)
	ob, _ := db.ListSalesOrders(b)
	if !reflect.DeepEqual(ba, bb) || !reflect.DeepEqual(oa, ob) {
		t.Fatal("two seeds of the same day differ")
	}
}

func TestSeedRefusesNonEmptyDatabase(t *testing.T) {
	conn, _ := dbtest.Seeded(t)
	if _, err := seed.Populate(conn, dbtest.Today); err == nil || !strings.Contains(err.Error(), "refusing to seed") {
		t.Fatalf("seeding twice: %v", err)
	}
}

func TestSeedDataLooksFake(t *testing.T) {
	conn, _ := dbtest.Seeded(t)
	custs, _ := db.ListCustomers(conn)
	for _, c := range custs {
		if c.GSTIN != "" && !strings.HasPrefix(c.GSTIN, "00TEST") {
			t.Errorf("%s: GSTIN %q must be an obviously fake 00TEST… value (public repo)", c.Name, c.GSTIN)
		}
		if !strings.HasPrefix(c.Mobile, "900000000") {
			t.Errorf("%s: mobile %q must be a fake 900000000x number", c.Name, c.Mobile)
		}
	}
}

// Sale rates are per piece and must sit above the item's purchase cost per piece, or
// the demo shows absurd order values (rates entered per carton) or selling at a loss.
func TestSaleRatesArePerPieceAboveCost(t *testing.T) {
	conn, _ := dbtest.Seeded(t)
	bills, _ := db.ListPurchaseBills(conn)
	cost := map[int64]float64{} // item → highest purchase cost per piece incl. GST
	for _, b := range bills {
		for _, l := range b.Items {
			per := l.TaxValue * (1 + l.GSTPercent/100) / (l.TaxQty + l.DQty) / l.ItemPackSize
			if per > cost[l.ItemID] {
				cost[l.ItemID] = per
			}
		}
	}
	orders, _ := db.ListSalesOrders(conn)
	for _, o := range orders {
		for _, l := range o.Items {
			c, ok := cost[l.ItemID]
			if !ok {
				t.Errorf("%s sold but never bought", l.ItemName)
				continue
			}
			if l.Rate <= c || l.Rate > 1.5*c {
				t.Errorf("%s: rate %.2f vs cost %.2f per piece: want a sane margin above cost", l.ItemName, l.Rate, c)
			}
		}
	}
}

// A dump loaded into a fresh file and dumped again must be byte-identical: snapshots
// then recreate exactly the database they were taken from.
func TestDumpRoundTrips(t *testing.T) {
	conn, _ := dbtest.Seeded(t)
	var first bytes.Buffer
	if err := seed.Dump(conn, &first); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "copy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(first.String()); err != nil {
		t.Fatalf("load dump: %v", err)
	}
	var second bytes.Buffer
	if err := seed.Dump(raw, &second); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() {
		t.Fatal("dump → load → dump changed the data")
	}
	for _, want := range []string{"CREATE TABLE companies", "INSERT INTO \"schema_migrations\"", "'Bansal Kirana Store'"} {
		if !strings.Contains(first.String(), want) {
			t.Errorf("dump lacks %q", want)
		}
	}
}
