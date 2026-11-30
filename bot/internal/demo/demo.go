// Package demo reads what CI and Claude produce for a PR, for the bot to show the
// client (bot/docs/DESIGN.md §8.5):
//   - the `demo` artifact of ci.yml's e2e-demo job: manifest.json plus before/ and after/
//     screenshots of the screens the change shows on;
//   - the PR body's marked sections: "For the client" (Roman Hindi, then Devanagari) and
//     "For Harshit" (technical notes).
package demo

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// Shot is one screen, with its before (main) and after (the PR) screenshots.
type Shot struct {
	Route  string
	Title  string
	Source string // claude | files | all
	Before []byte // nil if there's no before shot
	After  []byte
}

// Demo is an unpacked artifact.
type Demo struct {
	Source string // where the screen list came from: claude | files | claude+files | all
	Notes  []string
	Shots  []Shot
}

const maxImage = 10 << 20 // Telegram's photo limit

// Unzip reads the demo artifact zip.
func Unzip(zipBytes []byte) (Demo, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return Demo{}, fmt.Errorf("demo artifact is not a zip: %w", err)
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[path.Clean(f.Name)] = f
	}
	read := func(name string) ([]byte, error) {
		f, ok := files[path.Clean(name)]
		if !ok {
			return nil, fmt.Errorf("%s missing from the demo artifact", name)
		}
		if f.UncompressedSize64 > maxImage {
			return nil, fmt.Errorf("%s is too large", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(io.LimitReader(rc, maxImage+1))
	}
	raw, err := read("manifest.json")
	if err != nil {
		return Demo{}, err
	}
	var m struct {
		Source string   `json:"source"`
		Notes  []string `json:"notes"`
		Shots  []struct {
			Route  string  `json:"route"`
			Title  string  `json:"title"`
			Source string  `json:"source"`
			Before *string `json:"before"`
			After  string  `json:"after"`
		} `json:"shots"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return Demo{}, fmt.Errorf("bad manifest.json: %w", err)
	}
	if len(m.Shots) == 0 {
		return Demo{}, errors.New("the demo has no screenshots")
	}
	d := Demo{Source: m.Source, Notes: m.Notes}
	for _, s := range m.Shots {
		shot := Shot{Route: s.Route, Title: s.Title, Source: s.Source}
		if shot.After, err = read(s.After); err != nil {
			return Demo{}, err
		}
		if s.Before != nil {
			if b, err := read(*s.Before); err == nil {
				shot.Before = b
			} else {
				d.Notes = append(d.Notes, "before shot missing for "+s.Route)
			}
		}
		d.Shots = append(d.Shots, shot)
	}
	return d, nil
}

var sectionRe = func(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?s)<!--\s*` + name + `:start\s*-->(.*?)<!--\s*` + name + `:end\s*-->`)
}

var (
	forClientRe  = sectionRe("for-client")
	forHarshitRe = sectionRe("for-harshit")
)

// ClientSummary is the PR's "For the client" section, split into the Roman Hindi text
// (sent as the message) and the Devanagari copy (spoken). Either may be "".
type ClientSummary struct {
	Roman      string
	Devanagari string
}

// ForClient extracts the client summary from a PR body. Lines with Devanagari letters
// form the spoken copy; the rest is the text. Markdown decoration is removed, since
// Telegram messages are sent as plain text.
func ForClient(body string) ClientSummary {
	m := forClientRe.FindStringSubmatch(body)
	if m == nil {
		return ClientSummary{}
	}
	var roman, deva []string
	for _, line := range strings.Split(m[1], "\n") {
		line = cleanLine(line)
		if line == "" {
			continue
		}
		if hasDevanagari(line) {
			deva = append(deva, line)
		} else {
			roman = append(roman, line)
		}
	}
	return ClientSummary{Roman: strings.Join(roman, "\n"), Devanagari: strings.Join(deva, " ")}
}

// ForHarshit extracts the PR's technical notes section ("" if absent).
func ForHarshit(body string) string {
	m := forHarshitRe.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func hasDevanagari(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Devanagari) {
			return true
		}
	}
	return false
}

var mdDecor = strings.NewReplacer("**", "", "__", "", "`", "")

func cleanLine(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#>*- ")
	return strings.TrimSpace(mdDecor.Replace(s))
}
