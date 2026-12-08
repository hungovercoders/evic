// Package skills carries the Agent Skill that `evic skill` prints and
// installs: the directories under skills/ in this repository, compiled
// into the binary so a project gets one without the repository or a
// network. SKILL.md is hand-written; references/cheatsheet.md is
// generated from website/src/content/docs/cheatsheet.md by `task skill`, and a test in
// scripts/skilldocs keeps it current.
package skills

import (
	"embed"
	"io/fs"
	"sort"
)

//go:embed evic/SKILL.md evic/references
var files embed.FS

// Name is the skill `evic skill` prints when it is given no name.
const Name = "evic"

// Names lists the skills carried, Name first.
func Names() []string { return []string{Name} }

// Has reports whether name is a skill evic carries.
func Has(name string) bool { return name == Name }

// Files returns the named skill's files by path relative to its
// directory (SKILL.md, references/…), or nil for a name evic lacks.
func Files(name string) map[string]string {
	if !Has(name) {
		return nil
	}
	out := map[string]string{}
	_ = fs.WalkDir(files, name, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		out[path[len(name)+1:]] = string(data)
		return nil
	})
	return out
}

// Paths lists a skill's file paths, SKILL.md first and the rest sorted.
func Paths(name string) []string {
	all := Files(name)
	if all == nil {
		return nil
	}
	var paths []string
	for p := range all {
		if p != "SKILL.md" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return append([]string{"SKILL.md"}, paths...)
}
