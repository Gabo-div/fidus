package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func tokenSetup(t *testing.T) (*Tokens, *sql.DB, *testutil.Clock) {
	t.Helper()
	db := testutil.DB(t)
	clock := testutil.NewClock()
	return NewTokens(db, clock.Now), db, clock
}

func addAgent(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES ('Work', 'openai', 'http://x', 'm', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestCreateReturnsTheSecretOnce(t *testing.T) {
	tokens, db, clock := tokenSetup(t)
	ctx := context.Background()
	tok, secret, err := tokens.Create(ctx, "  Claude Code ", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Name != "Claude Code" || tok.ProviderID != nil || tok.LastUsedAt != nil || !tok.CreatedAt.Equal(clock.Now()) {
		t.Fatalf("token = %+v", tok)
	}
	if !strings.HasPrefix(secret, TokenPrefix) || len(secret) != len(TokenPrefix)+43 {
		t.Fatalf("secret %q", secret)
	}
	var hash []byte
	var name string
	if err := db.QueryRow(`SELECT token_hash, name FROM mcp_tokens WHERE id = ?`, tok.ID).Scan(&hash, &name); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(secret))
	if !bytes.Equal(hash, sum[:]) {
		t.Error("stored hash is not the secret's SHA-256")
	}
	if strings.Contains(string(hash), secret) || strings.Contains(name, secret) {
		t.Error("the secret is stored")
	}
	_, again, err := tokens.Create(ctx, "Other", nil)
	if err != nil {
		t.Fatal(err)
	}
	if again == secret {
		t.Error("two tokens share a secret")
	}
}

func TestVerify(t *testing.T) {
	tokens, _, _ := tokenSetup(t)
	ctx := context.Background()
	tok, secret, err := tokens.Create(ctx, "Claude Code", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tokens.Verify(ctx, secret)
	if err != nil || got.ID != tok.ID || got.Name != "Claude Code" {
		t.Fatalf("Verify = %+v, %v", got, err)
	}
	for _, bad := range []string{TokenPrefix + "wrong", "", strings.TrimPrefix(secret, TokenPrefix)} {
		if _, err := tokens.Verify(ctx, bad); !errors.Is(err, ErrNoToken) {
			t.Errorf("Verify(%q) = %v, want ErrNoToken", bad, err)
		}
	}
	if err := tokens.Revoke(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Verify(ctx, secret); !errors.Is(err, ErrNoToken) {
		t.Errorf("revoked token: %v", err)
	}
	if err := tokens.Revoke(ctx, tok.ID); !errors.Is(err, ErrNoToken) {
		t.Errorf("second revoke: %v", err)
	}
}

func TestLastUsedMovesOncePerMinute(t *testing.T) {
	tokens, _, clock := tokenSetup(t)
	ctx := context.Background()
	_, secret, err := tokens.Create(ctx, "Claude Code", nil)
	if err != nil {
		t.Fatal(err)
	}
	lastUsed := func() time.Time {
		t.Helper()
		list, err := tokens.List(ctx)
		if err != nil || len(list) != 1 || list[0].LastUsedAt == nil {
			t.Fatalf("List = %+v, %v", list, err)
		}
		return *list[0].LastUsedAt
	}
	first := clock.Now()
	if _, err := tokens.Verify(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(first) {
		t.Fatalf("last used %v, want %v", got, first)
	}
	clock.Advance(59 * time.Second)
	if _, err := tokens.Verify(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(first) {
		t.Fatalf("moved after 59s: %v", got)
	}
	clock.Advance(time.Second)
	if _, err := tokens.Verify(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(first.Add(time.Minute)) {
		t.Fatalf("after a minute: %v", got)
	}
}

func TestCreateLimits(t *testing.T) {
	tokens, _, _ := tokenSetup(t)
	ctx := context.Background()
	for _, name := range []string{"", "   ", strings.Repeat("a", 61)} {
		if _, _, err := tokens.Create(ctx, name, nil); !errors.Is(err, ErrTokenName) {
			t.Errorf("Create(%q) = %v, want ErrTokenName", name, err)
		}
	}
	if _, _, err := tokens.Create(ctx, strings.Repeat("ñ", 60), nil); err != nil {
		t.Errorf("60 characters: %v", err)
	}
	missing := int64(999)
	if _, _, err := tokens.Create(ctx, "x", &missing); !errors.Is(err, ErrNoAgent) {
		t.Errorf("missing agent: %v", err)
	}
	var last Token
	for i := 1; i < MaxTokens; i++ {
		tok, _, err := tokens.Create(ctx, "t", nil)
		if err != nil {
			t.Fatal(err)
		}
		last = tok
	}
	if _, _, err := tokens.Create(ctx, "one too many", nil); !errors.Is(err, ErrTooManyTokens) {
		t.Fatalf("21st token: %v", err)
	}
	if err := tokens.Revoke(ctx, last.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tokens.Create(ctx, "fits again", nil); err != nil {
		t.Fatalf("after a revoke: %v", err)
	}
}

func TestSaveOwnerDeletesEveryToken(t *testing.T) {
	svc, clock, _ := setup(t)
	tokens := NewTokens(svc.db, clock.Now)
	ctx := context.Background()
	_, secret, err := tokens.Create(ctx, "Claude Code", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetOwner(ctx, "owner", password); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Verify(ctx, secret); !errors.Is(err, ErrNoToken) {
		t.Errorf("token survived a new owner: %v", err)
	}
	if list, err := tokens.List(ctx); err != nil || len(list) != 0 {
		t.Errorf("List = %+v, %v", list, err)
	}
}

func TestDeletingAnAgentDeletesItsLaneTokens(t *testing.T) {
	tokens, db, _ := tokenSetup(t)
	ctx := context.Background()
	agent := addAgent(t, db)
	lane, _, err := tokens.Create(ctx, "Lane", &agent)
	if err != nil {
		t.Fatal(err)
	}
	if lane.ProviderID == nil || *lane.ProviderID != agent {
		t.Fatalf("lane token %+v", lane)
	}
	all, _, err := tokens.Create(ctx, "Everything", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM ai_providers WHERE id = ?`, agent); err != nil {
		t.Fatal(err)
	}
	list, err := tokens.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID != all.ID {
		t.Fatalf("List = %+v, %v", list, err)
	}
}

func TestListIsNewestFirst(t *testing.T) {
	tokens, _, clock := tokenSetup(t)
	ctx := context.Background()
	old, _, _ := tokens.Create(ctx, "Old", nil)
	clock.Advance(time.Hour)
	recent, _, _ := tokens.Create(ctx, "New", nil)
	list, err := tokens.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != recent.ID || list[1].ID != old.ID {
		t.Fatalf("List = %+v, %v", list, err)
	}
}

func addSourceChat(t *testing.T, db *sql.DB, kind string, providerID *int64, ref, chatKind string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO sources (name, kind, enabled, status, provider_id, filter_mode, created_at, updated_at) VALUES (?, ?, 1, 'connected', ?, 'all', 0, 0)`,
		"src-"+kind, kind, providerID)
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := res.LastInsertId()
	if ref != "" {
		if _, err := db.Exec(`INSERT INTO source_chats (source_id, ref, name, kind, selected) VALUES (?, ?, 'Chat', ?, 1)`, sid, ref, chatKind); err != nil {
			t.Fatal(err)
		}
	}
	return sid
}

func TestWritePermissionsValidationAndRoundTrip(t *testing.T) {
	tokens, db, _ := tokenSetup(t)
	ctx := context.Background()
	work := addAgent(t, db)
	otherRes, err := db.Exec(`INSERT INTO ai_providers (name, kind, base_url, model, created_at, updated_at) VALUES ('Personal', 'openai', 'http://y', 'm', 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	personal, _ := otherRes.LastInsertId()

	waWork := addSourceChat(t, db, "whatsapp", &work, "584141234567@s.whatsapp.net", "person")
	if _, err := db.Exec(`INSERT INTO source_chats (source_id, ref, name, kind, selected) VALUES (?, '123@newsletter', 'News', 'channel', 1)`, waWork); err != nil {
		t.Fatal(err)
	}
	tgPersonal := addSourceChat(t, db, "telegram", &personal, "user:42", "person")
	gmailSrc := addSourceChat(t, db, "gmail", &work, "inbox", "group")

	// Rejects write chats when no write permission is enabled.
	if _, _, err := tokens.CreateWithOptions(ctx, "Bad", TokenOptions{
		WriteChats: []WriteChatInput{{SourceID: waWork, ChatRef: "584141234567@s.whatsapp.net"}},
	}); !errors.Is(err, ErrWriteNotEnabled) {
		t.Errorf("write chats without flag = %v, want ErrWriteNotEnabled", err)
	}

	// Rejects enabling write access with an empty allowlist.
	if _, _, err := tokens.CreateWithOptions(ctx, "EmptyWA", TokenOptions{AllowWhatsAppSend: true}); !errors.Is(err, ErrWriteChatsRequired) {
		t.Errorf("empty WA allowlist = %v, want ErrWriteChatsRequired", err)
	}
	if _, _, err := tokens.CreateWithOptions(ctx, "EmptyTG", TokenOptions{AllowTelegramSend: true}); !errors.Is(err, ErrWriteChatsRequired) {
		t.Errorf("empty TG allowlist = %v, want ErrWriteChatsRequired", err)
	}

	// Rejects unknown chat refs, non-messaging sources, newsletters, platform mismatches, and out-of-lane sources.
	for name, opts := range map[string]TokenOptions{
		"unknown ref": {
			AllowWhatsAppSend: true,
			WriteChats:        []WriteChatInput{{SourceID: waWork, ChatRef: "999@s.whatsapp.net"}},
		},
		"gmail source": {
			AllowWhatsAppSend: true,
			WriteChats:        []WriteChatInput{{SourceID: gmailSrc, ChatRef: "inbox"}},
		},
		"whatsapp newsletter": {
			AllowWhatsAppSend: true,
			WriteChats:        []WriteChatInput{{SourceID: waWork, ChatRef: "123@newsletter"}},
		},
		"platform mismatch": {
			AllowWhatsAppSend: true,
			WriteChats:        []WriteChatInput{{SourceID: tgPersonal, ChatRef: "user:42"}},
		},
		"outside lane": {
			ProviderID:        &work,
			AllowTelegramSend: true,
			WriteChats:        []WriteChatInput{{SourceID: tgPersonal, ChatRef: "user:42"}},
		},
	} {
		_, _, err := tokens.CreateWithOptions(ctx, name, opts)
		if name == "outside lane" {
			if !errors.Is(err, ErrWriteChatOutsideLane) {
				t.Errorf("%s: got %v, want ErrWriteChatOutsideLane", name, err)
			}
		} else if !errors.Is(err, ErrInvalidWriteChat) {
			t.Errorf("%s: got %v, want ErrInvalidWriteChat", name, err)
		}
	}

	// Valid creation deduplicates allowlist entries and round-trips through Verify and List.
	created, secret, err := tokens.CreateWithOptions(ctx, "Sender", TokenOptions{
		AllowWhatsAppSend: true,
		AllowTelegramSend: true,
		WriteChats: []WriteChatInput{
			{SourceID: waWork, ChatRef: "584141234567@s.whatsapp.net"},
			{SourceID: waWork, ChatRef: " 584141234567@s.whatsapp.net "},
			{SourceID: tgPersonal, ChatRef: "user:42"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !created.AllowWhatsAppSend || !created.AllowTelegramSend || !created.CanSend() || len(created.WriteChats) != 2 {
		t.Fatalf("created = %+v", created)
	}
	verified, err := tokens.Verify(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	if !verified.AllowWhatsAppSend || !verified.AllowTelegramSend || len(verified.WriteChats) != 2 {
		t.Fatalf("verified = %+v", verified)
	}
	list, err := tokens.List(ctx)
	if err != nil || len(list) != 1 || len(list[0].WriteChats) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
}
