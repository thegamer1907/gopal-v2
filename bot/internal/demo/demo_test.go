package demo

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	return b.Bytes()
}

func TestUnzip(t *testing.T) {
	z := zipOf(t, map[string]string{
		"manifest.json": `{"source":"claude+files","notes":["added /items"],"shots":[
			{"route":"/purchase-bills","title":"View/Edit Bills","source":"claude","before":"before/01.png","after":"after/01.png"},
			{"route":"/items","title":"Items","source":"files","before":null,"after":"after/02.png"},
			{"route":"/x","title":"X","source":"files","before":"before/03.png","after":"after/03.png"}]}`,
		"before/01.png": "B1", "after/01.png": "A1", "after/02.png": "A2", "after/03.png": "A3",
	})
	d, err := Unzip(z)
	if err != nil {
		t.Fatal(err)
	}
	if d.Source != "claude+files" || len(d.Shots) != 3 {
		t.Fatalf("%+v", d)
	}
	if string(d.Shots[0].Before) != "B1" || string(d.Shots[0].After) != "A1" || d.Shots[1].Before != nil {
		t.Fatalf("shots %+v", d.Shots)
	}
	if len(d.Notes) != 2 || !strings.Contains(d.Notes[1], "before shot missing for /x") {
		t.Fatalf("notes %v", d.Notes)
	}
	if _, err := Unzip([]byte("not a zip")); err == nil {
		t.Fatal("garbage accepted")
	}
	if _, err := Unzip(zipOf(t, map[string]string{"manifest.json": `{"shots":[{"route":"/","after":"after/x.png"}]}`})); err == nil {
		t.Fatal("missing after shot accepted")
	}
	if _, err := Unzip(zipOf(t, map[string]string{"manifest.json": `{"shots":[]}`})); err == nil {
		t.Fatal("empty demo accepted")
	}
}

func TestForClientAndHarshit(t *testing.T) {
	body := `Closes #4

## For the client
<!-- for-client:start -->
**View/Edit Bills** me ab Bill number sabse pehle dikhega.
Search aur date filter pehle jaise kaam karte hain.

**View/Edit Bills** में अब Bill number सबसे पहले दिखेगा।
Search और date filter पहले जैसे काम करते हैं।
<!-- for-client:end -->

## For Harshit
<!-- for-harshit:start -->
- SavedBills.tsx: columns from billListColumns
<!-- for-harshit:end -->`
	s := ForClient(body)
	if s.Roman != "View/Edit Bills me ab Bill number sabse pehle dikhega.\nSearch aur date filter pehle jaise kaam karte hain." {
		t.Fatalf("roman %q", s.Roman)
	}
	if s.Devanagari != "View/Edit Bills में अब Bill number सबसे पहले दिखेगा। Search और date filter पहले जैसे काम करते हैं।" {
		t.Fatalf("devanagari %q", s.Devanagari)
	}
	if ForHarshit(body) != "- SavedBills.tsx: columns from billListColumns" {
		t.Fatalf("harshit %q", ForHarshit(body))
	}
	if (ForClient("no markers") != ClientSummary{}) || ForHarshit("") != "" {
		t.Fatal("missing sections must be empty")
	}
}
