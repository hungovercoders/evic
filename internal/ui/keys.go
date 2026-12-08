package ui

import (
	"io"
	"time"
	"unicode/utf8"
)

// KeyType names the keys the UI reacts to. Anything printable arrives
// as KeyRune with the rune set.
type KeyType int

// Key types.
const (
	KeyRune KeyType = iota
	KeyEnter
	KeyEsc
	KeyTab
	KeyBackspace
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDown
	KeyCtrlC
	KeyCtrlU
)

// Key is one decoded keypress.
type Key struct {
	Type KeyType
	Rune rune
}

var keyNames = map[KeyType]string{
	KeyEnter: "enter", KeyEsc: "esc", KeyTab: "tab", KeyBackspace: "backspace",
	KeyUp: "up", KeyDown: "down", KeyHome: "home", KeyEnd: "end",
	KeyPgUp: "pgup", KeyPgDown: "pgdown", KeyCtrlC: "ctrl+c", KeyCtrlU: "ctrl+u",
}

// String is the name used in key bindings: "j", "enter", "ctrl+c", "up".
func (k Key) String() string {
	if k.Type == KeyRune {
		return string(k.Rune)
	}
	return keyNames[k.Type]
}

// ParseKey turns a binding name into a keypress. Anything that is not
// a name is taken as the literal rune, so "/" and "G" work as written.
func ParseKey(name string) Key {
	for t, n := range keyNames {
		if n == name {
			return Key{Type: t}
		}
	}
	r, _ := utf8.DecodeRuneInString(name)
	return Key{Type: KeyRune, Rune: r}
}

var controls = map[byte]KeyType{
	0x03: KeyCtrlC, 0x15: KeyCtrlU, '\r': KeyEnter, '\n': KeyEnter, '\t': KeyTab, 0x08: KeyBackspace, 0x7f: KeyBackspace,
}

// decodeKey decodes the first key in b. It returns the key, how many
// bytes it consumed, and false when those bytes are not a key the UI
// knows. Nothing consumed means b does not hold a whole key yet.
func decodeKey(b []byte) (Key, int, bool) {
	if len(b) == 0 {
		return Key{}, 0, false
	}
	if t, ok := controls[b[0]]; ok {
		return Key{Type: t}, 1, true
	}
	if b[0] == 0x1b {
		return decodeEscape(b)
	}
	if b[0] < 0x20 {
		return Key{}, 1, false // a control character with no binding
	}
	r, size := utf8.DecodeRune(b)
	if r == utf8.RuneError && size <= 1 {
		if len(b) < utf8.UTFMax {
			return Key{}, 0, false // a rune split across reads
		}
		return Key{}, 1, false
	}
	return Key{Type: KeyRune, Rune: r}, size, true
}

var (
	finals = map[byte]KeyType{'A': KeyUp, 'B': KeyDown, 'H': KeyHome, 'F': KeyEnd}
	tildes = map[string]KeyType{"1": KeyHome, "7": KeyHome, "4": KeyEnd, "8": KeyEnd, "5": KeyPgUp, "6": KeyPgDown}
)

// decodeEscape decodes an escape sequence. One that is not complete
// yet consumes nothing: readKeys waits briefly for the rest, and takes
// an ESC that never grows as the escape key.
func decodeEscape(b []byte) (Key, int, bool) {
	if len(b) == 1 {
		return Key{}, 0, false
	}
	if b[1] != '[' && b[1] != 'O' {
		if b[1] >= 0x20 && b[1] <= 0x7e {
			return Key{}, 2, false // Alt and a key: not a binding
		}
		return Key{Type: KeyEsc}, 1, true
	}
	for i := 2; i < len(b); i++ {
		if b[i] < 0x40 || b[i] > 0x7e {
			continue
		}
		if t, ok := finals[b[i]]; ok && i == 2 {
			return Key{Type: t}, 3, true
		}
		if t, ok := tildes[string(b[2:i])]; ok && b[i] == '~' {
			return Key{Type: t}, i + 1, true
		}
		return Key{}, i + 1, false // a sequence the UI has no use for
	}
	return Key{}, 0, false
}

// escapeGrace is how long readKeys waits for the rest of an escape
// sequence before deciding the ESC was the escape key.
const escapeGrace = 50 * time.Millisecond

// readKeys decodes keys from r until it fails or done closes, sending
// them to keys. Reads happen on a goroutine of their own so a sequence
// split across reads can be completed, while a lone ESC still arrives
// promptly.
func readKeys(r io.Reader, keys chan<- Key, done <-chan struct{}) {
	chunks := make(chan []byte, 8)
	go func() {
		defer close(chunks)
		buf := make([]byte, 256)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				select {
				case chunks <- append([]byte(nil), buf[:n]...):
				case <-done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	var pending []byte
	for {
		var grace <-chan time.Time
		if len(pending) > 0 {
			grace = time.After(escapeGrace)
		}
		force := false
		select {
		case b, open := <-chunks:
			if !open {
				emit(&pending, true, keys, done)
				return
			}
			pending = append(pending, b...)
		case <-grace:
			force = true
		case <-done:
			return
		}
		if !emit(&pending, force, keys, done) {
			return
		}
	}
}

// emit sends every whole key in pending. With force, a sequence that
// never completed is the escape key. It reports whether to keep going.
func emit(pending *[]byte, force bool, keys chan<- Key, done <-chan struct{}) bool {
	for len(*pending) > 0 {
		k, used, ok := decodeKey(*pending)
		if used == 0 {
			if !force {
				return true
			}
			k, used, ok = Key{Type: KeyEsc}, 1, true
		}
		*pending = (*pending)[used:]
		if !ok {
			continue
		}
		select {
		case keys <- k:
		case <-done:
			return false
		}
	}
	return true
}
