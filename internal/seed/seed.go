// Package seed fills an empty database with a small, fixed, obviously fake business:
// companies (with and without markup), items, a few months of purchase bills and
// sales orders (delivered and pending), and one customer who has stopped ordering.
//
// It writes only through the app's own internal/db functions, so the data passes the
// same code paths as data typed into the app, and it can never drift from the schema.
// Dates are relative to the `today` passed in: tests pass a fixed date (results never
// change), the CI demo passes the real date (so "73 days ago" reads right).
//
// Used by internal/dbtest (tests) and cmd/seed (CI demo database). Every name, GSTIN
// and phone number is made up: this repository is public.
package seed

import (
	"database/sql"
	"fmt"
	"time"

	"gopal-v2/internal/db"
)

// DateLayout is the app's stored date format (dd-mmm-yy, e.g. 01-Oct-26).
const DateLayout = "02-Jan-06"

// Data holds the IDs of what was created, by name, so tests can refer to rows.
type Data struct {
	Today     time.Time
	Companies map[string]int64 // by company name
	Items     map[string]int64 // by item name
	Customers map[string]int64 // by customer name
	Bills     []int64          // purchase bill IDs, oldest first
	Orders    []int64          // sales order IDs, oldest first
	Delivered []int64          // the orders marked delivered
	Pending   []int64          // the orders not yet delivered
}

// LapsedCustomer is the customer whose last order is LapsedDays before today (the
// Dashboard's "haven't ordered lately" card).
const (
	LapsedCustomer = "Bansal Kirana Store"
	LapsedDays     = 70
)

// AgarwalNotes is Agarwal General Store's Notes; every other seed customer has none.
const AgarwalNotes = "Test note: prefers delivery before 11 am, pays by cheque every Monday. Ask for the godown key at the back gate."

func pct(v float64) *float64 { return &v }

func days(v int64) *int64 { return &v }

type itemDef struct {
	company, name string
	pack, gst     float64
	hsn           int64
	markup        *float64 // item override; nil = inherit the company's
}

var (
	companies = []struct {
		name   string
		markup *float64
	}{
		{"Sharma Traders", pct(5)},
		{"Gupta Foods Pvt Ltd", nil},
		{"Mehta Snacks", pct(3)},
		{"Verma Confectionery", nil},
		{"Kapoor Agencies", pct(4)},
	}
	items = []itemDef{
		{"Sharma Traders", "Masala Peanuts 200g", 40, 12, 2008, nil},
		{"Sharma Traders", "Roasted Chana 500g", 20, 5, 2008, pct(0)}, // explicit 0: no markup despite the company's 5%
		{"Sharma Traders", "Salted Cashew 100g", 50, 12, 2008, nil},
		{"Gupta Foods Pvt Ltd", "Glucose Biscuit 75g", 120, 18, 1905, nil},
		{"Gupta Foods Pvt Ltd", "Cream Biscuit 150g", 60, 18, 1905, pct(8)},
		{"Gupta Foods Pvt Ltd", "Rusk 300g", 24, 5, 1905, nil},
		{"Mehta Snacks", "Aloo Bhujia 400g", 30, 12, 2106, nil},
		{"Mehta Snacks", "Moong Dal 200g", 48, 12, 2106, nil},
		{"Mehta Snacks", "Khatta Meetha 1kg", 12, 12, 2106, nil},
		{"Verma Confectionery", "Orange Candy Jar", 6, 18, 1704, nil},
		{"Verma Confectionery", "Mango Toffee Pouch", 36, 18, 1704, nil},
		{"Kapoor Agencies", "Instant Noodles 70g", 96, 12, 1902, nil},
		{"Kapoor Agencies", "Tomato Ketchup 1kg", 12, 12, 2103, nil},
	}
	customers = []db.Customer{
		{Name: "Agarwal General Store", NickName: "Agarwal Ji", Address1: "12 Sadar Bazaar", City: "Meerut", State: "Uttar Pradesh", Pincode: "250001", GSTIN: "00TEST0000A1Z1", Mobile: "9000000001",
			// Notes (issue #12): long enough to show the Customers table truncating it to one line.
			Notes: AgarwalNotes},
		{Name: "Bansal Kirana Store", NickName: "Bansal", Address1: "4 Station Road", City: "Agra", State: "Uttar Pradesh", Pincode: "282001", GSTIN: "00TEST0000A1Z2", Mobile: "9000000002"},
		// Reminder days (Dashboard card): Chaudhary's last order is 12 days old, past their 10, so
		// they're listed; Dixit's is 2 days old, inside their 7, so they're not. The rest are blank.
		{Name: "Chaudhary Provisions", NickName: "", Address1: "88 Civil Lines", City: "Lucknow", State: "Uttar Pradesh", Pincode: "226001", GSTIN: "00TEST0000A1Z3", Mobile: "9000000003", ReminderDays: days(10)},
		{Name: "Dixit Super Mart", NickName: "Dixit", Address1: "2 Mall Road", City: "Kanpur", State: "Uttar Pradesh", Pincode: "208001", GSTIN: "", Mobile: "9000000004", ReminderDays: days(7)},
		{Name: "Saini Stores", NickName: "Saini Ji", Address1: "31 Begum Bridge", City: "Meerut", State: "Uttar Pradesh", Pincode: "250002", GSTIN: "00TEST0000A1Z5", Mobile: "9000000005"},
	}
)

// line is one purchase-bill line: item, taxable qty/value, free (D) qty/value.
type line struct {
	item                   string
	taxQty, taxValue       float64
	dQty, dValue, discount float64
}

type billDef struct {
	company, number string
	daysAgo         int
	lines           []line
}

type orderLine struct {
	item      string
	rate, qty float64
}

type orderDef struct {
	customer  string
	daysAgo   int
	delivered bool
	lines     []orderLine
}

var bills = []billDef{
	{"Sharma Traders", "ST/26-27/101", 95, []line{{"Masala Peanuts 200g", 50, 12000, 2, 0, 0}, {"Roasted Chana 500g", 30, 9000, 0, 0, 0}}},
	{"Gupta Foods Pvt Ltd", "GF-2026-0411", 90, []line{{"Glucose Biscuit 75g", 40, 24000, 0, 0, 0}, {"Rusk 300g", 25, 6000, 1, 240, 0}}},
	{"Mehta Snacks", "MS/0789", 80, []line{{"Aloo Bhujia 400g", 40, 26400, 0, 0, 0}, {"Moong Dal 200g", 20, 9600, 0, 0, 0}}},
	{"Verma Confectionery", "VC-1120", 75, []line{{"Orange Candy Jar", 60, 10800, 0, 0, 0}, {"Mango Toffee Pouch", 30, 10800, 0, 0, 0}}},
	{"Kapoor Agencies", "KA/26-27/55", 60, []line{{"Instant Noodles 70g", 50, 33600, 2, 0, 0}, {"Tomato Ketchup 1kg", 40, 48000, 0, 0, 0}}},
	{"Sharma Traders", "ST/26-27/140", 45, []line{{"Salted Cashew 100g", 25, 15000, 0, 0, 0}, {"Masala Peanuts 200g", 40, 9600, 0, 0, 0}}},
	{"Gupta Foods Pvt Ltd", "GF-2026-0502", 30, []line{{"Cream Biscuit 150g", 50, 21000, 0, 0, 0}, {"Glucose Biscuit 75g", 30, 18000, 0, 0, 0}}},
	{"Mehta Snacks", "MS/0851", 14, []line{{"Khatta Meetha 1kg", 20, 4800, 0, 0, 0}, {"Aloo Bhujia 400g", 25, 16500, 1, 0, 0}}},
}

// Sale rates are per piece (the app multiplies rate × qty × pack size), a little above
// each item's purchase cost per piece (bill value ÷ qty ÷ pack size, plus GST).
var orders = []orderDef{
	{"Agarwal General Store", 85, true, []orderLine{{"Masala Peanuts 200g", 7.5, 10}, {"Glucose Biscuit 75g", 6.5, 8}}},
	{LapsedCustomer, LapsedDays, true, []orderLine{{"Aloo Bhujia 400g", 27, 6}, {"Orange Candy Jar", 40, 12}}},
	{"Chaudhary Provisions", 55, true, []orderLine{{"Instant Noodles 70g", 9, 10}, {"Rusk 300g", 12, 6}}},
	{"Saini Stores", 40, true, []orderLine{{"Roasted Chana 500g", 18, 8}, {"Moong Dal 200g", 12.5, 5}}},
	{"Dixit Super Mart", 28, true, []orderLine{{"Cream Biscuit 150g", 9.5, 10}, {"Tomato Ketchup 1kg", 125, 12}}},
	{"Agarwal General Store", 20, true, []orderLine{{"Salted Cashew 100g", 15, 5}, {"Mango Toffee Pouch", 13.5, 6}}},
	{"Chaudhary Provisions", 12, true, []orderLine{{"Glucose Biscuit 75g", 6.5, 10}, {"Aloo Bhujia 400g", 27, 4}}},
	{"Saini Stores", 5, false, []orderLine{{"Khatta Meetha 1kg", 25, 5}, {"Masala Peanuts 200g", 7.5, 6}}},
	{"Dixit Super Mart", 2, false, []orderLine{{"Instant Noodles 70g", 9, 6}}},
	{"Agarwal General Store", 0, false, []orderLine{{"Cream Biscuit 150g", 9.5, 4}, {"Rusk 300g", 12, 4}}},
}

// Populate fills an empty database. It refuses a database that already has companies,
// so it can never be pointed at real data by mistake.
func Populate(conn *sql.DB, today time.Time) (Data, error) {
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM companies`).Scan(&n); err != nil {
		return Data{}, fmt.Errorf("check database is empty: %w", err)
	}
	if n > 0 {
		return Data{}, fmt.Errorf("refusing to seed: database already has %d companies", n)
	}
	day := func(ago int) string { return today.AddDate(0, 0, -ago).Format(DateLayout) }
	d := Data{Today: today, Companies: map[string]int64{}, Items: map[string]int64{}, Customers: map[string]int64{}}

	for _, c := range companies {
		got, err := db.AddCompany(conn, c.name, c.markup)
		if err != nil {
			return d, fmt.Errorf("company %s: %w", c.name, err)
		}
		d.Companies[c.name] = got.ID
	}
	for _, it := range items {
		got, err := db.AddItem(conn, d.Companies[it.company], it.name, it.pack, it.gst, it.hsn, "", it.markup)
		if err != nil {
			return d, fmt.Errorf("item %s: %w", it.name, err)
		}
		d.Items[it.name] = got.ID
	}
	for _, c := range customers {
		got, err := db.AddCustomer(conn, c)
		if err != nil {
			return d, fmt.Errorf("customer %s: %w", c.Name, err)
		}
		d.Customers[c.Name] = got.ID
	}
	for _, b := range bills {
		bill := db.PurchaseBill{CompanyID: d.Companies[b.company], BillNumber: b.number, Date: day(b.daysAgo)}
		for _, l := range b.lines {
			bill.Items = append(bill.Items, db.PurchaseBillItem{ItemID: d.Items[l.item], TaxQty: l.taxQty, TaxValue: l.taxValue,
				DQty: l.dQty, DValue: l.dValue, Discount: l.discount})
		}
		got, err := db.AddPurchaseBill(conn, bill)
		if err != nil {
			return d, fmt.Errorf("bill %s: %w", b.number, err)
		}
		d.Bills = append(d.Bills, got.ID)
	}
	for i, o := range orders {
		order := db.SalesOrder{CustomerID: d.Customers[o.customer], Date: day(o.daysAgo)}
		for _, l := range o.lines {
			order.Items = append(order.Items, db.SalesOrderItem{ItemID: d.Items[l.item], Rate: l.rate, Qty: l.qty})
		}
		got, err := db.AddSalesOrder(conn, order)
		if err != nil {
			return d, fmt.Errorf("order %d: %w", i+1, err)
		}
		d.Orders = append(d.Orders, got.ID)
		if o.delivered {
			if _, err := db.MarkSalesOrderDelivered(conn, got.ID); err != nil {
				return d, fmt.Errorf("deliver order %d: %w", i+1, err)
			}
			// Delivering stamps the real today on the order (DECISIONS 2026-10-12); put it
			// back on its seed day the way a user would, by editing the delivered order.
			order.ID = got.ID
			if _, err := db.UpdateDeliveredSalesOrder(conn, order); err != nil {
				return d, fmt.Errorf("date delivered order %d: %w", i+1, err)
			}
			d.Delivered = append(d.Delivered, got.ID)
		} else {
			d.Pending = append(d.Pending, got.ID)
		}
	}
	return d, nil
}
