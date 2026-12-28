package integrations

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func report() Manifest {
	return Manifest{
		Commands:     []Command{{Name: "!report", Help: "Weekly report"}},
		Capabilities: []Capability{EventsCommands, SendReply},
	}
}

func commands(names ...string) Manifest {
	m := Manifest{Capabilities: []Capability{EventsCommands}}
	for _, n := range names {
		m.Commands = append(m.Commands, Command{Name: n})
	}
	return m
}

func TestManifestValidate(t *testing.T) {
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("!c%d", i)
	}
	longHelp := report()
	longHelp.Commands[0].Help = strings.Repeat("a", 121)
	longDescription := report()
	longDescription.Description = strings.Repeat("a", 501)
	described := func(text string) Manifest {
		m := report()
		m.Description = text
		return m
	}
	helped := func(text string) Manifest {
		m := report()
		m.Commands[0].Help = text
		return m
	}

	for _, tc := range []struct {
		name  string
		m     Manifest
		valid bool
	}{
		{"example", report(), true},
		{"short and symbol names", commands("!r", "#a+", "/x_1"), true},
		{"no prefix", commands("report"), false},
		{"uppercase", commands("!Report"), false},
		{"space", commands("!a b"), false},
		{"name too long", commands("!" + strings.Repeat("a", 33)), false},
		{"same command twice", commands("!a", "!a"), false},
		{"too many commands", commands(many...), false},
		{"help too long", longHelp, false},
		{"description too long", longDescription, false},
		{"unknown capability", Manifest{Capabilities: []Capability{"send.everything"}}, false},
		{"same capability twice", Manifest{Capabilities: []Capability{SendStart, SendStart}}, false},
		{"commands without events.commands", Manifest{Commands: []Command{{Name: "!a"}}, Capabilities: []Capability{SendReply}}, false},
		{"events.commands without commands", Manifest{Capabilities: []Capability{EventsCommands}}, false},
		{"no capabilities", Manifest{}, false},
		{"description with a newline", described("Reports.\nWeekly."), true},
		{"description with a control character", described("a\x1b[2Kb"), false},
		{"description with a bidi override", described("a\u202eb"), false},
		{"description with a zero-width space", described("a\u200bb"), false},
		{"help with a newline", helped("a\nb"), false},
		{"help with a bidi override", helped("a\u202eb"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.m.Validate()
			if tc.valid {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			var refused ManifestError
			if !errors.As(err, &refused) || refused.Msg == "" {
				t.Fatalf("err = %v, want a ManifestError", err)
			}
		})
	}
}
