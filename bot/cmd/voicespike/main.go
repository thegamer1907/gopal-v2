// Command voicespike is the M3 spike: real voice notes and real Sarvam calls to settle
// the open questions before tuning (bot/docs/PLAN.md M3). Costs a few rupees.
//
//	go run ./cmd/voicespike -db /tmp/botdb/bot.db -out /tmp/spike   # transcribe received voice notes
//	go run ./cmd/voicespike -voices -out /tmp/spike                  # render one reply in candidate voices
//
// Reads TELEGRAM_BOT_TOKEN and SARVAM_API_KEY from the environment (`set -a; . ./.env`).
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/thegamer1907/gopal-v2/bot/internal/speech"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech/audio"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech/sarvam"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// A typical short client reply, in the Devanagari the agent writes for TTS.
const sample = "जी, Reports में Sales Report खोलिए, इस महीने की तारीख चुनिए और Download Excel दबाइए। Total नीचे दिख जाएगा, जैसे 1,25,400 रुपये।"

var candidates = []string{
	"simran_enhi_customer", "ishita_enhi_customer", "shalini_enhi_customer", "sunny_enhi_customer",
	"shubh_enhi_banking", "aparna_hi_customer", "shubh_hi_customer",
}

func main() {
	dbPath := flag.String("db", "", "copy of the bot's SQLite DB (to find received voice notes)")
	out := flag.String("out", "voicespike-out", "output directory")
	voices := flag.Bool("voices", false, "render the sample reply in candidate voices")
	flag.Parse()
	key := os.Getenv("SARVAM_API_KEY")
	if key == "" {
		fail("SARVAM_API_KEY not set")
	}
	must(os.MkdirAll(*out, 0o755))
	ctx := context.Background()
	ff := audio.FFmpeg{}

	if *voices {
		for _, sp := range candidates {
			c := &sarvam.Client{Key: key, Speaker: sp}
			start := time.Now()
			wav, err := c.SynthesizeWAV(ctx, sample, "hi-IN")
			if err != nil {
				fmt.Printf("%-24s ERROR %v\n", sp, err)
				continue
			}
			ogg, secs, err := ff.WAVsToOggOpus(ctx, [][]byte{wav})
			if err != nil {
				fail(err.Error())
			}
			p := filepath.Join(*out, sp+".ogg")
			must(os.WriteFile(p, ogg, 0o644))
			fmt.Printf("%-24s %2ds %6d bytes  %s  (%s)\n", sp, secs, len(ogg), p, time.Since(start).Round(time.Millisecond))
		}
		fmt.Println("\nListen to the .ogg files and pick SARVAM_TTS_SPEAKER.")
		return
	}

	if *dbPath == "" {
		fail("need -db (or -voices)")
	}
	tok := os.Getenv("TELEGRAM_BOT_TOKEN")
	if tok == "" {
		fail("TELEGRAM_BOT_TOKEN not set")
	}
	tg := telegram.NewClient("https://api.telegram.org", tok)
	db, err := sql.Open("sqlite", *dbPath+"?mode=ro")
	must(err)
	rows, err := db.Query(`SELECT payload FROM inbox WHERE source = 'telegram' ORDER BY id`)
	must(err)
	type note struct {
		id, from int64
		v        telegram.Voice
	}
	var notes []note
	for rows.Next() {
		var payload []byte
		must(rows.Scan(&payload))
		var u telegram.Update
		if json.Unmarshal(payload, &u) == nil && u.Message != nil && u.Message.Voice != nil && u.Message.From != nil {
			notes = append(notes, note{u.UpdateID, u.Message.From.ID, *u.Message.Voice})
		}
	}
	fmt.Printf("%d voice notes found\n", len(notes))

	for _, n := range notes {
		ogg, err := tg.DownloadFile(ctx, n.v.FileID)
		if err != nil {
			fmt.Printf("\n#%d: download failed: %v\n", n.id, err)
			continue
		}
		p := filepath.Join(*out, fmt.Sprintf("note-%d.ogg", n.id))
		must(os.WriteFile(p, ogg, 0o644))
		fmt.Printf("\n#%d from %d, %ds (%s)\n", n.id, n.from, n.v.Duration, p)
		for _, mode := range []string{"codemix", "transcribe"} {
			c := &sarvam.Client{Key: key, STTMode: mode, Keyterms: speech.AppKeyterms}
			// Whole note in one call: probes the "under 30 s" guidance on long notes.
			start := time.Now()
			tr, err := c.Transcribe(ctx, ogg, "voice.ogg")
			show(mode+" whole", tr, err, start)
			if n.v.Duration > 25 {
				s := &speech.Service{STT: c, Audio: ff}
				start = time.Now()
				tr, err = s.Transcribe(ctx, ogg, time.Duration(n.v.Duration)*time.Second)
				show(mode+" split", tr, err, start)
			}
		}
	}
}

func show(label string, tr speech.Transcript, err error, start time.Time) {
	if err != nil {
		fmt.Printf("  %-16s ERROR %v\n", label, err)
		return
	}
	fmt.Printf("  %-16s [%s p=%.2f %s] %s\n", label, tr.Lang, tr.LangProb, time.Since(start).Round(time.Millisecond), strings.TrimSpace(tr.Text))
}

func must(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "voicespike:", msg)
	os.Exit(1)
}
