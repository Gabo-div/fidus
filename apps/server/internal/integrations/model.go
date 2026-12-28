// Package integrations lets outside programs use the owner's sources within what the owner grants them.
package integrations

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// ManifestError is why a manifest is refused, shown to the owner as written.
type ManifestError struct{ Msg string }

func (e ManifestError) Error() string { return e.Msg }

func refuse(format string, args ...any) error {
	return ManifestError{Msg: fmt.Sprintf(format, args...)}
}

// Limits is how much an integration may send.
type Limits struct {
	PerMinute, PerDay, PerChatMinute, NewChatsPerHour int
}

func (l Limits) valid() bool {
	within := func(n, lowest, highest int) bool { return n >= lowest && n <= highest }
	return within(l.PerMinute, 1, 60) && within(l.PerDay, 1, 5000) &&
		within(l.PerChatMinute, 1, 30) && within(l.NewChatsPerHour, 0, 20)
}

// raises reports whether any limit of l is higher than in from.
func (l Limits) raises(from Limits) bool {
	return l.PerMinute > from.PerMinute || l.PerDay > from.PerDay ||
		l.PerChatMinute > from.PerChatMinute || l.NewChatsPerHour > from.NewChatsPerHour
}

type Integration struct {
	ID       int64
	Name     string
	Manifest Manifest
	// Pending is a different manifest the program declared, waiting for the owner.
	Pending     *Manifest
	Paused      bool
	PauseReason string
	Limits      Limits
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Entry is one line of the log. It never holds message text.
type Entry struct {
	ID              int64
	At              time.Time
	IntegrationID   *int64
	IntegrationName string
	SourceID        *int64
	ChatRef         string
	ChatName        string
	Action          string
	Result          string
	Reason          string
}

var (
	ErrNotFound  = errors.New("integrations: not found")
	ErrName      = errors.New("integrations: a name has 1 to 60 characters, none of them control or invisible ones")
	ErrTooMany   = errors.New("integrations: too many integrations")
	ErrLimits    = errors.New("integrations: limits out of range")
	ErrNoPending = errors.New("integrations: no change is waiting")
	ErrChanged   = errors.New("integrations: the request changed, look at it again")
)

// match reads text as one of the commands: its name as the first word, in any case, then the arguments.
func match(text string, commands []Command) (name, args string, ok bool) {
	word := strings.TrimSpace(text)
	if i := strings.IndexFunc(word, unicode.IsSpace); i >= 0 {
		word, args = word[:i], strings.TrimSpace(word[i:])
	}
	for _, c := range commands {
		if strings.EqualFold(word, c.Name) {
			return c.Name, args, true
		}
	}
	return "", "", false
}
