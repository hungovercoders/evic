//go:build !windows

package ui

import "os"

// enableVT has nothing to do outside Windows: every other terminal
// takes escape sequences as a matter of course.
func enableVT(*os.File) func() { return func() {} }
