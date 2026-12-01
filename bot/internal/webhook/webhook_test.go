package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	tgSecret = "tg_secret-ABCdef0123456789abcdef0123456789"
	ghSecret = "gh-webhook-secret-0123456789"
)

type rec struct {
	updates []string
	events  []string
	tgErr   error
	health  error
}

func server(r *rec) *Server {
	return &Server{
		TelegramPath:   TelegramPath(tgSecret),
		TelegramSecret: tgSecret,
		OnTelegram: func(_ context.Context, u json.RawMessage) error {
			if r.tgErr != nil {
				return r.tgErr
			}
			r.updates = append(r.updates, string(u))
			return nil
		},
		GitHubSecret: ghSecret,
		OnGitHub:     func(event, delivery string) { r.events = append(r.events, event+":"+delivery) },
		Health:       func(context.Context) error { return r.health },
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func do(t *testing.T, h http.Handler, method, path, body string, hdr map[string]string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code
}

func sign(secret, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func TestTelegramSecretToken(t *testing.T) {
	r := &rec{}
	h := server(r).Handler()
	path := TelegramPath(tgSecret)
	upd := `{"update_id":7,"message":{"text":"hi"}}`
	cases := []struct {
		name   string
		path   string
		header map[string]string
		body   string
		want   int
	}{
		{"good", path, map[string]string{"X-Telegram-Bot-Api-Secret-Token": tgSecret}, upd, 200},
		{"missing secret", path, nil, upd, 403},
		{"wrong secret", path, map[string]string{"X-Telegram-Bot-Api-Secret-Token": tgSecret + "x"}, upd, 403},
		{"wrong path", "/tg/guess", map[string]string{"X-Telegram-Bot-Api-Secret-Token": tgSecret}, upd, 404},
		{"bad json", path, map[string]string{"X-Telegram-Bot-Api-Secret-Token": tgSecret}, `{"update_id":`, 400},
	}
	for _, c := range cases {
		if got := do(t, h, "POST", c.path, c.body, c.header); got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
	if len(r.updates) != 1 || r.updates[0] != upd {
		t.Fatalf("stored %q", r.updates)
	}
	// GET on the update route isn't allowed.
	if got := do(t, h, "GET", path, "", map[string]string{"X-Telegram-Bot-Api-Secret-Token": tgSecret}); got != 405 {
		t.Fatalf("GET: %d", got)
	}
}

// A failure to store answers 500, so Telegram retries the update.
func TestTelegramStoreErrorIsRetried(t *testing.T) {
	r := &rec{tgErr: errors.New("disk full")}
	got := do(t, server(r).Handler(), "POST", TelegramPath(tgSecret), `{"update_id":1}`,
		map[string]string{"X-Telegram-Bot-Api-Secret-Token": tgSecret})
	if got != 500 {
		t.Fatalf("status %d", got)
	}
}

func TestGitHubSignature(t *testing.T) {
	r := &rec{}
	h := server(r).Handler()
	body := `{"action":"opened"}`
	hdr := func(sig, delivery string) map[string]string {
		m := map[string]string{"X-GitHub-Event": "pull_request", "X-GitHub-Delivery": delivery}
		if sig != "" {
			m["X-Hub-Signature-256"] = sig
		}
		return m
	}
	cases := []struct {
		name string
		hdr  map[string]string
		want int
	}{
		{"good", hdr(sign(ghSecret, body), "d1"), 204},
		{"redelivery", hdr(sign(ghSecret, body), "d1"), 204},
		{"missing", hdr("", "d2"), 401},
		{"wrong secret", hdr(sign("other", body), "d3"), 401},
		{"not hex", hdr("sha256=zz", "d4"), 401},
		{"sha1 style", hdr("sha1="+strings.Repeat("0", 40), "d5"), 401},
	}
	for _, c := range cases {
		if got := do(t, h, "POST", "/gh", body, c.hdr); got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
	// A tampered body fails even with a once-valid signature.
	if got := do(t, h, "POST", "/gh", body+" ", hdr(sign(ghSecret, body), "d6")); got != 401 {
		t.Errorf("tampered body: %d", got)
	}
	// Signed but irrelevant event: accepted, no nudge.
	other := map[string]string{"X-GitHub-Event": "star", "X-GitHub-Delivery": "d7", "X-Hub-Signature-256": sign(ghSecret, body)}
	if got := do(t, h, "POST", "/gh", body, other); got != 204 {
		t.Errorf("irrelevant: %d", got)
	}
	if strings.Join(r.events, ",") != "pull_request:d1" {
		t.Fatalf("nudges %v", r.events)
	}
}

func TestRoutesOffWithoutSecrets(t *testing.T) {
	s := server(&rec{})
	s.TelegramPath, s.GitHubSecret = "", ""
	h := s.Handler()
	if got := do(t, h, "POST", "/gh", "{}", nil); got != 404 {
		t.Fatalf("/gh without secret: %d", got)
	}
	if got := do(t, h, "POST", TelegramPath(tgSecret), "{}", nil); got != 404 {
		t.Fatalf("telegram route in polling mode: %d", got)
	}
	if !ValidGitHubSignature(ghSecret, []byte("x"), sign(ghSecret, "x")) || ValidGitHubSignature("", []byte("x"), sign("", "x")) {
		t.Fatal("an empty secret must never validate")
	}
}

func TestHealth(t *testing.T) {
	r := &rec{}
	h := server(r).Handler()
	if got := do(t, h, "GET", "/healthz", "", nil); got != 200 {
		t.Fatalf("healthy: %d", got)
	}
	r.health = errors.New("db gone")
	if got := do(t, h, "GET", "/healthz", "", nil); got != 503 {
		t.Fatalf("unhealthy: %d", got)
	}
}

func TestTelegramPathIsStableAndSecretDependent(t *testing.T) {
	p := TelegramPath(tgSecret)
	if p != TelegramPath(tgSecret) || p == TelegramPath(tgSecret+"x") || !strings.HasPrefix(p, "/tg/") || len(p) != 24 || strings.Contains(p, tgSecret) {
		t.Fatalf("path %q", p)
	}
}
