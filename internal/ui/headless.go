package ui

import "strings"

// This file drives a model without a terminal: tests use it, and so
// does the docs' screenshot generator, which is why the screenshot
// shows what the UI draws rather than an approximation of it.

// Resize tells the model how big the terminal is.
func (m *Model) Resize(width, height int) { m.Update(sizeMsg{width, height}) }

// Press feeds keys by name, separated by spaces: "j j tab", "/".
// It reports whether one of them quit.
func (m *Model) Press(keys string) bool {
	for _, name := range strings.Fields(keys) {
		if m.Update(ParseKey(name)) {
			return true
		}
	}
	return false
}

// Type feeds text a rune at a time, as the filter takes it.
func (m *Model) Type(text string) {
	for _, r := range text {
		m.Update(Key{Type: KeyRune, Rune: r})
	}
}
