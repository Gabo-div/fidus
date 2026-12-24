package integrations

import (
	"regexp"
	"slices"
	"strings"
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

// unseen are characters that are neither control nor format ones, and break a line or show as nothing: the line
// and paragraph separators, the combining grapheme joiner, the Hangul fillers and the blank braille pattern.
const unseen = "\u2028\u2029\u034f\u115f\u1160\u3164\uffa0\u2800"

// misleading reports control or format characters, such as bidi overrides and zero-width ones, the unseen ones,
// and whatever else is hidden, which could make the approval screen show something other than what the text says.
func misleading(s string) bool {
	_, found := hidden(s)
	return found || strings.ContainsAny(s, unseen) || strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf) })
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

// Same ignores the order of commands and capabilities; anything else is a change the owner must see.
func (m Manifest) Same(o Manifest) bool {
	byName := func(a, b Command) int { return strings.Compare(a.Name, b.Name) }
	return m.Description == o.Description &&
		slices.Equal(slices.SortedFunc(slices.Values(m.Commands), byName), slices.SortedFunc(slices.Values(o.Commands), byName)) &&
		slices.Equal(slices.Sorted(slices.Values(m.Capabilities)), slices.Sorted(slices.Values(o.Capabilities)))
}

// adds reports whether m has a command or a capability that approved lacks.
func (m Manifest) adds(approved Manifest) bool {
	return slices.ContainsFunc(m.Capabilities, func(c Capability) bool { return !slices.Contains(approved.Capabilities, c) }) ||
		slices.ContainsFunc(m.Commands, func(c Command) bool {
			return !slices.ContainsFunc(approved.Commands, func(a Command) bool { return a.Name == c.Name })
		})
}
