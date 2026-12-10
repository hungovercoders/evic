package main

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

// The course is there, and every lesson has something the harness runs.
func TestEveryLessonHasRunnableBlocks(t *testing.T) {
	blocks, pages, err := pagesOf("../../" + Learn)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, b := range blocks {
		seen[b.File] = true
	}
	if pages != len(seen)+1 { // the index has none
		t.Errorf("%d pages, %d with runnable blocks: every lesson needs one", pages, len(seen))
	}
}
