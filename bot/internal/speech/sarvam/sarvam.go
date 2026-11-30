// Package sarvam implements speech.STT and speech.TTS with Sarvam AI's REST APIs
// (checked against docs.sarvam.ai on 2026-11-30):
//
//	POST /speech-to-text   multipart: file, model, mode, language_code, keyterms
//	POST /text-to-speech   JSON: text (≤ 2,500 chars), language_code, model, speaker, …
//
// Auth is the api-subscription-key header. Errors never include the key.
package sarvam

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/speech"
)

type Client struct {
	BaseURL string // default https://api.sarvam.ai
	Key     string // secret: never log
	HTTP    *http.Client

	STTModel string   // default saaras:v4
	STTMode  string   // transcribe | codemix | translit | verbatim (default codemix)
	Keyterms []string // ≤ 50 terms biasing recognition (app vocabulary)

	TTSModel   string  // default bulbul:v4-flash
	Speaker    string  // model-specific, case-sensitive (default simran_enhi_customer)
	Pace       float64 // 0.5–2.0, default 1.0
	SampleRate int     // default 24000
}

var _ speech.STT = (*Client)(nil)
var _ speech.TTS = (*Client)(nil)

// APIError is a non-2xx Sarvam response.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("sarvam: HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

// Retryable: rate limits, server errors and network trouble are worth retrying;
// bad requests, auth and quota errors are not.
func Retryable(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status == http.StatusTooManyRequests || ae.Status >= 500
	}
	return err != nil && !errors.Is(err, context.Canceled)
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return "https://api.sarvam.ai"
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func or(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (c *Client) do(req *http.Request, out any) error {
	req.Header.Set("api-subscription-key", c.Key)
	resp, err := c.http().Do(req)
	if err != nil {
		return err // net/http errors carry the URL, not headers, so the key can't leak
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		ae := &APIError{Status: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
		var e struct {
			Error struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
			ae.Message, ae.Code = e.Error.Message, e.Error.Code
		}
		return ae
	}
	return json.Unmarshal(body, out)
}

// Transcribe sends one clip (≤ ~30 s; OGG/Opus and WAV are both accepted).
func (c *Client) Transcribe(ctx context.Context, clip []byte, filename string) (speech.Transcript, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		return speech.Transcript{}, err
	}
	fw.Write(clip)
	w.WriteField("model", or(c.STTModel, "saaras:v4"))
	w.WriteField("mode", or(c.STTMode, "codemix"))
	w.WriteField("language_code", "unknown") // auto-detect; also returns language_probability
	if len(c.Keyterms) > 0 {
		kt, _ := json.Marshal(c.Keyterms)
		w.WriteField("keyterms", string(kt))
	}
	if err := w.Close(); err != nil {
		return speech.Transcript{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/speech-to-text", &buf)
	if err != nil {
		return speech.Transcript{}, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	var out struct {
		Transcript   string   `json:"transcript"`
		LanguageCode *string  `json:"language_code"`
		LangProb     *float64 `json:"language_probability"`
	}
	if err := c.do(req, &out); err != nil {
		return speech.Transcript{}, err
	}
	t := speech.Transcript{Text: out.Transcript}
	if out.LanguageCode != nil {
		t.Lang = *out.LanguageCode
	}
	if out.LangProb != nil {
		t.LangProb = *out.LangProb
	}
	return t, nil
}

// MaxChars leaves headroom under the documented 2,500-character limit.
func (c *Client) MaxChars() int { return 2400 }

// SynthesizeWAV returns WAV audio for text in lang (e.g. hi-IN, en-IN).
func (c *Client) SynthesizeWAV(ctx context.Context, text, lang string) ([]byte, error) {
	rate := c.SampleRate
	if rate == 0 {
		rate = 24000
	}
	pace := c.Pace
	if pace == 0 {
		pace = 1.0
	}
	body, _ := json.Marshal(map[string]any{
		"text":                 text,
		"language_code":        or(lang, "hi-IN"),
		"model":                or(c.TTSModel, "bulbul:v4-flash"),
		"speaker":              or(c.Speaker, "simran_enhi_customer"),
		"pace":                 pace,
		"speech_sample_rate":   rate,
		"output_audio_codec":   "wav",
		"enable_preprocessing": true, // numbers, dates and English words read naturally
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/text-to-speech", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var out struct {
		Audios []string `json:"audios"`
	}
	if err := c.do(req, &out); err != nil {
		return nil, err
	}
	if len(out.Audios) == 0 {
		return nil, errors.New("sarvam: text-to-speech returned no audio")
	}
	return base64.StdEncoding.DecodeString(out.Audios[0])
}
