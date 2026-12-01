package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestLoadRejectsBadAgentSettings(t *testing.T) {
	_, err := Load(env(map[string]string{
		"TELEGRAM_BOT_TOKEN": "t", "TELEGRAM_CLIENT_ID": "1", "TELEGRAM_ADMIN_ID": "2", "ANTHROPIC_API_KEY": "k",
		"AGENT_MAX_ITERATIONS": "0", "APPDOCS_REFRESH": "5s",
	}))
	if err == nil || !strings.Contains(err.Error(), "AGENT_MAX_ITERATIONS") || !strings.Contains(err.Error(), "APPDOCS_REFRESH") {
		t.Fatalf("got %v", err)
	}
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadValid(t *testing.T) {
	c, err := Load(env(map[string]string{
		"TELEGRAM_BOT_TOKEN": "123:abc", "TELEGRAM_CLIENT_ID": "111", "TELEGRAM_ADMIN_ID": "222",
		"LOG_LEVEL": "debug", "ANTHROPIC_API_KEY": "sk-test",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ClientID != 111 || c.AdminID != 222 || c.DataDir != "./data" ||
		c.TelegramAPIBase != "https://api.telegram.org" || c.LogLevel != slog.LevelDebug ||
		c.Model != "claude-sonnet-5-5" || c.MaxIterations != 8 || c.AppDocsRefresh != 6*time.Hour ||
		!strings.Contains(c.AppDocsTarball, "thegamer1907/gopal-v2") {
		t.Fatalf("unexpected config: %+v", c)
	}
}

func TestLoadReportsAllProblems(t *testing.T) {
	_, err := Load(env(map[string]string{"TELEGRAM_CLIENT_ID": "abc"}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"TELEGRAM_BOT_TOKEN", "TELEGRAM_CLIENT_ID must be", "TELEGRAM_ADMIN_ID is required", "ANTHROPIC_API_KEY"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestLoadRejectsSameUser(t *testing.T) {
	_, err := Load(env(map[string]string{
		"TELEGRAM_BOT_TOKEN": "t", "TELEGRAM_CLIENT_ID": "5", "TELEGRAM_ADMIN_ID": "5",
	}))
	if err == nil || !strings.Contains(err.Error(), "different") {
		t.Fatalf("want different-users error, got %v", err)
	}
}

func TestVoiceSettings(t *testing.T) {
	base := map[string]string{"TELEGRAM_BOT_TOKEN": "t", "TELEGRAM_CLIENT_ID": "1", "TELEGRAM_ADMIN_ID": "2", "ANTHROPIC_API_KEY": "k"}
	c, err := Load(env(base))
	if err != nil || c.SarvamKey != "" || c.STTMode != "codemix" || c.TTSModel != "bulbul:v4-flash" ||
		c.TTSSpeaker != "simran_enhi_customer" || c.VoiceMaxSeconds != 300 {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	base["SARVAM_STT_MODE"], base["VOICE_MAX_SECONDS"] = "shout", "5"
	if _, err := Load(env(base)); err == nil || !strings.Contains(err.Error(), "SARVAM_STT_MODE") || !strings.Contains(err.Error(), "VOICE_MAX_SECONDS") {
		t.Fatalf("want validation errors, got %v", err)
	}
}

func base(extra map[string]string) map[string]string {
	m := map[string]string{"TELEGRAM_BOT_TOKEN": "123:abc", "TELEGRAM_CLIENT_ID": "111", "TELEGRAM_ADMIN_ID": "222", "ANTHROPIC_API_KEY": "k"}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

const goodSecret = "0123456789abcdef0123456789abcdef_-AZ"

func TestWebhookConfig(t *testing.T) {
	// Default: polling, no HTTP server.
	c, err := Load(env(base(nil)))
	if err != nil || c.TelegramMode != "polling" || c.Webhooks() || c.ListenAddr != ":8080" {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = Load(env(base(map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "https://1-2-3-4.sslip.io/",
		"TELEGRAM_WEBHOOK_SECRET": goodSecret, "GITHUB_WEBHOOK_SECRET": "abcdefghijklmnopqrstuvwxyz"})))
	if err != nil || !c.Webhooks() || c.PublicURL != "https://1-2-3-4.sslip.io" {
		t.Fatalf("%+v %v", c, err)
	}
	// GitHub alone also runs the server (the dev bot can keep polling Telegram).
	if c, err := Load(env(base(map[string]string{"GITHUB_WEBHOOK_SECRET": "abcdefghijklmnopqrstuvwxyz"}))); err != nil || !c.Webhooks() {
		t.Fatalf("%+v %v", c, err)
	}
	bad := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"TELEGRAM_MODE": "push"}, "TELEGRAM_MODE"},
		{map[string]string{"TELEGRAM_MODE": "webhook", "TELEGRAM_WEBHOOK_SECRET": goodSecret}, "PUBLIC_URL must be https"},
		{map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "http://1-2-3-4.sslip.io", "TELEGRAM_WEBHOOK_SECRET": goodSecret}, "PUBLIC_URL must be https"},
		{map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "https://h.sslip.io/bot", "TELEGRAM_WEBHOOK_SECRET": goodSecret}, "PUBLIC_URL must be https"},
		{map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "https://h.sslip.io:9443", "TELEGRAM_WEBHOOK_SECRET": goodSecret}, "port must be"},
		{map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "https://h.sslip.io"}, "TELEGRAM_WEBHOOK_SECRET"},
		{map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "https://h.sslip.io", "TELEGRAM_WEBHOOK_SECRET": "short"}, "TELEGRAM_WEBHOOK_SECRET"},
		{map[string]string{"TELEGRAM_MODE": "webhook", "PUBLIC_URL": "https://h.sslip.io", "TELEGRAM_WEBHOOK_SECRET": goodSecret + "!"}, "TELEGRAM_WEBHOOK_SECRET"},
		{map[string]string{"GITHUB_WEBHOOK_SECRET": "short"}, "GITHUB_WEBHOOK_SECRET"},
	}
	for _, b := range bad {
		if _, err := Load(env(base(b.env))); err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%v: got %v, want %q", b.env, err, b.want)
		}
	}
}
