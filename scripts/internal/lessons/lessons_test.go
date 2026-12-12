package lessons

import "testing"

// A marker speaks for the block straight after it and no other, and a
// background marker carries the address to wait for.
func TestExtract(t *testing.T) {
	page := "text\n\n<!-- learn -->\n```sh\nevic version\n```\n\n```sh\nnot marked\n```\n\n" +
		"<!-- learn:background http://127.0.0.1:4011/v1/health -->\n```sh\nevic serve --addr 127.0.0.1:4011\n```\n\n" +
		"<!-- learn -->\nprose between cancels the marker\n\n```sh\nnor this\n```\n"
	got := Extract("lesson.md", page)
	if len(got) != 2 {
		t.Fatalf("found %d blocks, want 2: %+v", len(got), got)
	}
	if got[0].Code != "evic version\n" || got[0].Line != 4 || got[0].Wait != "" {
		t.Errorf("the first block: %+v", got[0])
	}
	if got[1].Code != "evic serve --addr 127.0.0.1:4011\n" || got[1].Wait != "http://127.0.0.1:4011/v1/health" {
		t.Errorf("the background block: %+v", got[1])
	}
}

// A lesson is found by its number, and has blocks.
func TestBlocks(t *testing.T) {
	blocks, err := Blocks("../../..", "02")
	if err != nil || len(blocks) == 0 {
		t.Fatalf("lesson 02: %d blocks, %v", len(blocks), err)
	}
	if blocks[0].Wait == "" {
		t.Errorf("lesson 02 starts its own evic in the background first: %+v", blocks[0])
	}
	if _, err := Blocks("../../..", "99"); err == nil {
		t.Error("lesson 99 was found")
	}
}
