// Package gen is what the generators under scripts/ share: writing a
// generated file, or checking that the committed one is current.
package gen

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Root finds the repository root from the working directory, so a
// generator runs the same from `task` and from a test in its package.
func Root() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod above %s", dir)
		}
		dir = parent
	}
}

// Sync writes files (by path relative to the root) or, when check is
// set, reports the first that differs from what is on disk. task names
// the command that regenerates them, for the message.
func Sync(files map[string]string, check bool, task string) error {
	root, err := Root()
	if err != nil {
		return err
	}
	for name, want := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if check {
			got, err := os.ReadFile(path) //nolint:gosec // a file of this repository, at a constant path
			if err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != want {
				return fmt.Errorf("%s is stale; run `%s`", name, task)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // a directory of the repository
			return err
		}
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil { //nolint:gosec // a committed, public file
			return err
		}
	}
	return nil
}

// Read returns a file of the repository by its path from the root.
func Read(name string) (string, error) {
	root, err := Root()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name))) //nolint:gosec // a file of this repository
	return strings.ReplaceAll(string(data), "\r\n", "\n"), err
}
