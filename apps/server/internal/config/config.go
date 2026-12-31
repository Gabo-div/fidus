package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr          string
	DataDir       string
	SecretKey     []byte
	SecureCookies bool
	// Location is the owner's timezone; daily stats are bucketed by its calendar days.
	Location *time.Location
	// PublicURL is the address the owner's browser uses, needed for OAuth callbacks.
	PublicURL          string
	GoogleClientID     string
	GoogleClientSecret string
	SyncInterval       time.Duration
	// TelegramAppID and TelegramAppHash identify this app to Telegram (my.telegram.org → API development tools).
	TelegramAppID   int
	TelegramAppHash string
	// VoiceDir holds the program that transcribes voice notes and its models; empty leaves them untranscribed.
	VoiceDir string
	// ClaudeRunner is the script that runs Claude Code for the agents that use it; empty when it runs elsewhere.
	ClaudeRunner string
	// ClaudeModel is the model of a Claude Code agent that names none.
	ClaudeModel string
	// Integrations lets outside programs use the sources, at /integrations/v1.
	Integrations bool
}

func (c Config) GoogleEnabled() bool {
	return c.PublicURL != "" && c.GoogleClientID != "" && c.GoogleClientSecret != ""
}

func (c Config) TelegramEnabled() bool {
	return c.TelegramAppID != 0 && c.TelegramAppHash != ""
}

func Load(getenv func(string) string) (Config, error) {
	c := Config{
		Addr:          or(getenv("ASSISTANT_ADDR"), ":8080"),
		DataDir:       or(getenv("ASSISTANT_DATA_DIR"), "/data"),
		SecureCookies: true,
	}
	if raw := getenv("ASSISTANT_INSECURE_COOKIES"); raw != "" {
		insecure, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("ASSISTANT_INSECURE_COOKIES must be true or false")
		}
		c.SecureCookies = !insecure
	}

	if raw := getenv("ASSISTANT_INTEGRATIONS"); raw != "" {
		on, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, errors.New("ASSISTANT_INTEGRATIONS must be true or false")
		}
		c.Integrations = on
	}

	loc, err := time.LoadLocation(or(getenv("ASSISTANT_TIMEZONE"), "UTC"))
	if err != nil {
		return Config{}, fmt.Errorf("ASSISTANT_TIMEZONE must be an IANA zone such as America/Caracas")
	}
	c.Location = loc

	c.PublicURL = strings.TrimRight(getenv("ASSISTANT_PUBLIC_URL"), "/")
	if c.PublicURL != "" && !strings.HasPrefix(c.PublicURL, "https://") && !strings.HasPrefix(c.PublicURL, "http://") {
		return Config{}, errors.New("ASSISTANT_PUBLIC_URL must start with https:// or http://")
	}
	c.GoogleClientID, c.GoogleClientSecret = getenv("GOOGLE_CLIENT_ID"), getenv("GOOGLE_CLIENT_SECRET")
	if id, hash := getenv("TELEGRAM_APP_ID"), getenv("TELEGRAM_APP_HASH"); id != "" || hash != "" {
		appID, err := strconv.Atoi(id)
		if err != nil || appID <= 0 || hash == "" {
			return Config{}, errors.New("TELEGRAM_APP_ID (a number) and TELEGRAM_APP_HASH must be set together")
		}
		c.TelegramAppID, c.TelegramAppHash = appID, hash
	}
	c.VoiceDir, c.ClaudeRunner = getenv("ASSISTANT_VOICE_DIR"), getenv("ASSISTANT_CLAUDE_RUNNER")
	c.ClaudeModel = or(getenv("CLAUDE_MODEL"), "haiku")
	c.SyncInterval = 10 * time.Minute
	if raw := getenv("ASSISTANT_SYNC_MINUTES"); raw != "" {
		minutes, err := strconv.Atoi(raw)
		if err != nil || minutes < 1 {
			return Config{}, errors.New("ASSISTANT_SYNC_MINUTES must be a whole number of minutes, at least 1")
		}
		c.SyncInterval = time.Duration(minutes) * time.Minute
	}

	raw := getenv("ASSISTANT_SECRET_KEY")
	if raw == "" {
		return Config{}, errors.New("ASSISTANT_SECRET_KEY is required (32 random bytes, base64; generate one with: openssl rand -base64 32)")
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		key, err = base64.RawURLEncoding.DecodeString(raw)
	}
	if err != nil || len(key) != 32 {
		return Config{}, errors.New("ASSISTANT_SECRET_KEY must be 32 bytes encoded as base64")
	}
	c.SecretKey = key
	return c, nil
}

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
