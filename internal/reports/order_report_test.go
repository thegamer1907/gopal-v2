package reports

import (
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"
)

// The Sales Report workbook (the Order Report's UI name) must carry a Company column between
// the new column sequence. (It used to end with a Totals row; issue #10 removed it, see
// TestWriteOrderReportHasNoTotalsRow.)
func TestWriteOrderReportHasCompanyColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sales.xlsx")
	rows := []OrderReportRow{
		{Date: "05-Nov-26", CustomerName: "Amber", CustomerCity: "Meerut", CompanyName: "Prayagh", ItemName: "Eclair", PackSize: 32, GSTPercent: 5, HSN: 170490, Qty: 4, Rate: 10, FinalAmount: 400},
		{Date: "06-Nov-26", CustomerName: "Sample", CustomerCity: "Delhi", CompanyName: "Acme", ItemName: "Widget", PackSize: 10, GSTPercent: 18, HSN: 3402, Qty: 6, Rate: 12, FinalAmount: 720, Delivered: true, DeliveryNo: 7},
	}
	if err := WriteOrderReport(path, rows); err != nil {
		t.Fatalf("WriteOrderReport: %v", err)
	}

	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()

	if got := f.GetSheetList(); len(got) != 1 || got[0] != "Sales Report" {
		t.Fatalf("sheets = %v, want [Sales Report]", got)
	}

	cell := func(ref string) string {
		v, err := f.GetCellValue("Sales Report", ref)
		if err != nil {
			t.Fatalf("GetCellValue %s: %v", ref, err)
		}
		return v
	}
	wantHeaders := []string{"Delivery #", "Date", "Customer", "City", "Qty", "Item", "Pack Size", "Rate", "Final Amount", "Company", "GST %", "HSN", "Delivered?"}
	for i, h := range wantHeaders {
		ref, _ := excelize.CoordinatesToCellName(i+1, 1)
		if got := cell(ref); got != h {
			t.Errorf("header %s = %q, want %q", ref, got, h)
		}
	}
	if got := cell("J2"); got != "Prayagh" {
		t.Errorf("J2 company = %q, want Prayagh", got)
	}
	if got := cell("J3"); got != "Acme" {
		t.Errorf("J3 company = %q, want Acme", got)
	}
	if got := cell("F2"); got != "Eclair" {
		t.Errorf("F2 item = %q, want Eclair", got)
	}

}

// Issue #10: the Sales Report download ends at the last order line, with no Totals row
// (no label, no Qty / Final Amount sums) after it, for both a filled and an empty report.
func TestWriteOrderReportHasNoTotalsRow(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []OrderReportRow
	}{
		{"two rows", []OrderReportRow{
			{Date: "05-Nov-26", CustomerName: "Amber", CustomerCity: "Meerut", CompanyName: "Prayagh", ItemName: "Eclair", PackSize: 32, GSTPercent: 5, HSN: 170490, Qty: 4, Rate: 10, FinalAmount: 400},
			{Date: "06-Nov-26", CustomerName: "Sample", CustomerCity: "Delhi", CompanyName: "Acme", ItemName: "Widget", PackSize: 10, GSTPercent: 18, HSN: 3402, Qty: 6, Rate: 12, FinalAmount: 720},
		}},
		{"no rows", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sales.xlsx")
			if err := WriteOrderReport(path, tc.rows); err != nil {
				t.Fatalf("WriteOrderReport: %v", err)
			}
			f, err := excelize.OpenFile(path)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer f.Close()

			sheetRows, err := f.GetRows("Sales Report")
			if err != nil {
				t.Fatalf("GetRows: %v", err)
			}
			if want := len(tc.rows) + 1; len(sheetRows) != want {
				t.Fatalf("sheet has %d rows, want %d (header + one per line, no Totals): %v", len(sheetRows), want, sheetRows)
			}
			for i, r := range sheetRows {
				for _, v := range r {
					if v == "Totals" || v == "Total" {
						t.Errorf("row %d contains %q", i+1, v)
					}
				}
			}
		})
	}
}
