// Command gopal-bot runs the Telegram assistant: long-polling, allowlist, and (M2)
// Claude answering questions about gopal-v2 from its docs.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/appdocs"
	"github.com/thegamer1907/gopal-v2/bot/internal/config"
	"github.com/thegamer1907/gopal-v2/bot/internal/ghevents"
	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/media"
	"github.com/thegamer1907/gopal-v2/bot/internal/runner"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech/audio"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech/sarvam"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
	"github.com/thegamer1907/gopal-v2/bot/internal/webhook"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gopal-bot:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.FromOS()
	if err != nil {
		return fmt.Errorf("config:\n%w", err)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbPath := filepath.Join(cfg.DataDir, "bot.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("open store %s: %w", dbPath, err)
	}
	defer st.Close()

	tg := telegram.NewClient(cfg.TelegramAPIBase, cfg.TelegramToken)
	if cfg.TelegramMode == "polling" {
		// Long-polling and webhooks are mutually exclusive; make sure no webhook is set.
		initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = tg.DeleteWebhook(initCtx)
		cancel()
		if err != nil {
			return fmt.Errorf("telegram deleteWebhook: %w", err)
		}
	}

	docs := startAppDocs(ctx, log, cfg)

	ag := &agent.Agent{
		LLM:           agent.SDKClient{C: anthropic.NewClient(option.WithAPIKey(cfg.AnthropicKey))},
		Docs:          docs.Load,
		Model:         cfg.Model,
		MaxIterations: cfg.MaxIterations,
		Log:           log,
	}

	log.Info("gopal-bot starting", "telegram", cfg.TelegramMode, "github_webhook", cfg.GitHubWebhookSecret != "", "db", dbPath, "model", cfg.Model,
		"client_id", cfg.ClientID, "admin_id", cfg.AdminID)
	r := &runner.Runner{
		Store:           st,
		Roles:           runner.Roles{cfg.ClientID: "client", cfg.AdminID: "admin"},
		Updater:         tg,
		Sender:          tg,
		Agent:           ag,
		Voice:           voiceService(log, cfg),
		Log:             log,
		Retryable:       telegram.Retryable,
		MaxVoiceSeconds: cfg.VoiceMaxSeconds,
		VoiceRetryable:  sarvam.Retryable,
		Media:           media.Preparer{},
		MediaDir:        filepath.Join(cfg.DataDir, "media"),
	}
	gh, err := githubClient(log, cfg)
	if err != nil {
		return err
	}
	r.ReconcileEvery = cfg.ReconcileEvery
	r.AppLogin = cfg.GitHubAppLogin
	if gh != nil {
		r.GitHub = gh
		if cfg.GitHubEventsURL != "" {
			l := &ghevents.Listener{URL: cfg.GitHubEventsURL, Log: log, OnEvent: func(event, _ string) { r.Nudge() }}
			go l.Run(ctx)
		} else {
			log.Info("no GITHUB_EVENTS_URL: checking GitHub every", "interval", cfg.ReconcileEvery.String())
		}
	}
	if cfg.Webhooks() {
		if err := startWebhooks(ctx, log, cfg, st, r, tg); err != nil {
			return err
		}
	}
	r.Run(ctx)
	log.Info("gopal-bot stopped")
	return nil
}

// startWebhooks serves Telegram and GitHub webhooks (M8) behind Caddy, then, in webhook
// mode, points Telegram at it. The server is listening before setWebhook, so the first
// deliveries find it; anything earlier is retried by Telegram.
func startWebhooks(ctx context.Context, log *slog.Logger, cfg config.Config, st *store.Store, r *runner.Runner, tg *telegram.Client) error {
	ws := &webhook.Server{
		GitHubSecret: cfg.GitHubWebhookSecret,
		OnGitHub:     func(string, string) { r.Nudge() },
		Health:       st.Ping,
		Log:          log,
	}
	if cfg.TelegramMode == "webhook" {
		ws.TelegramPath = webhook.TelegramPath(cfg.TelegramWebhookSecret)
		ws.TelegramSecret = cfg.TelegramWebhookSecret
		ws.OnTelegram = r.AcceptUpdate
		r.NoPolling = true
	}
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("webhook server: %w", err)
	}
	srv := &http.Server{Handler: ws.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Error("webhook server stopped", "err", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Info("webhook server listening", "addr", cfg.ListenAddr, "telegram", ws.TelegramPath != "", "github", ws.GitHubSecret != "")
	if cfg.TelegramMode == "webhook" {
		initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := tg.SetWebhook(initCtx, cfg.PublicURL+ws.TelegramPath, cfg.TelegramWebhookSecret); err != nil {
			return fmt.Errorf("telegram setWebhook: %w", err)
		}
		log.Info("telegram webhook set", "host", cfg.PublicURL)
	}
	return nil
}

// githubClient is the App client, or nil (issues off: confirmed specs go to the admin)
// without GITHUB_APP_ID. A configured but unreadable key is a startup error.
func githubClient(log *slog.Logger, cfg config.Config) (*github.Client, error) {
	if cfg.GitHubAppID == "" {
		log.Warn("GitHub issues disabled: GITHUB_APP_ID not set (confirmed specs are sent to the admin instead)")
		return nil, nil
	}
	pemBytes, err := os.ReadFile(cfg.GitHubKeyPath)
	if err != nil {
		return nil, fmt.Errorf("read GitHub App private key: %w", err)
	}
	key, err := github.ParseKey(pemBytes)
	if err != nil {
		return nil, err
	}
	log.Info("GitHub issues enabled", "app_id", cfg.GitHubAppID, "repo", cfg.GitHubRepo)
	return &github.Client{AppID: cfg.GitHubAppID, Key: key, Repo: cfg.GitHubRepo}, nil
}

// voiceService wires Sarvam + ffmpeg, or returns nil (voice off) without a key.
func voiceService(log *slog.Logger, cfg config.Config) *speech.Service {
	if cfg.SarvamKey == "" {
		log.Warn("voice disabled: SARVAM_API_KEY not set")
		return nil
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		log.Warn("voice disabled: ffmpeg not found on PATH")
		return nil
	}
	sc := &sarvam.Client{Key: cfg.SarvamKey, STTMode: cfg.STTMode, Keyterms: speech.AppKeyterms,
		TTSModel: cfg.TTSModel, Speaker: cfg.TTSSpeaker}
	log.Info("voice enabled", "stt_mode", cfg.STTMode, "tts_model", cfg.TTSModel, "speaker", cfg.TTSSpeaker)
	return &speech.Service{STT: sc, TTS: sc, Audio: audio.FFmpeg{}}
}

// startAppDocs serves the last downloaded copy of gopal-v2 (if any) and refreshes it
// now and every cfg.AppDocsRefresh. With no copy on disk (first boot) it waits for the
// first download, so early questions aren't answered without docs; with a copy it
// refreshes in the background. A failed refresh keeps the previous copy.
func startAppDocs(ctx context.Context, log *slog.Logger, cfg config.Config) *atomic.Pointer[appdocs.Index] {
	var p atomic.Pointer[appdocs.Index]
	dir := filepath.Join(cfg.DataDir, "appdocs")
	if idx, err := appdocs.Load(filepath.Join(dir, "current")); err == nil {
		p.Store(idx)
		log.Info("app docs loaded from disk", "files", idx.FileCount(), "fetched_at", idx.FetchedAt)
	}
	client := &http.Client{Timeout: 90 * time.Second}
	refresh := func() {
		idx, err := appdocs.Fetch(ctx, client, cfg.AppDocsTarball, dir)
		if err != nil {
			if ctx.Err() == nil {
				log.Warn("app docs refresh failed; keeping previous copy", "err", err, "have_copy", p.Load() != nil)
			}
			return
		}
		p.Store(idx)
		log.Info("app docs refreshed", "files", idx.FileCount())
	}
	firstInBackground := p.Load() != nil
	if !firstInBackground {
		refresh() // bounded by the client timeout; the bot starts either way
	}
	go func() {
		if firstInBackground {
			refresh()
		}
		t := time.NewTicker(cfg.AppDocsRefresh)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				refresh()
			}
		}
	}()
	return &p
}
