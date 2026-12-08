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
		Short: "Print the Agent Skill that briefs an AI agent on evic",
		Long: `skill prints SKILL.md of the evic skill, the briefing an AI agent reads
before working with events: the mark, act, ask loop, what count, absent and
valid mean, where events come from, the phrases events.http gives a feature
and the error codes to branch on. It is compiled into the binary.

An agent that can run commands can read it with "evic skill"; "evic skill
install" writes it into the project so agents that load skills find it on
their own.`,
		Example: `  evic skill                  # print SKILL.md
  evic skill --json           # every file of the skill
  evic skill install          # into .claude/skills and .agents/skills of this directory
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
		Short: "Write the skill into a project, where agents that load skills find it",
		Long: `install writes the skill's files into .claude/skills/<name> and
.agents/skills/<name> of the project. An installed skill is left alone
unless --force is given: nothing is written if either directory has it.`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: skills.Names(),
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := skillNamed(args)
			if err != nil {
				return err
			}
			var targets []string
			for _, base := range SkillDirs {
				target := filepath.Join(dir, base, name)
				if _, err := os.Stat(target); err == nil && !force {
					return usagef(CodeSkill, "%s already exists: --force replaces it", target)
				}
				targets = append(targets, target)
			}
			var written []string
			for _, target := range targets {
				for _, path := range skills.Paths(name) {
					file := filepath.Join(target, filepath.FromSlash(path))
					if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil { //nolint:gosec // project directories, read by editors and agents
						return failf(CodeWrite, "%w", err)
					}
					if err := os.WriteFile(file, []byte(skills.Files(name)[path]), 0o644); err != nil { //nolint:gosec // project files, read by editors and agents
						return failf(CodeWrite, "%w", err)
					}
					written = append(written, file)
				}
			}
			if a.json {
				return a.writeJSON(map[string]any{"name": name, "written": written})
			}
			for _, target := range targets {
				fmt.Fprintf(a.Stdout, "wrote %s\n", target)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "the project's directory")
	cmd.Flags().BoolVar(&force, "force", false, "replace an installed skill")
	return cmd
}
