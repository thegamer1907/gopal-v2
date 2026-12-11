// Package config loads the bot's settings from environment variables. Secrets come only
// from env (see bot/CLAUDE.md). Load fails fast with every problem listed at once.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	TelegramToken   string // secret: never log
	TelegramAPIBase string // https://api.telegram.org; overridden in tests
	ClientID        int64  // Telegram user ID of the client (Dad)
	AdminID         int64  // Telegram user ID of the admin (Harshit)
	DataDir         string // SQLite DB and media live here (a Docker volume in containers)
	LogLevel        slog.Level

	AnthropicKey   string // secret: never log
	Model          string // Claude model for every LLM call (D3, revised 2026-11-29: Sonnet 5.5)
	MaxIterations  int    // model calls per inbound message
	AppDocsTarball string // gopal-v2 source tarball the agent answers from
	AppDocsRefresh time.Duration

	// Voice (M3). Empty SarvamKey disables voice: voice notes get a "type it" reply.
	SarvamKey       string // secret: never log
	STTMode         string // Sarvam saaras mode: codemix (default) | transcribe | translit | verbatim
	TTSModel        string // default bulbul:v4-flash
	TTSSpeaker      string // default simran_enhi_customer (model-specific, case-sensitive)
	VoiceMaxSeconds int    // longer voice notes are rejected (default 300)

	// GitHub App (M5). Empty AppID: no issues are created; confirmed specs go to the admin.
	GitHubAppID    string
	GitHubKeyPath  string // PEM file of the App's private key (secret)
	GitHubRepo     string // owner/name, default thegamer1907/gopal-v2
	GitHubAppLogin string // the App's bot login; only its comments can carry Claude's plan
	// GitHubEventsURL is a smee.io channel relaying the App's webhooks (M6). Optional:
	// without it the bot still checks GitHub every ReconcileEvery.
	GitHubEventsURL string
	ReconcileEvery  time.Duration

	// Webhooks (M8). TelegramMode "polling" (default; dev on a laptop) or "webhook"
	// (prod: Telegram posts to PublicURL + webhook.TelegramPath). A GitHubWebhookSecret
	// turns on POST /gh. The HTTP server listens on ListenAddr when either is on.
	TelegramMode          string
	PublicURL             string // https://<host>, no trailing slash
	TelegramWebhookSecret string // secret: never log
	GitHubWebhookSecret   string // secret: never log
	ListenAddr            string
}

// Webhooks reports whether the HTTP server should run.
func (c Config) Webhooks() bool { return c.TelegramMode == "webhook" || c.GitHubWebhookSecret != "" }

const (
	DefaultModel   = "claude-sonnet-5-5"
	DefaultTarball = "https://codeload.github.com/thegamer1907/gopal-v2/tar.gz/refs/heads/main"
)

// Load reads the config from getenv (os.Getenv in production; a map in tests).
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	var perr0 error
	c := Config{
		TelegramToken:   strings.TrimSpace(getenv("TELEGRAM_BOT_TOKEN")),
		TelegramAPIBase: strings.TrimRight(strings.TrimSpace(getenv("TELEGRAM_API_BASE")), "/"),
		DataDir:         strings.TrimSpace(getenv("DATA_DIR")),
		AnthropicKey:    strings.TrimSpace(getenv("ANTHROPIC_API_KEY")),
		Model:           orDefault(getenv("ANTHROPIC_MODEL"), DefaultModel),
		AppDocsTarball:  orDefault(getenv("APPDOCS_TARBALL_URL"), DefaultTarball),
		SarvamKey:       strings.TrimSpace(getenv("SARVAM_API_KEY")),
		STTMode:         orDefault(getenv("SARVAM_STT_MODE"), "codemix"),
		TTSModel:        orDefault(getenv("SARVAM_TTS_MODEL"), "bulbul:v4-flash"),
		TTSSpeaker:      orDefault(getenv("SARVAM_TTS_SPEAKER"), "simran_enhi_customer"),
		GitHubAppID:     strings.TrimSpace(getenv("GITHUB_APP_ID")),
		GitHubKeyPath:   strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY")),
		GitHubRepo:      orDefault(getenv("GITHUB_REPO"), "thegamer1907/gopal-v2"),
		GitHubAppLogin:  orDefault(getenv("GITHUB_APP_LOGIN"), "gopal-v2-bot[bot]"),
		GitHubEventsURL: strings.TrimSpace(getenv("GITHUB_EVENTS_URL")),

		TelegramMode:          orDefault(getenv("TELEGRAM_MODE"), "polling"),
		PublicURL:             strings.TrimRight(strings.TrimSpace(getenv("PUBLIC_URL")), "/"),
		TelegramWebhookSecret: strings.TrimSpace(getenv("TELEGRAM_WEBHOOK_SECRET")),
		GitHubWebhookSecret:   strings.TrimSpace(getenv("GITHUB_WEBHOOK_SECRET")),
		ListenAddr:            orDefault(getenv("LISTEN_ADDR"), ":8080"),
	}
	switch c.TelegramMode {
	case "polling":
	case "webhook":
		if u, err := url.Parse(c.PublicURL); err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") {
			errs = append(errs, errors.New("PUBLIC_URL must be https://<host> (Telegram only posts to HTTPS) when TELEGRAM_MODE=webhook"))
		} else if p := u.Port(); p != "" && p != "443" && p != "80" && p != "88" && p != "8443" {
			errs = append(errs, errors.New("PUBLIC_URL's port must be 443, 80, 88 or 8443 (the only ones Telegram posts to)"))
		}
		// Telegram's secret_token: 1-256 of A-Z a-z 0-9 _ -. We also want it long enough
		// that it can't be guessed.
		if !secretRe.MatchString(c.TelegramWebhookSecret) {
			errs = append(errs, errors.New("TELEGRAM_WEBHOOK_SECRET must be 32 to 256 characters of A-Z, a-z, 0-9, _ and - (e.g. openssl rand -hex 32)"))
		}
	default:
		errs = append(errs, errors.New("TELEGRAM_MODE must be polling or webhook"))
	}
	if c.GitHubWebhookSecret != "" && len(c.GitHubWebhookSecret) < 20 {
		errs = append(errs, errors.New("GITHUB_WEBHOOK_SECRET must be at least 20 characters (e.g. openssl rand -hex 32)"))
	}
	switch c.STTMode {
	case "codemix", "transcribe", "translit", "verbatim":
	default:
		errs = append(errs, errors.New("SARVAM_STT_MODE must be codemix, transcribe, translit or verbatim"))
	}
	if c.VoiceMaxSeconds, perr0 = strconv.Atoi(orDefault(getenv("VOICE_MAX_SECONDS"), "300")); perr0 != nil || c.VoiceMaxSeconds < 10 || c.VoiceMaxSeconds > 1200 {
		errs = append(errs, errors.New("VOICE_MAX_SECONDS must be an integer from 10 to 1200"))
	}
	if c.AnthropicKey == "" {
		errs = append(errs, errors.New("ANTHROPIC_API_KEY is required"))
	}
	var perr error
	if c.GitHubAppID != "" && c.GitHubKeyPath == "" {
		errs = append(errs, errors.New("GITHUB_APP_PRIVATE_KEY (path to the App's .pem) is required with GITHUB_APP_ID"))
	}
	if c.GitHubEventsURL != "" && !strings.HasPrefix(c.GitHubEventsURL, "https://smee.io/") {
		errs = append(errs, errors.New("GITHUB_EVENTS_URL must be a https://smee.io/<channel> URL"))
	}
	if c.ReconcileEvery, perr = time.ParseDuration(orDefault(getenv("GITHUB_CHECK_EVERY"), "2m")); perr != nil || c.ReconcileEvery < 30*time.Second {
		errs = append(errs, errors.New("GITHUB_CHECK_EVERY must be a duration of at least 30s"))
	}
	if strings.Count(c.GitHubRepo, "/") != 1 {
		errs = append(errs, errors.New("GITHUB_REPO must be owner/name"))
	}
	if c.MaxIterations, perr = strconv.Atoi(orDefault(getenv("AGENT_MAX_ITERATIONS"), "8")); perr != nil || c.MaxIterations < 1 || c.MaxIterations > 20 {
		errs = append(errs, errors.New("AGENT_MAX_ITERATIONS must be an integer from 1 to 20"))
	}
	if c.AppDocsRefresh, perr = time.ParseDuration(orDefault(getenv("APPDOCS_REFRESH"), "6h")); perr != nil || c.AppDocsRefresh < time.Minute {
		errs = append(errs, errors.New("APPDOCS_REFRESH must be a duration of at least 1m (e.g. 6h)"))
	}
	if c.TelegramToken == "" {
		errs = append(errs, errors.New("TELEGRAM_BOT_TOKEN is required"))
	}
	if c.TelegramAPIBase == "" {
		c.TelegramAPIBase = "https://api.telegram.org"
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	var err error
	if c.ClientID, err = userID(getenv, "TELEGRAM_CLIENT_ID"); err != nil {
		errs = append(errs, err)
	}
	if c.AdminID, err = userID(getenv, "TELEGRAM_ADMIN_ID"); err != nil {
		errs = append(errs, err)
	}
	if c.ClientID != 0 && c.ClientID == c.AdminID {
		errs = append(errs, errors.New("TELEGRAM_CLIENT_ID and TELEGRAM_ADMIN_ID must be different users"))
	}
	if err := c.LogLevel.UnmarshalText([]byte(orDefault(getenv("LOG_LEVEL"), "INFO"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	return c, errors.Join(errs...)
}

// FromOS is Load with the real environment.
func FromOS() (Config, error) { return Load(os.Getenv) }

func userID(getenv func(string) string, key string) (int64, error) {
	v := strings.TrimSpace(getenv(key))
	if v == "" {
		return 0, fmt.Errorf("%s is required", key)
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer Telegram user ID", key)
	}
	return id, nil
}

var secretRe = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)

func orDefault(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}
