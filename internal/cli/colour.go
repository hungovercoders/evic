// Colour for what evic prints for a person to read: the line that says
// it is listening, and the line for each event. JSON output, and
// anything that is not a terminal, is never coloured.

package cli

import (
	"io"
	"os"
)

const (
	bold  = "\x1b[1m"
	faint = "\x1b[2m"
	cyan  = "\x1b[1;36m"
	green = "\x1b[32m"
	red   = "\x1b[1;31m"
	plain = "\x1b[0m"
)

// colourful says whether to colour what goes to stderr: when it is a
// terminal that takes colour and NO_COLOR is not set, or when Colour
// says so regardless.
func (a *App) colourful() bool {
	if a.Colour {
		return true
	}
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return terminal(a.Stderr)
}

func terminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// paint wraps text in a colour, when there is colour.
func (a *App) paint(colour, text string) string {
	if !a.colourful() {
		return text
	}
	return colour + text + plain
}
