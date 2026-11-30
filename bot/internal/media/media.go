// Package media turns photos and documents received on Telegram into something the
// agent can read (bot/docs/DESIGN.md §4a):
//
//	photo / image file → image block (JPEG/PNG/WebP/GIF; re-encoded to JPEG by ffmpeg when too big or another format)
//	PDF                → document block (capped at MaxPDFPages)
//	Excel (.xlsx/.xlsm) → CSV-like text per sheet (excelize)
//	CSV / plain text   → text
//
// Anything else (Word, zip, old .xls, video sent as a file…) is Unsupported.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// Kinds of prepared media.
const (
	Image = "image"
	PDF   = "pdf"
	Sheet = "sheet"
	Text  = "text"
)

// Limits. Claude accepts images up to 5 MB (base64 adds a third, so we keep raw bytes
// under 3.5 MB) and PDFs up to 100 pages; a long PDF is expensive on every turn it
// stays attached, so we cap it much lower.
const (
	MaxImageBytes = 3_500_000
	MaxImageEdge  = 1568 // Claude's own resize target; bigger only costs upload bytes
	MaxPDFPages   = 20
	MaxPDFBytes   = 15 << 20
	MaxTextChars  = 40_000
	MaxSheetRows  = 300
)

// ErrUnsupported means the file can't be read at all (the user is told so); other
// errors from Prepare are internal (ffmpeg missing, …).
var ErrUnsupported = errors.New("unsupported file")

// Unsupported carries a short, user-facing reason.
type Unsupported struct{ Reason string }

func (u *Unsupported) Error() string { return "unsupported file: " + u.Reason }
func (u *Unsupported) Unwrap() error { return ErrUnsupported }

func unsupported(format string, a ...any) error { return &Unsupported{Reason: fmt.Sprintf(format, a...)} }

// Classify decides from Telegram's metadata (before downloading) how a document will be
// read. It returns "" and a human label (e.g. "Word file") when it can't be read.
func Classify(mime, name string) (kind, label string) {
	mime = strings.ToLower(strings.TrimSpace(mime))
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case strings.HasPrefix(mime, "image/") || in(ext, ".jpg", ".jpeg", ".png", ".webp", ".gif", ".heic", ".heif", ".bmp", ".tif", ".tiff"):
		return Image, "image"
	case mime == "application/pdf" || ext == ".pdf":
		return PDF, "PDF"
	case ext == ".xlsx" || ext == ".xlsm" || mime == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return Sheet, "Excel file"
	case ext == ".csv" || ext == ".txt" || mime == "text/csv" || mime == "text/plain":
		return Text, "text file"
	case ext == ".xls" || mime == "application/vnd.ms-excel":
		return "", "old-format Excel file (.xls)"
	case ext == ".doc" || ext == ".docx" || strings.Contains(mime, "wordprocessingml") || mime == "application/msword":
		return "", "Word file"
	case strings.HasPrefix(mime, "video/"):
		return "", "video"
	case strings.HasPrefix(mime, "audio/"):
		return "", "audio file"
	case in(ext, ".zip", ".rar", ".7z"):
		return "", "zip file"
	}
	if ext != "" {
		return "", strings.TrimPrefix(ext, ".") + " file"
	}
	return "", "file"
}

func in(s string, set ...string) bool { return slices.Contains(set, s) }

// Prepared is a file ready for the agent.
type Prepared struct {
	Kind  string // Image | PDF | Sheet | Text
	Mime  string // of Data: image/jpeg|png|webp|gif, application/pdf, text/plain
	Ext   string // file extension for storage, with the dot
	Data  []byte // what is stored (the image/PDF bytes, or the extracted text)
	Pages int    // PDFs only
}

// Preparer prepares downloaded files. FFmpeg is the ffmpeg binary ("ffmpeg" if empty);
// it is only needed to re-encode images.
type Preparer struct {
	FFmpeg string
}

// Prepare reads a downloaded file of the given kind (from Classify, or Image for a
// Telegram photo).
func (p Preparer) Prepare(ctx context.Context, kind string, data []byte) (Prepared, error) {
	switch kind {
	case Image:
		return p.image(ctx, data)
	case PDF:
		return preparePDF(data)
	case Sheet:
		return prepareSheet(data)
	case Text:
		return prepareText(data)
	}
	return Prepared{}, unsupported("unknown kind %q", kind)
}

// SniffImage returns the Claude-accepted image type of data, or "".
func SniffImage(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

var imageExt = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp"}

func (p Preparer) image(ctx context.Context, data []byte) (Prepared, error) {
	if mime := SniffImage(data); mime != "" && len(data) <= MaxImageBytes {
		return Prepared{Kind: Image, Mime: mime, Ext: imageExt[mime], Data: data}, nil
	}
	// Too big, or a format Claude doesn't take (HEIC, BMP, TIFF): re-encode.
	jpg, err := p.toJPEG(ctx, data)
	if err != nil {
		return Prepared{}, err
	}
	if len(jpg) > MaxImageBytes {
		return Prepared{}, unsupported("image still too large after resizing")
	}
	return Prepared{Kind: Image, Mime: "image/jpeg", Ext: ".jpg", Data: jpg}, nil
}

// toJPEG re-encodes any image ffmpeg can decode to a JPEG no larger than MaxImageEdge
// on its long side (smaller images keep their size).
func (p Preparer) toJPEG(ctx context.Context, data []byte) ([]byte, error) {
	bin := p.FFmpeg
	if bin == "" {
		bin = "ffmpeg"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return nil, fmt.Errorf("ffmpeg not available to re-encode the image: %w", err)
	}
	scale := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", MaxImageEdge, MaxImageEdge)
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-i", "pipe:0",
		"-frames:v", "1", "-vf", scale, "-q:v", "4", "-f", "image2", "-c:v", "mjpeg", "pipe:1")
	cmd.Stdin = bytes.NewReader(data)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil || out.Len() == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, unsupported("image could not be decoded (%s)", strings.TrimSpace(firstLine(stderr.String())))
	}
	return out.Bytes(), nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// pageRe matches a PDF page object ("/Type /Page", not "/Pages"). Good enough to cap
// size; PDFs with compressed object streams report 0 and are let through to the
// byte limit.
var pageRe = regexp.MustCompile(`/Type\s*/Page[^s]`)

func preparePDF(data []byte) (Prepared, error) {
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		return Prepared{}, unsupported("not a valid PDF")
	}
	if len(data) > MaxPDFBytes {
		return Prepared{}, unsupported("PDF larger than %d MB", MaxPDFBytes>>20)
	}
	pages := len(pageRe.FindAll(data, -1))
	if pages > MaxPDFPages {
		return Prepared{}, unsupported("PDF has %d pages (limit %d)", pages, MaxPDFPages)
	}
	return Prepared{Kind: PDF, Mime: "application/pdf", Ext: ".pdf", Data: data, Pages: pages}, nil
}

// prepareSheet renders every sheet as comma-separated rows, trimming empty trailing
// cells, at most MaxSheetRows rows per sheet and MaxTextChars overall.
func prepareSheet(data []byte) (Prepared, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return Prepared{}, unsupported("Excel file could not be opened")
	}
	defer f.Close()
	var b strings.Builder
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "## Sheet %q (%d rows)\n", sheet, len(rows))
		for i, row := range rows {
			if i == MaxSheetRows {
				fmt.Fprintf(&b, "… %d more rows not shown\n", len(rows)-MaxSheetRows)
				break
			}
			for len(row) > 0 && strings.TrimSpace(row[len(row)-1]) == "" {
				row = row[:len(row)-1]
			}
			for j, c := range row {
				row[j] = csvCell(c)
			}
			b.WriteString(strings.Join(row, ","))
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	text := strings.TrimSpace(b.String())
	if text == "" {
		return Prepared{}, unsupported("Excel file is empty")
	}
	return Prepared{Kind: Sheet, Mime: "text/plain", Ext: ".txt", Data: []byte(clip(text))}, nil
}

func csvCell(c string) string {
	c = strings.ReplaceAll(strings.TrimSpace(c), "\n", " ")
	if strings.ContainsAny(c, ",\"") {
		return `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
	}
	return c
}

func prepareText(data []byte) (Prepared, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // UTF-8 BOM (Excel's CSV export)
	if !utf8.Valid(data) {
		return Prepared{}, unsupported("text file is not UTF-8")
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return Prepared{}, unsupported("file is empty")
	}
	return Prepared{Kind: Text, Mime: "text/plain", Ext: ".txt", Data: []byte(clip(text))}, nil
}

func clip(s string) string {
	r := []rune(s)
	if len(r) <= MaxTextChars {
		return s
	}
	return string(r[:MaxTextChars]) + "\n… [cut: file too long]"
}
