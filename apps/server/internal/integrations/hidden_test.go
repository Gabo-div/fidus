package integrations

import (
	"fmt"
	"strings"
	"testing"
)

func TestHidden(t *testing.T) {
	t.Parallel()
	// tagged is a black flag with these tag characters after it, as the flags of regions are written.
	tagged := func(code string) string {
		out := "\U0001F3F4"
		for _, r := range code {
			out += string(r + 0xE0000)
		}
		return out
	}
	for name, c := range map[string]struct {
		text string
		bad  rune // 0 when there is nothing hidden
	}{
		"heart on fire":            {"❤️‍🔥", 0},
		"family":                   {"👨‍👩‍👧‍👦", 0},
		"flag of England":          {tagged("gbeng") + "\U000E007F", 0},
		"Persian":                  {"می\u200cخواهم", 0},
		"Arabic with RLM":          {"مرحبا\u200f!", 0},
		"lines and tabs":           {"a\r\n\tb", 0},
		"two in a row":             {"a\u200e\u00adb\u061c", 0},
		"override":                 {"a\u202eb", 0x202E},
		"embedding":                {"\u202ba", 0x202B},
		"isolate":                  {"\u2066a", 0x2066},
		"bell":                     {"a\a", 0x7},
		"delete":                   {"a\x7f", 0x7F},
		"Khmer between words":      {"ខ្ញុំ\u200bស្រឡាញ់", 0},
		"end of a verse":           {"\u06dd١", 0},
		"three zero width spaces":  {"a\u200b\u200b\u200bb", 0x200B},
		"Mongolian selectors":      {"\u1820\u180b\u180c\u180d", 0x180D},
		"unassigned, unseen":       {"a\ufff0", 0xFFF0},
		"unassigned, past tags":    {"a\U000E0080", 0xE0080},
		"past the supplement":      {"a\U000E01F0", 0xE01F0},
		"unseen Khmer vowel":       {"a\u17b4", 0x17B4},
		"a tag alone":              {"a\U000E0041", 0xE0041},
		"an unassigned tag":        {"\U000E0000", 0xE0000},
		"a flag with no end":       {tagged("gb"), 0xE0067},
		"a flag with seven tags":   {tagged("gbengxx") + "\U000E007F", 0xE0067},
		"a flag with no tags":      {"\U0001F3F4\U000E007F", 0xE007F},
		"supplement selector":      {"a\U000E0100", 0xE0100},
		"Hangul filler":            {"\u115f", 0x115F},
		"another filler":           {"\uffa0", 0xFFA0},
		"three joiners":            {"a\u200d\u200d\u200db", 0x200D},
		"three selectors":          {"a\ufe0f\ufe0f\ufe00", 0xFE00},
		"a run of different kinds": {"a\u200c\ufe0f\u200f", 0x200F},
	} {
		got, found := hidden(c.text)
		if found != (c.bad != 0) || got != c.bad {
			t.Errorf("%s %s: %U, %v", name, fmt.Sprintf("%+q", c.text), got, found)
		}
		// Names and descriptions refuse all of it too.
		if found && !misleading(strings.ReplaceAll(c.text, "\n", "")) {
			t.Errorf("%s: misleading takes it", name)
		}
	}
}
