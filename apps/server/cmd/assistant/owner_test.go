package main

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
)

var now = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

// script answers prompts in order; "<code>" becomes the current code for the key printed so far.
type script struct {
	answers []string
	asked   []string
	out     *bytes.Buffer
}

func (s *script) next(label string) (string, error) {
	s.asked = append(s.asked, label)
	s.out.WriteString(label)
	if len(s.answers) == 0 {
		return "", errors.New("no more answers")
	}
	a := s.answers[0]
	s.answers = s.answers[1:]
	if a == "<code>" {
		m := regexp.MustCompile(`key: ([A-Z2-7]+)`).FindStringSubmatch(s.out.String())
		a, _ = totp.GenerateCode(m[1], now)
	}
	return a, nil
}

func (s *script) Ask(label string) (string, error)    { return s.next(label) }
func (s *script) Secret(label string) (string, error) { return s.next(label) }

type store struct {
	saved    bool
	username string
	existing string
}

func (s *store) Owner(context.Context) (string, bool, error) {
	return s.existing, s.existing != "", nil
}

func (s *store) SaveOwner(_ context.Context, username, _ string, _ auth.Enrollment) error {
	s.saved, s.username = true, username
	return nil
}

func run(answers ...string) (*script, *store, error) {
	return runWith(&store{}, answers...)
}

func runWith(st *store, answers ...string) (*script, *store, error) {
	out := &bytes.Buffer{}
	p := &script{answers: answers, out: out}
	err := enroll(context.Background(), p, out, st, func() time.Time { return now })
	return p, st, err
}

func TestTheRulesComeFirstAndAShortPasswordIsCaughtBeforeRepeating(t *testing.T) {
	p, st, err := run("gabo", "short", "correct horse battery", "correct horse battery", "<code>")
	if err != nil || !st.saved || st.username != "gabo" {
		t.Fatalf("err %v saved %+v", err, st)
	}
	out := p.out.String()
	if strings.Index(out, auth.PasswordRules) > strings.Index(out, "Password: ") {
		t.Fatalf("the rules are shown before the first password prompt:\n%s", out)
	}
	if got := strings.Join(p.asked, "|"); !strings.Contains(got, "Password: |Password: |Repeat password: ") {
		t.Fatalf("a short password is asked again before any repeat: %s", got)
	}
	if !strings.Contains(out, "at least 12") {
		t.Fatalf("it says why:\n%s", out)
	}
}

func TestMismatchedPasswordsStartOver(t *testing.T) {
	p, st, err := run("gabo", "correct horse battery", "another horse battery", "correct horse battery", "correct horse battery", "<code>")
	if err != nil || !st.saved {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(p.out.String(), "do not match") {
		t.Fatalf("output:\n%s", p.out)
	}
}

func TestTheQRCodeIsShownAndTheCodeIsCheckedBeforeSaving(t *testing.T) {
	p, st, err := run("gabo", "correct horse battery", "correct horse battery", "123", "<code>")
	if err != nil || !st.saved {
		t.Fatalf("err %v", err)
	}
	out := p.out.String()
	if !strings.ContainsAny(out, "█▀▄") {
		t.Fatalf("a QR code is drawn:\n%s", out)
	}
	if !strings.Contains(out, "not right") {
		t.Fatalf("a wrong code is explained:\n%s", out)
	}
}

func TestNothingIsSavedAfterThreeWrongCodes(t *testing.T) {
	_, st, err := run("gabo", "correct horse battery", "correct horse battery", "000000", "111111", "222222")
	if err == nil || st.saved {
		t.Fatalf("err %v saved %v", err, st.saved)
	}
}

func TestABlankUsernameIsAskedAgain(t *testing.T) {
	p, st, err := run("  ", "gabo", "correct horse battery", "correct horse battery", "<code>")
	if err != nil || st.username != "gabo" || p.asked[1] != "Username: " {
		t.Fatalf("err %v asked %v", err, p.asked)
	}
}

func TestAnExistingAccountIsAlwaysWarnedAbout(t *testing.T) {
	p, st, err := runWith(&store{existing: "gabo"}, "", "")
	if err == nil || st.saved {
		t.Fatalf("without a yes nothing changes: err %v saved %v", err, st.saved)
	}
	out := p.out.String()
	if !strings.Contains(out, "already") || !strings.Contains(out, "gabo") || strings.Contains(out, "Username: ") {
		t.Fatalf("the warning comes before anything else:\n%s", out)
	}

	p, st, err = runWith(&store{existing: "gabo"}, "yes", "gabo2", "correct horse battery", "correct horse battery", "<code>")
	if err != nil || !st.saved || st.username != "gabo2" {
		t.Fatalf("confirmed: err %v %+v\n%s", err, st, p.out)
	}
}

func TestANewDatabaseIsNotWarnedAbout(t *testing.T) {
	p, _, err := run("gabo", "correct horse battery", "correct horse battery", "<code>")
	if err != nil || strings.Contains(p.out.String(), "already") {
		t.Fatalf("err %v\n%s", err, p.out)
	}
}
