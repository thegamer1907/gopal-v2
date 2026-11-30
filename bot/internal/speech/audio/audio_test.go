package audio

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestCutPoints(t *testing.T) {
	// 70 s, pauses at 10, 22, 40, 60 → cut at the latest pause ≤ 25 s after each start.
	got := CutPoints(70, []float64{60, 10, 22, 40}, 25*time.Second)
	want := []float64{22, 40, 60}
	if len(got) != len(want) {
		t.Fatalf("cuts = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("cuts = %v, want %v", got, want)
		}
	}
	// No pauses: hard cuts every 25 s.
	if got := CutPoints(60, nil, 25*time.Second); len(got) != 2 || got[0] != 25 || got[1] != 50 {
		t.Fatalf("hard cuts = %v", got)
	}
	// A pause too early (would leave a tiny piece) is ignored in favour of a hard cut.
	if got := CutPoints(30, []float64{2}, 25*time.Second); len(got) != 1 || got[0] != 25 {
		t.Fatalf("early pause = %v", got)
	}
	if got := CutPoints(20, nil, 25*time.Second); len(got) != 0 {
		t.Fatalf("short audio should not be cut: %v", got)
	}
}

func TestParseFFmpegLog(t *testing.T) {
	log := `  Duration: 00:01:05.42, start: 0.000000, bitrate: 27 kb/s
[silencedetect @ 0x1] silence_start: 9.5
[silencedetect @ 0x1] silence_end: 10.5 | silence_duration: 1
[silencedetect @ 0x1] silence_start: 30
[silencedetect @ 0x1] silence_end: 31 | silence_duration: 1`
	if d := parseDuration(log); d < 65.41 || d > 65.43 {
		t.Fatalf("duration = %v", d)
	}
	if s := parseSilences(log); len(s) != 2 || s[0] != 10 || s[1] != 30.5 {
		t.Fatalf("silences = %v", s)
	}
}

// TestFFmpegRoundTrip needs a real ffmpeg (present in the Docker image). It
// synthesizes a 70 s tone with gaps, encodes it like a Telegram voice note, splits it,
// and turns WAVs back into one OGG/Opus note.
func TestFFmpegRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed; covered by the Docker test run")
	}
	ctx := context.Background()
	f := FFmpeg{}
	dir := t.TempDir()
	note := dir + "/note.ogg"
	// 70 s: tone with a 1 s silence every 12 s.
	if _, err := f.run(ctx, "-f", "lavfi", "-i", "sine=frequency=300:duration=70",
		"-af", "volume='if(lt(mod(t,12),11),1,0)':eval=frame", "-ac", "1", "-c:a", "libopus", note); err != nil {
		t.Fatal(err)
	}
	in := mustRead(t, note)
	clips, err := f.SplitForSTT(ctx, in, 25*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(clips) < 3 {
		t.Fatalf("70 s note split into %d clips, want ≥ 3", len(clips))
	}
	for i, c := range clips {
		if string(c[:4]) != "RIFF" {
			t.Fatalf("clip %d is not WAV", i)
		}
	}
	ogg, secs, err := f.WAVsToOggOpus(ctx, clips)
	if err != nil {
		t.Fatal(err)
	}
	if string(ogg[:4]) != "OggS" || secs < 68 || secs > 72 || len(ogg) > MaxVoiceBytes {
		t.Fatalf("ogg header=%q secs=%d bytes=%d", ogg[:4], secs, len(ogg))
	}
}
