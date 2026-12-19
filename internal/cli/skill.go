package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/skills"
)

// SkillDirs are where `evic skill install` puts a skill, relative to the
// project: the directory Claude Code reads, and the one the Agent Skills
// ecosystem (Codex, Cursor and the `skills` CLI) shares.
var SkillDirs = []string{filepath.Join(".claude", "skills"), filepath.Join(".agents", "skills")}

func (a *App) skillCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill [name]",
		Short: "Print an Agent Skill that briefs an AI agent on evic, or on designing or securing events",
		Long: `skill prints SKILL.md of the evic skill, the briefing an AI agent reads
before working with events: the mark, act, ask loop, what count, absent and
valid mean, where events come from, the phrases events.http gives a feature
and the error codes to branch on. The pack has two more, printed by name:
event-design, on how to name, shape and version events and write the
AsyncAPI document evic checks them against, and event-security, on what
must not be in an event and who may publish, read and replay one. All are
compiled into the binary.

An agent that can run commands can read one with "evic skill"; "evic skill
install" writes the pack into the project so agents that load skills find
it on their own.`,
		Example: `  evic skill                  # print SKILL.md of the evic skill
  evic skill event-design     # print the event design skill
  evic skill event-security   # and the event security skill
  evic skill --json           # every file of the skill, and the names of the pack
  evic skill install          # the pack, into .claude/skills and .agents/skills of this directory
  evic skill install evic     # one skill of it
  evic skill install -C ./api --force`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: skills.Names(),
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := skillNamed(args)
			if err != nil {
				return err
			}
			files := skills.Files(name)
			if a.json {
				return a.writeJSON(map[string]any{"name": name, "files": files, "skills": skills.Names()})
			}
			fmt.Fprint(a.Stdout, files["SKILL.md"])
			return nil
		},
	}
	cmd.AddCommand(a.skillInstallCmd())
	return cmd
}

func skillNamed(args []string) (string, error) {
	if len(args) == 0 {
		return skills.Name, nil
	}
	if !skills.Has(args[0]) {
		return "", usagef(CodeSkill, "unknown skill %q; evic carries %s", args[0], strings.Join(skills.Names(), ", "))
	}
	return args[0], nil
}

func (a *App) skillInstallCmd() *cobra.Command {
	var (
		dir   string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "install [name]",
		Short: "Write the skills into a project, where agents that load skills find them",
		Long: `install writes each skill's files into .claude/skills/<name> and
.agents/skills/<name> of the project: every skill evic carries, or the one
named. An installed skill is left alone unless --force is given: nothing is
written if any of the directories is there already.`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: skills.Names(),
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := skillNamed(args)
			if err != nil {
				return err
			}
			install := skills.Names()
			if len(args) == 1 {
				install = []string{name}
			}
			targets, err := skillTargets(dir, install, force)
			if err != nil {
				return err
			}
			written, err := writeSkills(targets)
			if err != nil {
				return err
			}
			if a.json {
				return a.writeJSON(map[string]any{"name": name, "skills": install, "written": written})
			}
			for _, t := range targets {
				fmt.Fprintf(a.Stdout, "wrote %s\n", t.dir)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "the project's directory")
	cmd.Flags().BoolVar(&force, "force", false, "replace an installed skill")
	return cmd
}

// skillTarget is one directory a skill is installed into.
type skillTarget struct{ skill, dir string }

// skillTargets lists where the named skills go under dir, and refuses
// the lot when one is there already and force is not set, so an install
// writes everything or nothing.
func skillTargets(dir string, names []string, force bool) ([]skillTarget, error) {
	var targets []skillTarget
	for _, name := range names {
		for _, base := range SkillDirs {
			target := filepath.Join(dir, base, name)
			if _, err := os.Lstat(target); err == nil && !force {
				return nil, usagef(CodeSkill, "%s already exists: --force replaces it", target)
			}
			targets = append(targets, skillTarget{name, target})
		}
	}
	return targets, nil
}

// writeSkills writes each target's skill into its directory and lists
// the files.
func writeSkills(targets []skillTarget) ([]string, error) {
	var written []string
	for _, t := range targets {
		for _, path := range skills.Paths(t.skill) {
			file := filepath.Join(t.dir, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil { //nolint:gosec // project directories, read by editors and agents
				return nil, failf(CodeWrite, "%w", err)
			}
			if err := writeNew(file, []byte(skills.Files(t.skill)[path]), true); err != nil {
				return nil, failf(CodeWrite, "%w", err)
			}
			written = append(written, file)
		}
	}
	return written, nil
}
