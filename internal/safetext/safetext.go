// Package safetext makes text from outside evic safe to print to a
// terminal. An event's type, a broker's error and a contract's message
// are whatever their sender chose, and a terminal obeys escape
// sequences wherever they come from: one can clear the screen, forge a
// line of output or, on some terminals, write to the clipboard.
package safetext

import (
	"strings"
	"unicode"
)

// Text replaces every control character in s with the Unicode
// replacement character: the C0 and C1 controls (ESC and CSI among
// them), DEL, and the characters that reorder or hide text. Newlines
// and tabs go too: what is printed stays on the line it was given.
func Text(s string) string {
	if strings.IndexFunc(s, unsafe) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if unsafe(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// Lines is Text for a message that may run over several lines: newlines
// and tabs are kept.
func Lines(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unsafe(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

func unsafe(r rune) bool {
	switch {
	case unicode.IsControl(r): // C0, DEL and C1
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069: // bidirectional overrides and isolates
		return true
	case r == 0x200E, r == 0x200F, r == 0x061C, r == 0x2028, r == 0x2029: // marks and separators
		return true
	}
	return false
}
