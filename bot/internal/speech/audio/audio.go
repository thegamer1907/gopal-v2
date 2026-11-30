// Package audio wraps ffmpeg for the voice layer: splitting long voice notes at pauses
// for speech-to-text, and turning synthesized WAV into the OGG/Opus Telegram needs for
// a voice bubble (sendVoice: audio/ogg, Opus, ≤ 1 MB).
package audio

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Processor is what the speech layer needs from audio tooling (fake in unit tests).
type Processor interface {
	// SplitForSTT cuts a voice note into 16 kHz mono WAV clips of at most max length,
	// preferring cut points inside pauses.
	SplitForSTT(ctx context.Context, in []byte, max time.Duration) ([][]byte, error)
	// WAVsToOggOpus concatenates WAV clips into one OGG/Opus voice note.
	WAVsToOggOpus(ctx context.Context, wavs [][]byte) (ogg []byte, seconds int, err error)
}

// FFmpeg implements Processor with the ffmpeg binary (in the Docker image; `brew
// install ffmpeg` for local runs outside Docker).
type FFmpeg struct {
	Bin     string // default "ffmpeg"
	Bitrate string // Opus bitrate, default "24k" (≈ 5 min per MB)
}

// MaxVoiceBytes is Telegram's limit for a file to show as a voice bubble.
const MaxVoiceBytes = 1 << 20

func (f FFmpeg) bin() string {
	if f.Bin != "" {
		return f.Bin
	}
	return "ffmpeg"
}

func (f FFmpeg) run(ctx context.Context, args ...string) (stderr string, err error) {
	cmd := exec.CommandContext(ctx, f.bin(), append([]string{"-hide_banner", "-nostdin", "-y"}, args...)...)
	var eb bytes.Buffer
	cmd.Stderr = &eb
	if err := cmd.Run(); err != nil {
		tail := eb.String()
		if len(tail) > 800 {
			tail = tail[len(tail)-800:]
		}
		return eb.String(), fmt.Errorf("ffmpeg %s: %w: %s", args[0], err, tail)
	}
	return eb.String(), nil
}

var (
	reSilenceStart = regexp.MustCompile(`silence_start: (-?[0-9.]+)`)
	reSilenceEnd   = regexp.MustCompile(`silence_end: ([0-9.]+)`)
	reDuration     = regexp.MustCompile(`Duration: (\d+):(\d+):([0-9.]+)`)
)

func (f FFmpeg) SplitForSTT(ctx context.Context, in []byte, max time.Duration) ([][]byte, error) {
	dir, err := os.MkdirTemp("", "gopal-stt-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "in.ogg")
	if err := os.WriteFile(src, in, 0o600); err != nil {
		return nil, err
	}
	// One pass to find pauses (≥ 0.3 s below -35 dB) and the total duration.
	log, err := f.run(ctx, "-i", src, "-af", "silencedetect=noise=-35dB:d=0.3", "-f", "null", "-")
	if err != nil {
		return nil, err
	}
	total := parseDuration(log)
	if total <= 0 {
		return nil, fmt.Errorf("could not read audio duration")
	}
	cuts := CutPoints(total, parseSilences(log), max)

	var clips [][]byte
	start := 0.0
	for i, end := range append(cuts, total) {
		out := filepath.Join(dir, fmt.Sprintf("clip%02d.wav", i))
		if _, err := f.run(ctx, "-ss", ftoa(start), "-to", ftoa(end), "-i", src, "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", out); err != nil {
			return nil, err
		}
		b, err := os.ReadFile(out)
		if err != nil {
			return nil, err
		}
		clips = append(clips, b)
		start = end
	}
	return clips, nil
}

func (f FFmpeg) WAVsToOggOpus(ctx context.Context, wavs [][]byte) ([]byte, int, error) {
	if len(wavs) == 0 {
		return nil, 0, fmt.Errorf("no audio")
	}
	dir, err := os.MkdirTemp("", "gopal-tts-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)
	var args []string
	for i, w := range wavs {
		p := filepath.Join(dir, fmt.Sprintf("in%02d.wav", i))
		if err := os.WriteFile(p, w, 0o600); err != nil {
			return nil, 0, err
		}
		args = append(args, "-i", p)
	}
	var filter strings.Builder
	for i := range wavs {
		fmt.Fprintf(&filter, "[%d:a]", i)
	}
	fmt.Fprintf(&filter, "concat=n=%d:v=0:a=1[a]", len(wavs))
	bitrate := f.Bitrate
	if bitrate == "" {
		bitrate = "24k"
	}
	out := filepath.Join(dir, "out.ogg")
	args = append(args, "-filter_complex", filter.String(), "-map", "[a]",
		"-ac", "1", "-ar", "48000", "-c:a", "libopus", "-b:a", bitrate, "-application", "voip", out)
	if _, err := f.run(ctx, args...); err != nil {
		return nil, 0, err
	}
	b, err := os.ReadFile(out)
	if err != nil {
		return nil, 0, err
	}
	// Read the duration back for sendVoice's duration field.
	log, _ := f.run(ctx, "-i", out, "-f", "null", "-")
	secs := int(parseDuration(log) + 0.5)
	if len(b) > MaxVoiceBytes {
		return nil, 0, fmt.Errorf("voice note is %d bytes, over Telegram's 1 MB voice limit", len(b))
	}
	return b, secs, nil
}

// CutPoints chooses where to split audio of length total (seconds) so no piece is
// longer than max: the latest pause midpoint that keeps the piece within max, or a
// hard cut at max when there's no pause. Exported for tests.
func CutPoints(total float64, pauses []float64, max time.Duration) []float64 {
	m := max.Seconds()
	sort.Float64s(pauses)
	var cuts []float64
	start := 0.0
	for total-start > m {
		cut := start + m
		for _, p := range pauses {
			if p > start+m/3 && p <= start+m { // keep pieces from getting tiny
				cut = p
			}
		}
		cuts = append(cuts, cut)
		start = cut
	}
	return cuts
}

func parseSilences(log string) []float64 {
	starts := reSilenceStart.FindAllStringSubmatch(log, -1)
	ends := reSilenceEnd.FindAllStringSubmatch(log, -1)
	var mids []float64
	for i := 0; i < len(starts) && i < len(ends); i++ {
		s, _ := strconv.ParseFloat(starts[i][1], 64)
		e, _ := strconv.ParseFloat(ends[i][1], 64)
		mids = append(mids, (s+e)/2)
	}
	return mids
}

func parseDuration(log string) float64 {
	m := reDuration.FindStringSubmatch(log)
	if m == nil {
		return 0
	}
	h, _ := strconv.ParseFloat(m[1], 64)
	mi, _ := strconv.ParseFloat(m[2], 64)
	s, _ := strconv.ParseFloat(m[3], 64)
	return h*3600 + mi*60 + s
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', 3, 64) }
