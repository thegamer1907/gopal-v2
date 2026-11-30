package speech

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSTT struct {
	mu    sync.Mutex
	calls []string
	fail  bool
}

func (f *fakeSTT) Transcribe(_ context.Context, clip []byte, name string) (Transcript, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
	if f.fail {
		return Transcript{}, errors.New("stt down")
	}
	return Transcript{Text: "text-" + string(clip), Lang: "hi-IN"}, nil
}

type fakeAudio struct{ clips int }

func (a fakeAudio) SplitForSTT(_ context.Context, in []byte, max time.Duration) ([][]byte, error) {
	var out [][]byte
	for i := range a.clips {
		out = append(out, []byte(fmt.Sprint(i)))
	}
	return out, nil
}

func (a fakeAudio) WAVsToOggOpus(_ context.Context, wavs [][]byte) ([]byte, int, error) {
	return []byte(fmt.Sprintf("ogg(%d)", len(wavs))), len(wavs), nil
}

type fakeTTS struct{ got []string }

func (f *fakeTTS) SynthesizeWAV(_ context.Context, text, lang string) ([]byte, error) {
	f.got = append(f.got, text)
	return []byte("wav"), nil
}
func (f *fakeTTS) MaxChars() int { return 20 }

func TestShortNoteGoesStraightToSTT(t *testing.T) {
	stt := &fakeSTT{}
	s := &Service{STT: stt, Audio: fakeAudio{clips: 3}}
	tr, err := s.Transcribe(context.Background(), []byte("OGG"), 12*time.Second)
	if err != nil || tr.Text != "text-OGG" || len(stt.calls) != 1 || stt.calls[0] != "voice.ogg" {
		t.Fatalf("tr=%+v calls=%v err=%v", tr, stt.calls, err)
	}
}

func TestLongNoteIsSplitAndJoinedInOrder(t *testing.T) {
	stt := &fakeSTT{}
	s := &Service{STT: stt, Audio: fakeAudio{clips: 4}}
	tr, err := s.Transcribe(context.Background(), []byte("OGG"), 80*time.Second)
	if err != nil || tr.Text != "text-0 text-1 text-2 text-3" || tr.Lang != "hi-IN" || len(stt.calls) != 4 {
		t.Fatalf("tr=%+v calls=%v err=%v", tr, stt.calls, err)
	}
	stt.fail = true
	if _, err := s.Transcribe(context.Background(), []byte("OGG"), 80*time.Second); err == nil {
		t.Fatal("a failed piece must fail the whole transcription")
	}
}

func TestSpeakSplitsLongText(t *testing.T) {
	tts := &fakeTTS{}
	s := &Service{TTS: tts, Audio: fakeAudio{}}
	ogg, secs, err := s.Speak(context.Background(), "पहला वाक्य है। दूसरा वाक्य है। तीसरा।", "hi-IN")
	// 14 + 15 + 6 runes with a 20-rune limit: no two sentences fit together → 3 pieces.
	if err != nil || string(ogg) != "ogg(3)" || secs != 3 {
		t.Fatalf("ogg=%s secs=%d err=%v chunks=%q", ogg, secs, err, tts.got)
	}
	for _, c := range tts.got {
		if len([]rune(c)) > 20 {
			t.Errorf("chunk over limit: %q", c)
		}
	}
	if _, _, err := s.Speak(context.Background(), "  ", "hi-IN"); err == nil {
		t.Fatal("empty text must error")
	}
}

func TestSplitSentences(t *testing.T) {
	got := SplitSentences("Ek. Do? Teen! Chaar paanch chhe saat aath nau das gyarah", 12)
	for _, c := range got {
		if len([]rune(c)) > 12 {
			t.Errorf("chunk %q over 12", c)
		}
	}
	if strings.Join(got, " ") != "Ek. Do? Teen! Chaar paanch chhe saat aath nau das gyarah" {
		t.Fatalf("text lost or reordered: %q", got)
	}
	for _, c := range got {
		for _, w := range strings.Fields(c) {
			if !strings.Contains("Ek. Do? Teen! Chaar paanch chhe saat aath nau das gyarah", " "+w+" ") &&
				!strings.HasPrefix("Ek. Do? Teen! Chaar paanch chhe saat aath nau das gyarah", w+" ") &&
				!strings.HasSuffix("Ek. Do? Teen! Chaar paanch chhe saat aath nau das gyarah", " "+w) {
				t.Errorf("word cut in half: %q in %q", w, got)
			}
		}
	}
}

func TestAppKeytermsFitSarvamLimits(t *testing.T) {
	if len(AppKeyterms) > 50 {
		t.Fatalf("%d keyterms, Sarvam allows 50", len(AppKeyterms))
	}
	for _, k := range AppKeyterms {
		if len([]rune(k)) > 64 || strings.TrimSpace(k) == "" {
			t.Errorf("bad keyterm %q", k)
		}
	}
}
