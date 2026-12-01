// Package webhook is the bot's HTTP side in production (M8): Telegram and GitHub post
// to it through Caddy, which terminates HTTPS.
//
//   - POST <TelegramPath>: a Telegram update. The X-Telegram-Bot-Api-Secret-Token
//     header must equal the secret given to setWebhook. The update goes into the inbox
//     exactly as the long-poller would put it; any error answers 500, so Telegram
//     retries (the inbox dedupes by update_id).
//   - POST /gh: a GitHub App webhook. X-Hub-Signature-256 must be the HMAC-SHA256 of
//     the body with the App's webhook secret. Events are only nudges (the bot re-reads
//     GitHub with its own token), deduplicated by X-GitHub-Delivery.
//   - GET /healthz: 200 while the database answers.
//
// Secrets are compared in constant time and never logged.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/thegamer1907/gopal-v2/bot/internal/ghevents"
)

// MaxBody caps a request body. Telegram updates are small; GitHub payloads can reach
// 25 MB, but the events the bot uses are far below that.
const MaxBody = 8 << 20

type Server struct {
	// Telegram: empty TelegramPath disables the route (the bot long-polls instead).
	TelegramPath   string
	TelegramSecret string
	OnTelegram     func(ctx context.Context, update json.RawMessage) error

	// GitHub: empty GitHubSecret disables the route.
	GitHubSecret string
	OnGitHub     func(event, delivery string)

	Health func(ctx context.Context) error
	Log    *slog.Logger

	mu    sync.Mutex
	seen  map[string]bool
	order []string
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	if s.TelegramPath != "" {
		mux.HandleFunc("POST "+s.TelegramPath, s.telegram)
	}
	if s.GitHubSecret != "" {
		mux.HandleFunc("POST /gh", s.github)
	}
	return mux
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if s.Health != nil {
		if err := s.Health(r.Context()); err != nil {
			s.Log.Error("health check failed", "err", err)
			http.Error(w, "unhealthy", http.StatusServiceUnavailable)
			return
		}
	}
	io.WriteString(w, "ok\n")
}

func (s *Server) telegram(w http.ResponseWriter, r *http.Request) {
	if !equal(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"), s.TelegramSecret) {
		s.Log.Warn("telegram webhook: bad or missing secret token", "remote", r.RemoteAddr)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
	if err != nil || len(body) > MaxBody {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !json.Valid(body) {
		// Not retried: a malformed body won't become valid.
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := s.OnTelegram(r.Context(), json.RawMessage(body)); err != nil {
		s.Log.Error("telegram webhook: storing update failed; Telegram will retry", "err", err)
		http.Error(w, "retry", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) github(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
	if err != nil || len(body) > MaxBody {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !ValidGitHubSignature(s.GitHubSecret, body, r.Header.Get("X-Hub-Signature-256")) {
		s.Log.Warn("github webhook: bad or missing signature", "remote", r.RemoteAddr)
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	event, delivery := r.Header.Get("X-GitHub-Event"), r.Header.Get("X-GitHub-Delivery")
	if ghevents.Relevant[event] && s.firstTime(delivery) {
		s.Log.Debug("github event", "event", event, "delivery", delivery)
		if s.OnGitHub != nil {
			s.OnGitHub(event, delivery)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// firstTime remembers the last 500 delivery ids; GitHub redeliveries are nudges we
// already acted on. An empty id is never treated as a duplicate.
func (s *Server) firstTime(delivery string) bool {
	if delivery == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if s.seen[delivery] {
		return false
	}
	s.seen[delivery] = true
	s.order = append(s.order, delivery)
	if len(s.order) > 500 {
		delete(s.seen, s.order[0])
		s.order = s.order[1:]
	}
	return true
}

// ValidGitHubSignature checks "sha256=<hex HMAC-SHA256(secret, body)>".
func ValidGitHubSignature(secret string, body []byte, header string) bool {
	got, ok := strings.CutPrefix(header, "sha256=")
	if !ok || secret == "" {
		return false
	}
	sig, err := hex.DecodeString(got)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(sig, mac.Sum(nil))
}

func equal(a, b string) bool {
	return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// TelegramPath is the route Telegram posts to: /tg/ plus a value derived from the
// secret, so the URL isn't guessable and needs no extra setting.
func TelegramPath(secret string) string {
	sum := sha256.Sum256([]byte("gopal-bot telegram path:" + secret))
	return "/tg/" + hex.EncodeToString(sum[:10])
}
