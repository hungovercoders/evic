package main

import "testing"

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
