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
