package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/hungovercoders/evic/internal/safetext"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The colours, as SGR sequences. The palette is the docs site's: a
// purple accent, with green and red for what a contract says.
const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	faint  = "\x1b[2m"
	chosen = "\x1b[1;48;5;60m" // the line under the cursor
	accent = "\x1b[1;38;5;141m"
	green  = "\x1b[38;5;114m"
	red    = "\x1b[1;38;5;203m"
	blue   = "\x1b[38;5;39m"
	orange = "\x1b[38;5;215m"
)

// wide is the width from which the event's detail sits beside the list
// rather than under it.
const wide = 100

func (m *Model) paint(colour, s string) string {
	if !m.info.Colour || s == "" {
		return s
	}
	return colour + s + reset
}

// fit makes s exactly w columns: cut short with an ellipsis, or padded.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	// Everything drawn passes through here, and much of it is an
	// event's own text: nothing in it may move the cursor.
	s = safetext.Text(s)
	n := utf8.RuneCountInString(s)
	if n <= w {
		return s + strings.Repeat(" ", w-n)
	}
	return string([]rune(s)[:w-1]) + "…"
}

// wrap breaks s at spaces into lines of at most w columns; a word
// longer than that is left for fit to cut.
func wrap(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > w {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	return append(out, line)
}

// listHeight is how many events the list shows at once.
func (m *Model) listHeight() int {
	body := m.height - 4 // the header, two rules and the footer
	if m.width >= wide {
		return max(body-1, 1) // the column headings
	}
	return max(body/2-1, 1)
}

// View draws the whole screen: exactly height lines, none wider than
// width.
func (m *Model) View() string {
	lines := []string{m.header(), m.paint(faint, strings.Repeat("─", m.width))}
	body := m.height - 4
	switch {
	case len(m.rows) == 0:
		// Nothing to open yet: the list has the screen to itself.
		lines = append(lines, m.list(m.width, body)...)
	case m.width >= wide:
		left := max(m.width*45/100, 48)
		list, detail := m.list(left, body), m.detail(m.width-left-3, body)
		for i := range body {
			lines = append(lines, list[i]+m.paint(faint, " │ ")+detail[i])
		}
	default:
		top := m.listHeight() + 1
		lines = append(lines, m.list(m.width, top)...)
		lines = append(lines, m.paint(faint, strings.Repeat("─", m.width)))
		lines = append(lines, m.detail(m.width, body-top-1)...)
	}
	lines = append(lines, m.paint(faint, strings.Repeat("─", m.width)), m.footer())
	return strings.Join(lines, "\n")
}

func (m *Model) header() string {
	left := " evic " + m.info.Version + "  " + m.info.Source + " → " + m.info.URL
	counts := fmt.Sprintf("%d heard", m.heard)
	if m.invalid > 0 {
		counts += fmt.Sprintf(" · %d invalid", m.invalid)
	}
	if m.skipped > 0 {
		counts += fmt.Sprintf(" · %d unreadable", m.skipped)
	}
	switch m.gaps {
	case 0:
	case 1:
		counts += " · 1 gap"
	default:
		counts += fmt.Sprintf(" · %d gaps", m.gaps)
	}
	state := "● live"
	switch {
	case m.away:
		state = "◌ reconnecting"
	case !m.follow:
		state = "‖ paused"
	}
	right := counts + "  " + state + " "
	room := m.width - utf8.RuneCountInString(right)
	if room < 12 {
		return fit(left, m.width)
	}
	left = fit(left, room-1) + " "
	stateColour := green
	switch {
	case m.away:
		stateColour = red
	case !m.follow:
		stateColour = orange
	}
	return m.paint(accent, left[:len(" evic")]) + left[len(" evic"):] + counts + "  " + m.paint(stateColour, state) + " "
}

func (m *Model) footer() string {
	if m.typing {
		return fit(" / "+m.draft+"▌   enter apply · esc cancel · text matches type, source and id; data.paymentId:p-1 is a where condition", m.width)
	}
	keys := " ↑↓ move · / filter · i invalid only · f follow · tab detail · q quit"
	if m.focus == focusDetail {
		keys = " ↑↓ scroll · tab back to the list · q quit"
	}
	var active []string
	if m.query != "" {
		kind := "text"
		if m.cond != nil {
			kind = "where"
		}
		active = append(active, kind+" "+m.query)
	}
	if m.invalidOnly {
		active = append(active, "invalid only")
	}
	if len(active) == 0 {
		return m.paint(faint, fit(keys, m.width))
	}
	showing := fmt.Sprintf(" showing %d of %d · %s · esc clears  ", len(m.shown), len(m.rows), strings.Join(active, " · "))
	if utf8.RuneCountInString(showing) >= m.width {
		return m.paint(orange, fit(showing, m.width))
	}
	return m.paint(orange, showing) + m.paint(faint, fit(keys, m.width-utf8.RuneCountInString(showing)))
}

// list draws the events: column headings, then one line each, the
// window following the cursor.
func (m *Model) list(width, height int) []string {
	typeWidth := max((width-14)*3/5, 8)
	idWidth := max(width-14-typeWidth, 0)
	out := []string{m.paint(faint, fit("  TIME      "+fit("TYPE", typeWidth)+"  "+"ID", width))}
	rows := height - 1
	if m.cursor < m.top {
		m.top = m.cursor
	}
	if m.cursor >= m.top+rows {
		m.top = m.cursor - rows + 1
	}
	m.top = max(min(m.top, len(m.shown)-rows), 0)
	for i := m.top; i < len(m.shown) && len(out) < height; i++ {
		r := m.rows[m.shown[i]].rec
		mark, markColour := "·", faint
		if r.Valid != nil {
			mark, markColour = "✓", green
			if !*r.Valid {
				mark, markColour = "✗", red
			}
		}
		clock := r.Time
		if len(clock) >= 19 {
			clock = clock[11:19]
		}
		text := fit(clock, 8) + "  " + fit(r.Type, typeWidth) + "  " + fit(r.ID, idWidth)
		switch {
		case i == m.cursor && m.info.Colour:
			out = append(out, chosen+fit(mark+" "+text, width)+reset)
		case i == m.cursor:
			out = append(out, fit(mark+">"+text, width))
		default:
			out = append(out, m.paint(markColour, mark)+" "+fit(text, width-2))
		}
	}
	if len(m.shown) == 0 {
		for _, line := range m.empty() {
			out = append(out, m.paint(faint, fit("  "+line, width)))
		}
	}
	for len(out) < height {
		out = append(out, strings.Repeat(" ", width))
	}
	return out[:height]
}

// empty is what the list says when it has nothing to show.
func (m *Model) empty() []string {
	if len(m.rows) > 0 {
		return []string{"", "No event passes the filter. esc clears it."}
	}
	if m.info.Adapter == "webhook" {
		return []string{"", "Nothing heard yet. Deliver an event:", "", "curl -s " + m.info.URL + "/v1/ingest -d @event.json"}
	}
	return []string{"", "Nothing heard yet. Listening on " + m.info.Source + "."}
}

// detail draws the event under the cursor: its envelope, what its
// contract says, its payload, and how to ask evic for it.
func (m *Model) detail(width, height int) []string {
	var out []string
	if m.cursor < len(m.shown) {
		all := m.describe(m.rows[m.shown[m.cursor]], width)
		m.detailTop = max(min(m.detailTop, len(all)-height), 0)
		out = all[m.detailTop:]
		if m.detailTop > 0 && len(out) > 0 {
			out[0] = m.paint(faint, fit("↑ more", width))
		}
		if len(out) > height && height > 0 {
			out = out[:height]
			out[height-1] = m.paint(faint, fit("↓ more (tab, then ↓)", width))
		}
	}
	for len(out) < height {
		out = append(out, strings.Repeat(" ", width))
	}
	return out[:max(height, 0)]
}

func (m *Model) describe(r row, width int) []string {
	rec := r.rec
	out := []string{m.paint(bold, fit(rec.Type, width))}
	field := func(name, value string) {
		if value != "" {
			out = append(out, m.paint(faint, fit(name, 8))+fit(value, width-8))
		}
	}
	field("id", rec.ID)
	field("source", rec.Source)
	field("time", rec.Time)
	switch {
	case rec.Valid == nil:
		out = append(out, m.paint(faint, fit("valid", 8)+fit("no contract covers this type", width-8)))
	case *rec.Valid:
		out = append(out, m.paint(faint, fit("valid", 8))+m.paint(green, fit("✓ matches its contract", width-8)))
	default:
		out = append(out, m.paint(faint, fit("valid", 8))+m.paint(red, fit("✗ breaks its contract", width-8)))
		for _, p := range rec.Errors {
			for _, line := range wrap(p.Path+": "+p.Message, width-8) {
				out = append(out, strings.Repeat(" ", 8)+m.paint(red, fit(line, width-8)))
			}
		}
	}
	out = append(out, strings.Repeat(" ", width))
	var pretty bytes.Buffer
	if json.Indent(&pretty, rec.Data, "", "  ") != nil {
		pretty.Reset()
		pretty.Write(rec.Data)
	}
	for _, line := range strings.Split(pretty.String(), "\n") {
		out = append(out, m.json(fit(line, width)))
	}
	out = append(out, strings.Repeat(" ", width), m.paint(faint, fit("ask evic for it:", width)),
		fit("curl '"+m.info.URL+"/v1/events?type="+rec.Type+"'", width))
	return out
}

// A line of indented JSON: its key, if it has one, and a scalar value.
var jsonLine = regexp.MustCompile(`^(\s*)("(?:[^"\\]|\\.)*")?(: )?("(?:[^"\\]|\\.)*"|true|false|null|-?[0-9][0-9.eE+-]*)?(.*)$`)

// json colours one line of indented JSON: keys, strings, and the rest.
func (m *Model) json(line string) string {
	if !m.info.Colour {
		return line
	}
	p := jsonLine.FindStringSubmatch(line)
	if p == nil {
		return line
	}
	key, value := p[2], p[4]
	if key != "" && p[3] == "" { // a string in an array, not a key
		key, value = "", key
	}
	out := p[1]
	if key != "" {
		out += m.paint(blue, key) + p[3]
	}
	if strings.HasPrefix(value, `"`) {
		out += m.paint(green, value)
	} else {
		out += m.paint(orange, value)
	}
	return out + p[5]
}
