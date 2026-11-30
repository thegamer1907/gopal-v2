package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	_ "image/jpeg" // for DecodeConfig on the re-encoded output
	"image/png"
	"os/exec"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestClassify(t *testing.T) {
	cases := []struct{ mime, name, kind, label string }{
		{"image/jpeg", "a.jpg", Image, "image"},
		{"", "IMG_1.HEIC", Image, "image"},
		{"application/pdf", "bill.pdf", PDF, "PDF"},
		{"application/octet-stream", "Stock.XLSX", Sheet, "Excel file"},
		{"text/csv", "x.csv", Text, "text file"},
		{"application/vnd.ms-excel", "old.xls", "", "old-format Excel file (.xls)"},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "a.docx", "", "Word file"},
		{"video/mp4", "v.mp4", "", "video"},
		{"application/x-foo", "thing.abc", "", "abc file"},
	}
	for _, c := range cases {
		k, l := Classify(c.mime, c.name)
		if k != c.kind || l != c.label {
			t.Errorf("Classify(%q,%q) = %q,%q; want %q,%q", c.mime, c.name, k, l, c.kind, c.label)
		}
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		img.Set(x, x%h, color.RGBA{200, 10, 10, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImagePassThrough(t *testing.T) {
	data := pngBytes(t, 40, 30)
	p, err := Preparer{}.Prepare(context.Background(), Image, data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Mime != "image/png" || p.Ext != ".png" || !bytes.Equal(p.Data, data) {
		t.Fatalf("got %+v", p.Mime)
	}
}

func TestImageUndecodable(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	_, err := Preparer{}.Prepare(context.Background(), Image, []byte("definitely not an image"))
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestImageReencodeBMP(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	// A BMP isn't accepted by Claude, so it must come out as a JPEG.
	bmp := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=red:s=2000x1000",
		"-frames:v", "1", "-f", "image2", "-c:v", "bmp", "pipe:1")
	data, err := bmp.Output()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Preparer{}.Prepare(context.Background(), Image, data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Mime != "image/jpeg" || SniffImage(p.Data) != "image/jpeg" {
		t.Fatalf("got %s", p.Mime)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(p.Data))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != MaxImageEdge || cfg.Height != MaxImageEdge/2 {
		t.Fatalf("resized to %dx%d", cfg.Width, cfg.Height)
	}
}

func TestPDF(t *testing.T) {
	pdf := []byte("%PDF-1.4\n1 0 obj << /Type /Pages /Count 2 >>\n2 0 obj << /Type /Page >>\n3 0 obj <</Type/Page/Parent 1 0 R>>\n")
	p, err := Preparer{}.Prepare(context.Background(), PDF, pdf)
	if err != nil || p.Pages != 2 || p.Mime != "application/pdf" {
		t.Fatalf("got %+v %v", p.Pages, err)
	}
	long := []byte("%PDF-1.4\n" + strings.Repeat("<< /Type /Page >>\n", MaxPDFPages+1))
	if _, err := (Preparer{}).Prepare(context.Background(), PDF, long); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("long PDF: %v", err)
	}
	if _, err := (Preparer{}).Prepare(context.Background(), PDF, []byte("hello")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("not a PDF: %v", err)
	}
}

func TestSheet(t *testing.T) {
	f := excelize.NewFile()
	f.SetCellValue("Sheet1", "A1", "Item")
	f.SetCellValue("Sheet1", "B1", "Qty")
	f.SetCellValue("Sheet1", "A2", "Rice, basmati")
	f.SetCellValue("Sheet1", "B2", 12)
	f.NewSheet("Rates")
	f.SetCellValue("Rates", "A1", `5" pipe`)
	var b bytes.Buffer
	if err := f.Write(&b); err != nil {
		t.Fatal(err)
	}
	p, err := Preparer{}.Prepare(context.Background(), Sheet, b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	got := string(p.Data)
	for _, want := range []string{`## Sheet "Sheet1" (2 rows)`, "Item,Qty", `"Rice, basmati",12`, `## Sheet "Rates"`, `"5"" pipe"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if _, err := (Preparer{}).Prepare(context.Background(), Sheet, []byte("PK not really")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("bad xlsx: %v", err)
	}
}

func TestText(t *testing.T) {
	p, err := Preparer{}.Prepare(context.Background(), Text, []byte("\xef\xbb\xbfa,b\n1,2\n"))
	if err != nil || string(p.Data) != "a,b\n1,2" {
		t.Fatalf("got %q %v", p.Data, err)
	}
	if _, err := (Preparer{}).Prepare(context.Background(), Text, []byte{0xff, 0xfe, 0x00}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("non-UTF-8: %v", err)
	}
	long := strings.Repeat("x", MaxTextChars+10)
	p, _ = Preparer{}.Prepare(context.Background(), Text, []byte(long))
	if !strings.HasSuffix(string(p.Data), "[cut: file too long]") {
		t.Fatal("not clipped")
	}
}
