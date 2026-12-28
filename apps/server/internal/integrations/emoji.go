package integrations

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// The parts an emoji is made of.
const (
	maxEmoji    = 64 // bytes
	joiner      = '\u200d'
	asEmoji     = '\ufe0f' // shows the sign before it as a picture
	keycap      = '\u20e3'
	blackFlag   = '\U0001f3f4' // tags after it name a region's flag
	firstTag    = '\U000e0020'
	lastTag     = '\U000e007e'
	endTag      = '\U000e007f'
	firstTone   = '\U0001f3fb'
	lastTone    = '\U0001f3ff'
	firstLetter = '\U0001f1e6' // two of these letters are a country's flag
	lastLetter  = '\U0001f1ff'
)

// oneEmoji says whether s reads as a single emoji. A reaction is shown to other people as the owner's, so it
// must not be a way to write to them.
func oneEmoji(s string) bool {
	if len(s) > maxEmoji || !utf8.ValidString(s) {
		return false
	}
	r := []rune(s)
	letter := func(c rune) bool { return c >= firstLetter && c <= lastLetter }
	switch {
	case len(r) == 0:
		return false
	case strings.ContainsRune("0123456789#*", r[0]):
		rest := string(r[1:])
		return rest == string(keycap) || rest == string([]rune{asEmoji, keycap})
	case len(r) == 2 && letter(r[0]) && letter(r[1]):
		return true
	}
	// Otherwise pictures joined into one, each with its way of showing.
	i := 0
	next := func(from, to rune) bool {
		if i < len(r) && r[i] >= from && r[i] <= to {
			i++
			return true
		}
		return false
	}
	for {
		if i == len(r) || !picture(r[i]) {
			return false
		}
		i++
		if r[i-1] == blackFlag && next(firstTag, lastTag) {
			for next(firstTag, lastTag) {
			}
			if !next(endTag, endTag) {
				return false
			}
		} else {
			next(asEmoji, asEmoji)
			next(firstTone, lastTone)
		}
		if i == len(r) {
			return true
		}
		if !next(joiner, joiner) {
			return false
		}
	}
}

// picture says whether r can be drawn as an emoji and is no letter.
func picture(r rune) bool {
	switch {
	case strings.ContainsRune("©®‼⁉〰〽", r):
		return true
	// The letters in circles and squares that are emoji.
	case strings.ContainsRune("Ⓜ🅰🅱🅾🅿🆎", r) || (r >= '\U0001f191' && r <= '\U0001f19a'):
		return true
	// The rest of them spell words, as the regional letters do on their own.
	case (r >= '\u249c' && r <= '\u24e9') || (r >= '\U0001f100' && r <= '\U0001f1ad') || (r >= firstLetter && r <= lastLetter):
		return false
	// Braille spells, and of the signs in squares only these are emoji.
	case r >= '\u2800' && r <= '\u28ff':
		return false
	case r >= '\U0001f200' && r <= '\U0001f2ff':
		return strings.ContainsRune("🈁🈂🈚🈯🈲🈳🈴🈵🈶🈷🈸🈹🈺🉐🉑", r)
	// By its place, so that one newer than Go's tables is not turned away.
	case r >= '\U0001f000' && r <= '\U0001faff':
		return true
	}
	return r >= '\u2190' && r <= '\u2bff' && unicode.In(r, unicode.So, unicode.Sm)
}
