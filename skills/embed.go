// Package skills carries the Agent Skills that `evic skill` prints and
// installs: the directories under skills/ in this repository, compiled
// into the binary so a project gets them without the repository or a
// network. The pack is evic (how to ask evic which events a service
// published), event-design (how to design the events and the AsyncAPI
// document evic checks them against) and event-security (what must not
// be in an event, and who may publish, read and replay one). Each SKILL.md is hand-written;
// evic's references/cheatsheet.md is generated from
// website/src/content/docs/cheatsheet.md by `task skill`, and a test in
// scripts/skilldocs keeps it current and checks every skill's front
// matter and the commands it names. A skill's evals/ is for
// scripts/agenteval and is not compiled in.
package skills

import (
	"embed"
	"io/fs"
	"slices"
	"sort"
)

//go:embed evic/SKILL.md evic/references event-design/SKILL.md event-design/references event-security/SKILL.md event-security/references
var files embed.FS

// Name is the primary skill's directory name, the one `evic skill` prints
// when it is given no name. Every skill is installed under its own name.
const Name = "evic"

// names is the pack, listed once from the embedded tree: Name first and
// the rest sorted.
var names = func() []string {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return []string{Name}
	}
	var rest []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != Name {
			rest = append(rest, e.Name())
		}
	}
	sort.Strings(rest)
	return append([]string{Name}, rest...)
}()

// Names lists the skills carried, Name first and the rest sorted.
func Names() []string { return slices.Clone(names) }

// Has reports whether name is a skill evic carries.
func Has(name string) bool { return slices.Contains(names, name) }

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
