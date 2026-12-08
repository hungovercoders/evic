package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

const (
	altScreenOn  = "\x1b[?1049h"
	altScreenOff = "\x1b[?1049l"
	hideCursor   = "\x1b[?25l"
	showCursor   = "\x1b[?25h"
	clearScreen  = "\x1b[2J\x1b[H"
	cursorHome   = "\x1b[H"
	eraseLine    = "\x1b[K"
	eraseBelow   = "\x1b[J"
)

// IsTerminal says whether f is a terminal the UI can run on.
func IsTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) } //nolint:gosec // a file descriptor fits in an int

// Run draws the model on a real terminal until the user quits or ctx
// ends: raw mode and the alternate screen, both put back on the way
// out, a panic included. msgs carries what evic hears.
func Run(ctx context.Context, m *Model, in, out *os.File, msgs <-chan Msg) error {
	if !IsTerminal(in) || !IsTerminal(out) {
		return errors.New("not a terminal")
	}
	fd := int(in.Fd()) //nolint:gosec // a file descriptor fits in an int
	defer enableVT(out)()
	state, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("raw mode: %w (on Windows use Windows Terminal)", err)
	}
	defer func() {
		_, _ = io.WriteString(out, showCursor+altScreenOff)
		_ = term.Restore(fd, state)
	}()
	_, _ = io.WriteString(out, altScreenOn+hideCursor+clearScreen)
	size := func() (int, int) {
		w, h, err := term.GetSize(int(out.Fd())) //nolint:gosec // a file descriptor fits in an int
		if err != nil || w <= 0 || h <= 0 {
			return 80, 24
		}
		return w, h
	}
	loop(ctx, m, in, out, msgs, size)
	return nil
}

// loop is the program without the terminal's modes: keys from in,
// frames to out, the size asked for a few times a second.
func loop(ctx context.Context, m *Model, in io.Reader, out io.Writer, msgs <-chan Msg, size func() (int, int)) {
	done := make(chan struct{})
	defer close(done)
	keys := make(chan Key, 16)
	go readKeys(in, keys, done)
	resized := time.NewTicker(250 * time.Millisecond)
	defer resized.Stop()

	var width, height int
	frame := ""
	draw := func() {
		if w, h := size(); w != width || h != height {
			width, height = w, h
			m.Update(sizeMsg{w, h})
			frame = ""
		}
		next := m.View()
		if next == frame {
			return
		}
		frame = next
		_, _ = io.WriteString(out, paintFrame(frame))
	}
	draw()
	for {
		select {
		case <-ctx.Done():
			return
		case k := <-keys:
			if m.Update(k) {
				return
			}
		case msg := <-msgs:
			m.Update(msg)
			// A burst of events is one frame, not one each.
			for more := true; more; {
				select {
				case msg = <-msgs:
					m.Update(msg)
				default:
					more = false
				}
			}
		case <-resized.C:
		}
		draw()
	}
}

// paintFrame is a frame as the terminal takes it: every line erased to
// its end, so a shorter line leaves nothing of the frame before.
func paintFrame(frame string) string {
	var b strings.Builder
	b.WriteString(cursorHome)
	lines := strings.Split(frame, "\n")
	for i, line := range lines {
		b.WriteString(line)
		b.WriteString(eraseLine)
		if i < len(lines)-1 {
			b.WriteString("\r\n")
		}
	}
	b.WriteString(eraseBelow)
	return b.String()
}
