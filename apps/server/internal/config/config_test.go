package config

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

var validKey = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))

func TestDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":8080" || c.DataDir != "/data" || !c.SecureCookies || len(c.SecretKey) != 32 {
		t.Fatalf("got %+v", c)
	}
}

func TestOverrides(t *testing.T) {
	c, err := Load(env(map[string]string{
		"ASSISTANT_SECRET_KEY":       validKey,
		"ASSISTANT_ADDR":             "127.0.0.1:9000",
		"ASSISTANT_DATA_DIR":         "/tmp/x",
		"ASSISTANT_INSECURE_COOKIES": "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != "127.0.0.1:9000" || c.DataDir != "/tmp/x" || c.SecureCookies {
		t.Fatalf("got %+v", c)
	}
}

func TestSecretKeyIsRequiredAndChecked(t *testing.T) {
	for name, value := range map[string]string{
		"missing":   "",
		"not b64":   "%%%",
		"too short": base64.StdEncoding.EncodeToString([]byte("short")),
	} {
		if _, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": value})); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestErrorDoesNotEchoTheKey(t *testing.T) {
	bad := base64.StdEncoding.EncodeToString([]byte("a-secret-but-short"))
	_, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": bad}))
	if err == nil || strings.Contains(err.Error(), bad) {
		t.Fatalf("error %v", err)
	}
}

func TestBadBoolean(t *testing.T) {
	if _, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_INSECURE_COOKIES": "maybe"})); err == nil {
		t.Fatal("accepted a bad boolean")
	}
}

func TestTimezone(t *testing.T) {
	c, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey}))
	if err != nil || c.Location != time.UTC {
		t.Fatalf("default: %v %v", c.Location, err)
	}
	c, err = Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_TIMEZONE": "America/Caracas"}))
	if err != nil || c.Location.String() != "America/Caracas" {
		t.Fatalf("caracas: %v %v", c.Location, err)
	}
	if _, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_TIMEZONE": "Mars/Base"})); err == nil {
		t.Fatal("an unknown timezone must fail")
	}
}

func TestConnectorSettings(t *testing.T) {
	c, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey}))
	if err != nil || c.SyncInterval != 10*time.Minute || c.GoogleEnabled() {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	c, err = Load(env(map[string]string{
		"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_PUBLIC_URL": "https://fidus.example/", "ASSISTANT_SYNC_MINUTES": "3",
		"GOOGLE_CLIENT_ID": "id", "GOOGLE_CLIENT_SECRET": "secret",
	}))
	if err != nil || !c.GoogleEnabled() || c.PublicURL != "https://fidus.example" || c.SyncInterval != 3*time.Minute {
		t.Fatalf("set: %+v %v", c, err)
	}
	for _, bad := range []map[string]string{
		{"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_SYNC_MINUTES": "0"},
		{"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_PUBLIC_URL": "fidus.example"},
	} {
		if _, err := Load(env(bad)); err == nil {
			t.Errorf("%v must fail", bad)
		}
	}
	if c, _ := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey, "GOOGLE_CLIENT_ID": "id", "GOOGLE_CLIENT_SECRET": "s"})); c.GoogleEnabled() {
		t.Fatal("google sign-in needs the public URL for its callback")
	}
}

func TestTelegramSettings(t *testing.T) {
	c, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey}))
	if err != nil || c.TelegramEnabled() {
		t.Fatalf("off by default: %+v %v", c, err)
	}
	c, err = Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey, "TELEGRAM_APP_ID": "12345", "TELEGRAM_APP_HASH": "abc"}))
	if err != nil || !c.TelegramEnabled() || c.TelegramAppID != 12345 || c.TelegramAppHash != "abc" {
		t.Fatalf("set: %+v %v", c, err)
	}
	for _, bad := range []map[string]string{
		{"ASSISTANT_SECRET_KEY": validKey, "TELEGRAM_APP_ID": "abc", "TELEGRAM_APP_HASH": "h"},
		{"ASSISTANT_SECRET_KEY": validKey, "TELEGRAM_APP_ID": "12345"},
		{"ASSISTANT_SECRET_KEY": validKey, "TELEGRAM_APP_HASH": "h"},
	} {
		if _, err := Load(env(bad)); err == nil {
			t.Errorf("%v must fail", bad)
		}
	}
}

func TestTheImageSaysWhereItsProgramsAre(t *testing.T) {
	c, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey}))
	if err != nil || c.VoiceDir != "" || c.ClaudeRunner != "" || c.ClaudeModel != "haiku" {
		t.Fatalf("both are off outside the image: %+v %v", c, err)
	}
	c, err = Load(env(map[string]string{
		"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_VOICE_DIR": "/voice", "ASSISTANT_CLAUDE_RUNNER": "/claude/server.mjs", "CLAUDE_MODEL": "sonnet",
	}))
	if err != nil || c.VoiceDir != "/voice" || c.ClaudeRunner != "/claude/server.mjs" || c.ClaudeModel != "sonnet" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestIntegrationsSwitch(t *testing.T) {
	for value, on := range map[string]bool{"": false, "true": true} {
		c, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_INTEGRATIONS": value}))
		if err != nil || c.Integrations != on {
			t.Errorf("%q: %v %v", value, c.Integrations, err)
		}
	}
	_, err := Load(env(map[string]string{"ASSISTANT_SECRET_KEY": validKey, "ASSISTANT_INTEGRATIONS": "maybe"}))
	if err == nil || !strings.Contains(err.Error(), "ASSISTANT_INTEGRATIONS") {
		t.Errorf("maybe: %v", err)
	}
}
