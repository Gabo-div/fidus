package auth

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

const password = "correct horse battery"

func setup(t *testing.T) (*Service, *testutil.Clock, string) {
	t.Helper()
	box, err := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	clock := testutil.NewClock()
	svc := NewService(testutil.DB(t), box, clock.Now)
	enrollment, err := svc.SetOwner(context.Background(), "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	return svc, clock, enrollment.Secret
}

func code(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, err := totp.GenerateCode(secret, at)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestHashAndVerifyPassword(t *testing.T) {
	encoded, err := HashPassword("hunter2hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$") {
		t.Fatalf("unexpected encoding %q", encoded)
	}
	if ok, _ := VerifyPassword("hunter2hunter2", encoded); !ok {
		t.Error("right password rejected")
	}
	if ok, _ := VerifyPassword("hunter3hunter3", encoded); ok {
		t.Error("wrong password accepted")
	}
	again, _ := HashPassword("hunter2hunter2")
	if again == encoded {
		t.Error("hash is not salted")
	}
}

func TestSetOwnerRejectsShortPassword(t *testing.T) {
	svc, _, _ := setup(t)
	if _, err := svc.SetOwner(context.Background(), "owner", "short"); err == nil {
		t.Fatal("accepted a short password")
	}
}

func TestEnrollmentURLNamesTheAccount(t *testing.T) {
	box, _ := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	svc := NewService(testutil.DB(t), box, testutil.NewClock().Now)
	e, err := svc.SetOwner(context.Background(), "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(e.URL, "otpauth://totp/") || !strings.Contains(e.URL, "owner") || e.Secret == "" {
		t.Fatalf("bad enrollment %+v", e)
	}
}

func TestLoginNeedsPasswordAndCode(t *testing.T) {
	svc, clock, secret := setup(t)
	ctx := context.Background()

	cases := map[string][3]string{
		"wrong password": {"owner", "wrong password!!", code(t, secret, clock.Now())},
		"wrong user":     {"someone", password, code(t, secret, clock.Now())},
		"wrong code":     {"owner", password, "000000"},
		"stale code":     {"owner", password, code(t, secret, clock.Now().Add(-5*time.Minute))},
		"empty code":     {"owner", password, ""},
	}
	for name, c := range cases {
		if _, err := svc.Login(ctx, c[0], c[1], c[2]); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	token, err := svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	if err != nil || token == "" {
		t.Fatalf("valid login failed: %v", err)
	}
	session, err := svc.Authenticate(ctx, token)
	if err != nil || session.Username != "owner" {
		t.Fatalf("authenticate: %+v %v", session, err)
	}
}

func TestCodeCannotBeReplayed(t *testing.T) {
	svc, clock, secret := setup(t)
	ctx := context.Background()
	c := code(t, secret, clock.Now())
	if _, err := svc.Login(ctx, "owner", password, c); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Login(ctx, "owner", password, c); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("replayed code accepted: %v", err)
	}
	clock.Advance(30 * time.Second)
	if _, err := svc.Login(ctx, "owner", password, code(t, secret, clock.Now())); err != nil {
		t.Fatalf("next code rejected: %v", err)
	}
}

func TestSessionExpiresWhenIdleAndAtMaxAge(t *testing.T) {
	svc, clock, secret := setup(t)
	ctx := context.Background()

	token, _ := svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	clock.Advance(SessionIdle + time.Minute)
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("idle session still valid: %v", err)
	}

	clock.Advance(time.Minute)
	token, _ = svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	for elapsed := time.Duration(0); elapsed < SessionMax-SessionIdle/2; elapsed += SessionIdle / 2 {
		clock.Advance(SessionIdle / 2)
		if _, err := svc.Authenticate(ctx, token); err != nil {
			t.Fatalf("active session dropped after %v: %v", elapsed, err)
		}
	}
	clock.Advance(SessionIdle / 2)
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("session outlived max age: %v", err)
	}
}

func TestLogoutAndOwnerResetEndSessions(t *testing.T) {
	svc, clock, secret := setup(t)
	ctx := context.Background()

	token, _ := svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	if err := svc.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatal("session survived logout")
	}

	clock.Advance(30 * time.Second)
	token, _ = svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	if _, err := svc.SetOwner(ctx, "owner", "another long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatal("session survived owner reset")
	}
}

func TestUnknownTokenIsRejected(t *testing.T) {
	svc, _, _ := setup(t)
	for _, token := range []string{"", "nope", strings.Repeat("a", 43)} {
		if _, err := svc.Authenticate(context.Background(), token); !errors.Is(err, ErrNoSession) {
			t.Errorf("%q: got %v", token, err)
		}
	}
}

func TestLimiterBlocksBurstsAndRefills(t *testing.T) {
	clock := testutil.NewClock()
	l := NewLimiter(5, time.Minute, clock.Now)
	for i := 0; i < 5; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("attempt %d blocked", i+1)
		}
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("sixth attempt allowed")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("another address was blocked")
	}
	clock.Advance(time.Minute / 5)
	if !l.Allow("1.2.3.4") {
		t.Fatal("did not refill")
	}
}

func TestASessionKeyIsActiveOnlyWhileItsSessionIs(t *testing.T) {
	svc, clock, secret := setup(t)
	ctx := context.Background()

	token, _ := svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	key := SessionKey(token)
	if key == "" || strings.Contains(key, token) || !svc.Active(ctx, key) {
		t.Fatalf("key %q for a live session", key)
	}
	if svc.Active(ctx, SessionKey("another")) || svc.Active(ctx, "") {
		t.Fatal("an unknown key is not active")
	}
	svc.Logout(ctx, token)
	if svc.Active(ctx, key) {
		t.Fatal("active after logout")
	}

	clock.Advance(30 * time.Second)
	token, _ = svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	key = SessionKey(token)
	clock.Advance(SessionIdle + time.Minute)
	if svc.Active(ctx, key) {
		t.Fatal("active after it went idle")
	}

	token, _ = svc.Login(ctx, "owner", password, code(t, secret, clock.Now()))
	key = SessionKey(token)
	svc.SetOwner(ctx, "owner", "another long password")
	if svc.Active(ctx, key) {
		t.Fatal("active after the owner was replaced")
	}
}

func TestASignInCheckedAgainstAReplacedOwnerOpensNoSession(t *testing.T) {
	svc, clock, secret := setup(t)
	ctx := context.Background()
	generation, err := svc.check(ctx, "owner", password, code(t, secret, clock.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetOwner(ctx, "owner", "another long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.createSession(ctx, generation); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("a session for the replaced owner: %v", err)
	}
	var n int
	svc.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d sessions", n)
	}
}
