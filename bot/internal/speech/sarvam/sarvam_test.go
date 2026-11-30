package sarvam

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranscribeSendsMultipart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/speech-to-text" || r.Header.Get("api-subscription-key") != "k" {
			t.Errorf("path=%s key=%q", r.URL.Path, r.Header.Get("api-subscription-key"))
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		f, h, _ := r.FormFile("file")
		b, _ := io.ReadAll(f)
		got := map[string]string{"file": h.Filename + ":" + string(b), "model": r.FormValue("model"),
			"mode": r.FormValue("mode"), "language_code": r.FormValue("language_code"), "keyterms": r.FormValue("keyterms")}
		want := map[string]string{"file": "voice.ogg:OGG", "model": "saaras:v4", "mode": "codemix",
			"language_code": "unknown", "keyterms": `["Sales Report","GST"]`}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %q, want %q", k, got[k], v)
			}
		}
		io.WriteString(w, `{"request_id":"r","transcript":"Sales Report कैसे निकालें","language_code":"hi-IN","language_probability":0.93}`)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Key: "k", Keyterms: []string{"Sales Report", "GST"}}
	tr, err := c.Transcribe(context.Background(), []byte("OGG"), "voice.ogg")
	if err != nil || tr.Text != "Sales Report कैसे निकालें" || tr.Lang != "hi-IN" || tr.LangProb != 0.93 {
		t.Fatalf("tr=%+v err=%v", tr, err)
	}
}

func TestSynthesizeDecodesBase64WAV(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		for k, v := range map[string]any{"text": "नमस्ते", "language_code": "hi-IN", "model": "bulbul:v4-flash",
			"speaker": "simran_enhi_customer", "output_audio_codec": "wav", "speech_sample_rate": 24000.0} {
			if body[k] != v {
				t.Errorf("%s = %v, want %v", k, body[k], v)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"request_id": "r", "audios": []string{base64.StdEncoding.EncodeToString([]byte("RIFFwav"))}})
	}))
	defer srv.Close()
	wav, err := (&Client{BaseURL: srv.URL, Key: "k"}).SynthesizeWAV(context.Background(), "नमस्ते", "hi-IN")
	if err != nil || string(wav) != "RIFFwav" {
		t.Fatalf("wav=%q err=%v", wav, err)
	}
}

func TestErrorsAndRetryable(t *testing.T) {
	for _, tc := range []struct {
		status    int
		body      string
		retryable bool
	}{
		{429, `{"error":{"message":"Rate limit","code":"rate_limit_exceeded_error"}}`, true},
		{503, `oops`, true},
		{400, `{"error":{"message":"bad audio","code":"invalid_request_error"}}`, false},
		{403, `{"error":{"message":"bad key","code":"invalid_api_key_error"}}`, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		_, err := (&Client{BaseURL: srv.URL, Key: "SECRETKEY"}).SynthesizeWAV(context.Background(), "x", "hi-IN")
		srv.Close()
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != tc.status || Retryable(err) != tc.retryable {
			t.Errorf("%d: err=%v retryable=%v", tc.status, err, Retryable(err))
		}
		if strings.Contains(err.Error(), "SECRETKEY") {
			t.Fatal("key leaked into error")
		}
	}
}
