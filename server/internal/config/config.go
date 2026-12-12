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
}

func (c Config) GoogleEnabled() bool {
	return c.PublicURL != "" && c.GoogleClientID != "" && c.GoogleClientSecret != ""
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
