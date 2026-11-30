// Package speech is the bot's voice layer: speech-to-text for incoming voice notes
// and text-to-speech for spoken replies. Providers sit behind the STT/TTS interfaces
// (Sarvam first, in speech/sarvam) so a future live-call path (Telegram Mini App +
// WebRTC) can reuse the rest of the bot unchanged. bot/docs/DESIGN.md §4.
package speech

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/thegamer1907/gopal-v2/bot/internal/speech/audio"
)

// Transcript is the result of speech-to-text. There is no word-level confidence
// (Sarvam doesn't return one); LangProb is the language-detection probability only.
type Transcript struct {
	Text     string
	Lang     string  // BCP-47, e.g. hi-IN, en-IN ("" if unknown)
	LangProb float64 // 0..1, 0 if not reported
}

// STT turns one short audio clip (≤ ~30 s) into text.
type STT interface {
	Transcribe(ctx context.Context, clip []byte, filename string) (Transcript, error)
}

// TTS turns text (≤ the provider's per-call limit) into WAV audio.
type TTS interface {
	SynthesizeWAV(ctx context.Context, text, lang string) ([]byte, error)
	MaxChars() int
}

// Service combines a provider with the audio plumbing: chunking long voice notes for
// STT, and splitting long replies + transcoding to Telegram's OGG/Opus for TTS.
type Service struct {
	STT   STT
	TTS   TTS
	Audio audio.Processor

	// Voice notes longer than this are split at pauses into pieces of at most this
	// length (Sarvam's REST STT is meant for clips under ~30 s).
	MaxClip time.Duration
	// Parallel STT calls for one long voice note.
	Parallel int
}

func (s *Service) maxClip() time.Duration {
	if s.MaxClip > 0 {
		return s.MaxClip
	}
	return 25 * time.Second
}

// Transcribe handles a whole voice note (Telegram OGG/Opus) of the given duration.
func (s *Service) Transcribe(ctx context.Context, ogg []byte, duration time.Duration) (Transcript, error) {
	if duration > 0 && duration <= s.maxClip() {
		return s.STT.Transcribe(ctx, ogg, "voice.ogg")
	}
	clips, err := s.Audio.SplitForSTT(ctx, ogg, s.maxClip())
	if err != nil {
		return Transcript{}, fmt.Errorf("split voice note: %w", err)
	}
	par := s.Parallel
	if par <= 0 {
		par = 3
	}
	parts := make([]Transcript, len(clips))
	errs := make([]error, len(clips))
	sem := make(chan struct{}, par)
	var wg sync.WaitGroup
	for i, c := range clips {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, c []byte) {
			defer wg.Done()
			defer func() { <-sem }()
			parts[i], errs[i] = s.STT.Transcribe(ctx, c, fmt.Sprintf("part%02d.wav", i))
		}(i, c)
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return Transcript{}, err
	}
	return joinTranscripts(parts), nil
}

func joinTranscripts(parts []Transcript) Transcript {
	var texts []string
	votes := map[string]float64{}
	var out Transcript
	for _, p := range parts {
		if t := strings.TrimSpace(p.Text); t != "" {
			texts = append(texts, t)
		}
		if p.Lang != "" {
			votes[p.Lang] += float64(len(p.Text)) + 1
		}
	}
	out.Text = strings.Join(texts, " ")
	best := -1.0
	for lang, v := range votes {
		if v > best {
			out.Lang, best = lang, v
		}
	}
	return out
}

// Speak turns a reply into one Telegram-ready OGG/Opus voice note. Long text is split
// at sentence boundaries to fit the provider's per-call limit; the pieces are joined.
func (s *Service) Speak(ctx context.Context, text, lang string) (ogg []byte, seconds int, err error) {
	chunks := SplitSentences(text, s.TTS.MaxChars())
	if len(chunks) == 0 {
		return nil, 0, errors.New("nothing to speak")
	}
	wavs := make([][]byte, len(chunks))
	for i, c := range chunks {
		if wavs[i], err = s.TTS.SynthesizeWAV(ctx, c, lang); err != nil {
			return nil, 0, err
		}
	}
	return s.Audio.WAVsToOggOpus(ctx, wavs)
}

// SplitSentences cuts text into pieces of at most max runes, breaking after sentence
// enders (। . ? ! and newlines), then at spaces if a sentence is itself too long.
func SplitSentences(text string, max int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var sentences []string
	var cur []rune
	for _, r := range text {
		cur = append(cur, r)
		if r == '।' || r == '.' || r == '?' || r == '!' || r == '\n' {
			sentences = append(sentences, string(cur))
			cur = nil
		}
	}
	if len(cur) > 0 {
		sentences = append(sentences, string(cur))
	}
	var out []string
	var b []rune
	flush := func() {
		if s := strings.TrimSpace(string(b)); s != "" {
			out = append(out, s)
		}
		b = nil
	}
	for _, s := range sentences {
		r := []rune(s)
		if len(b)+len(r) <= max {
			b = append(b, r...)
			continue
		}
		flush()
		r = []rune(strings.TrimLeftFunc(string(r), unicode.IsSpace))
		for len(r) > max { // one sentence longer than max: cut at the last space that fits
			cut := max
			for i := max; i > 0; i-- {
				if unicode.IsSpace(r[i]) {
					cut = i
					break
				}
			}
			out = append(out, strings.TrimSpace(string(r[:cut])))
			r = []rune(strings.TrimLeftFunc(string(r[cut:]), unicode.IsSpace))
		}
		b = append(b, r...)
	}
	flush()
	return out
}
