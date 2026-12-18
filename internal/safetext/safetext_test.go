package safetext

import (
	"strings"
	"testing"
	"unicode"
)

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"PaymentSettled":             "PaymentSettled",
		"café ✓ 日本":                  "café ✓ 日本",
		"x\x1b[2J\x1b]52;c;aGk=\x07": "x\ufffd[2J\ufffd]52;c;aGk=\ufffd",
		"a\rb\nevic: forged":         "a\ufffdb\ufffdevic: forged",
		"csi\u009b31m":               "csi\ufffd31m",
		"abc\u202egnp.exe":           "abc\ufffdgnp.exe",
		"del\x7f":                    "del\ufffd",
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Lines("one\n\ttwo\x1b[0m"); got != "one\n\ttwo\ufffd[0m" {
		t.Errorf("Lines: %q", got)
	}
}

func FuzzText(f *testing.F) {
	f.Add("x\x1b[2J")
	f.Fuzz(func(t *testing.T, s string) {
		if i := strings.IndexFunc(Text(s), unicode.IsControl); i >= 0 {
			t.Errorf("a control character is left in %q", Text(s))
		}
	})
}
