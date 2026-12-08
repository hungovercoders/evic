package main

import (
	"strings"
	"testing"
	"time"
)

func TestAnimatedSVGDrawsEveryFrame(t *testing.T) {
	frames := []Frame{
		{Text: prompt + "evic serve", Hold: time.Second, Caption: "one"},
		{Text: prompt + "evic serve\nlistening <here> & there", Hold: 2 * time.Second, Caption: "two"},
	}
	svg := AnimatedSVG("evic serve", frames)
	for _, want := range []string{`dur="3s"`, `class="frame rest"`, ">one<", ">two<", "listening &lt;here&gt; &amp; there", `fill="#ff87d7"`} {
		if !strings.Contains(svg, want) {
			t.Errorf("the animation lacks %s", want)
		}
	}
	if strings.Contains(svg, "\x1b") {
		t.Error("an escape sequence reached the SVG")
	}
	// One frame is a still picture.
	if still := SVG("evic", "hello"); strings.Contains(still, "<animate") || !strings.Contains(still, ">hello<") {
		t.Errorf("a single frame: %s", still)
	}
}

func TestColumnsIgnoresEscapes(t *testing.T) {
	if got := columns(prompt + "evic"); got != 6 {
		t.Errorf("columns = %d, want 6", got)
	}
}

func TestColourPaintsJSONAsJqDoes(t *testing.T) {
	got := colour("{\n  \"count\": 1,\n  \"type\": \"A: b\",\n  \"events\": [\n    \"x\"\n  ],\n  \"valid\": true\n}")
	for _, want := range []string{
		key + `"count"` + reset + ": " + value + "1" + reset + ",",
		key + `"type"` + reset + ": " + text + `"A: b"` + reset + ",",
		key + `"events"` + reset + ": [",
		"    " + text + `"x"` + reset,
		key + `"valid"` + reset + ": " + value + "true" + reset,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the coloured JSON lacks %q:\n%q", want, got)
		}
	}
}
