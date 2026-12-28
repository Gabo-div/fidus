package integrations

import (
	"fmt"
	"unicode"
)

// hidden gives the first character of s that nobody would see, so that whoever approves s could not have read all
// of it. Only what writing and emoji need passes: the joiners and marks of direction, zero width spaces (Khmer has
// them between words), soft hyphens and variation selectors, two in a row at most, and the tags that spell the flag
// of a region.
func hidden(s string) (rune, bool) {
	runes := []rune(s)
	row := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\n' || r == '\r' || r == '\t':
		case r >= 0x200B && r <= 0x200F || r == 0x061C || r == 0x00AD || r >= 0xFE00 && r <= 0xFE0F ||
			r >= 0x180B && r <= 0x180D || r == 0x180F:
			if row++; row > 2 {
				return r, true
			}
			continue
		// Format characters that are drawn around the digits after them.
		case unicode.Is(unicode.Prepended_Concatenation_Mark, r):
		case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point), r >= 0xE0000 && r <= 0xE0FFF:
			return r, true
		case r == 0x1F3F4:
			i += flagTags(runes[i+1:])
		}
		row = 0
	}
	return 0, false
}

// flagTags is how many of rest spell the flag that began before them: one to six tags and the tag that ends them.
func flagTags(rest []rune) int {
	n := 0
	for n < len(rest) && rest[n] >= 0xE0020 && rest[n] < 0xE007F {
		n++
	}
	if n < 1 || n > 6 || n == len(rest) || rest[n] != 0xE007F {
		return 0
	}
	return n + 1
}

// unseenText refuses a message that holds r, which hidden found.
func unseenText(r rune) error {
	return InputError{fmt.Sprintf("The text has a character nobody can see (%U), so it cannot be shown for approval", r)}
}
