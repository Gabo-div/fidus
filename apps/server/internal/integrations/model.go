// Package integrations lets outside programs use the owner's sources within what the owner grants them.
package integrations

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Capability is one thing an integration may ask to do.
type Capability string

const (
	EventsCommands Capability = "events.commands"
	EventsMine     Capability = "events.mine"
	EventsMessages Capability = "events.messages"
	MediaRead      Capability = "media.read"
	HistoryRead    Capability = "history.read"
	SendReply      Capability = "send.reply"
	SendStart      Capability = "send.start"
	SendMedia      Capability = "send.media"
	React          Capability = "react"
	OwnEdit        Capability = "own.edit"
	IdentityRead   Capability = "identity.read"
)

var capabilities = []Capability{
	EventsCommands, EventsMine, EventsMessages, MediaRead, HistoryRead,
	SendReply, SendStart, SendMedia, React, OwnEdit, IdentityRead,
}

type Command struct {
	Name string `json:"name"`
	Help string `json:"help"`
}

// Manifest is what a program says it is and what it asks for.
type Manifest struct {
	Description  string       `json:"description"`
	Commands     []Command    `json:"commands"`
	Capabilities []Capability `json:"capabilities"`
}

const (
	maxDescription = 500
	maxCommands    = 20
	maxHelp        = 120
)

var commandName = regexp.MustCompile(`^[!/#.][a-z][a-z0-9_+-]{0,31}$`)

// ManifestError is why a manifest is refused, shown to the owner as written.
type ManifestError struct{ Msg string }

func (e ManifestError) Error() string { return e.Msg }

func refuse(format string, args ...any) error {
	return ManifestError{Msg: fmt.Sprintf(format, args...)}
}

// misleading reports control or format characters, such as bidi overrides and zero-width ones, which
// could make the approval screen show something other than what the text says.
func misleading(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf) })
}

func (m Manifest) Validate() error {
	if misleading(strings.ReplaceAll(m.Description, "\n", "")) {
		return refuse("The description has control or invisible characters")
	}
	if utf8.RuneCountInString(m.Description) > maxDescription {
		return refuse("The description is longer than %d characters", maxDescription)
	}
	if len(m.Commands) > maxCommands {
		return refuse("There are more than %d commands", maxCommands)
	}
	names := map[string]bool{}
	for _, c := range m.Commands {
		if !commandName.MatchString(c.Name) {
			return refuse("The command %q must be !, /, # or . followed by a lowercase letter and up to 31 of a-z, 0-9, _, + or -", c.Name)
		}
		if names[c.Name] {
			return refuse("The command %q is listed twice", c.Name)
		}
		names[c.Name] = true
		if utf8.RuneCountInString(c.Help) > maxHelp {
			return refuse("The help of %q is longer than %d characters", c.Name, maxHelp)
		}
		if misleading(c.Help) {
			return refuse("The help of %q has control or invisible characters", c.Name)
		}
	}
	if len(m.Capabilities) == 0 {
		return refuse("It asks for no capabilities")
	}
	asked := map[Capability]bool{}
	for _, c := range m.Capabilities {
		if !slices.Contains(capabilities, c) {
			return refuse("Unknown capability %q", c)
		}
		if asked[c] {
			return refuse("The capability %q is listed twice", c)
		}
		asked[c] = true
	}
	if (len(m.Commands) > 0) != asked[EventsCommands] {
		return refuse("Commands and the capability %q go together", EventsCommands)
	}
	return nil
}

// same ignores the order of commands and capabilities; anything else is a change the owner must see.
func (m Manifest) same(o Manifest) bool {
	byName := func(a, b Command) int { return strings.Compare(a.Name, b.Name) }
	return m.Description == o.Description &&
		slices.Equal(slices.SortedFunc(slices.Values(m.Commands), byName), slices.SortedFunc(slices.Values(o.Commands), byName)) &&
		slices.Equal(slices.Sorted(slices.Values(m.Capabilities)), slices.Sorted(slices.Values(o.Capabilities)))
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
