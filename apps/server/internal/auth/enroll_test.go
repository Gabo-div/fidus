package auth

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func newService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	box, _ := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	conn := testutil.DB(t)
	return NewService(conn, box, testutil.NewClock().Now), conn
}

func TestPasswordAndUsernameRules(t *testing.T) {
	if err := CheckPassword("short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("short password: %v", err)
	}
	if err := CheckPassword("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if err := CheckUsername("  "); err == nil {
		t.Fatal("a blank username is rejected")
	}
	if !strings.Contains(PasswordRules, "12") {
		t.Fatalf("the rules name the minimum: %q", PasswordRules)
	}
}

func TestAnEnrollmentIsCheckedBeforeItIsSaved(t *testing.T) {
	e, err := NewEnrollment("gabo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.URL, "issuer=Fidus") || !strings.Contains(e.URL, "gabo") {
		t.Fatalf("url %s", e.URL)
	}
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	code, _ := totp.GenerateCode(e.Secret, now)
	if !e.Valid(code, now) || e.Valid("000000", now) {
		t.Fatal("only the app's current code is valid")
	}

	svc, conn := newService(t)
	if err := svc.SaveOwner(context.Background(), "gabo", "correct horse battery", e); err != nil {
		t.Fatal(err)
	}
	var n int
	conn.QueryRow(`SELECT COUNT(*) FROM owner`).Scan(&n)
	if n != 1 {
		t.Fatal("the owner is saved")
	}
	if err := svc.SaveOwner(context.Background(), "gabo", "short", e); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("saving checks the rules too: %v", err)
	}
}

func TestOwnerReportsWhetherTheAccountExists(t *testing.T) {
	svc, _ := newService(t)
	ctx := context.Background()
	if name, ok, err := svc.Owner(ctx); err != nil || ok || name != "" {
		t.Fatalf("fresh database: %q %v %v", name, ok, err)
	}
	svc.SetOwner(ctx, "gabo", "correct horse battery")
	if name, ok, err := svc.Owner(ctx); err != nil || !ok || name != "gabo" {
		t.Fatalf("after setting it: %q %v %v", name, ok, err)
	}
}

func TestReplacingTheOwnerUnlinksEveryOutput(t *testing.T) {
	svc, conn := newService(t)
	ctx := context.Background()
	if _, err := conn.Exec(`INSERT INTO outputs (name, kind, enabled, times, days, status, account, credentials, created_at, updated_at)
		VALUES ('Phone', 'telegram', 1, '["07:00"]', '[1]', 'connected', '@bot', x'00', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	svc.SetOwner(ctx, "gabo", "correct horse battery")
	var enabled int
	var status, code string
	conn.QueryRow(`SELECT enabled, status, link_code FROM outputs`).Scan(&enabled, &status, &code)
	if enabled != 0 || status != "pending" || len(code) < 16 {
		t.Fatalf("enabled %d status %q code %q", enabled, status, code)
	}
}

func TestReplacingTheOwnerSealsTheNewStartCode(t *testing.T) {
	svc, conn := newService(t)
	ctx := context.Background()
	var id int64
	if err := conn.QueryRow(`INSERT INTO outputs (name, kind, enabled, times, days, status, account, credentials, created_at, updated_at)
		VALUES ('Phone', 'telegram', 1, '["07:00"]', '[1]', 'connected', '@bot', x'00', 0, 0) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetOwner(ctx, "gabo", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	var stored string
	conn.QueryRow(`SELECT link_code FROM outputs WHERE id = ?`, id).Scan(&stored)
	code, err := outputs.OpenStartCode(svc.box, id, stored)
	if err != nil || len(code) < 16 || strings.Contains(stored, code) {
		t.Fatalf("code %q stored %q err %v", code, stored, err)
	}
}
