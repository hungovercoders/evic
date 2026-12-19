package cli

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/skills"
)

// eventsHTTP is the file init --apic writes, with EVIC_URL standing for
// the --url value.
//
//go:embed events.http
var eventsHTTP string

// EventsFile is the name of the file init --apic writes.
const EventsFile = "events.http"

// EventsHTTP renders events.http for an evic listening at url.
func EventsHTTP(url string) string {
	return strings.Replace(eventsHTTP, "EVIC_URL", strings.TrimRight(url, "/"), 1)
}

func (a *App) initCmd() *cobra.Command {
	var (
		apic, agents, force, noSkill, noMCP bool
		dir, url                            string
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set a project up for evic: events.http for apic, the skills and MCP server for agents",
		Long: `init --apic writes events.http, a file of requests against evic's HTTP API
that apic runs like any other. Each carries a step phrase, so a feature
can say:

  Then a PaymentSettled event is published for paymentId "{{paymentId}}"
  And no PaymentFailed event is published for paymentId "{{paymentId}}"

The first polls until the event arrives; the second watches for three
seconds and fails if one does. The file is yours to edit afterwards: add
phrases in your own words beside the ones it starts with.

init --agents sets the project up for AI agents, as "evic skill install"
and "evic mcp install" do: the Agent Skills go into .claude/skills and
.agents/skills, and the MCP server is registered in .mcp.json. A skill
that is installed already is left alone, and so are the other servers in
.mcp.json. --no-skill and --no-mcp leave either out. Give both --apic and
--agents to do both.`,
		Example: `  evic init --apic
  evic init --apic -C ./api --url http://localhost:4010
  evic init --agents                      # the skills and .mcp.json
  evic init --apic --agents               # all of it
  evic init --agents --no-mcp             # the skills only`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if !apic && !agents {
				return usagef(CodeInit, "say what to write: --apic writes events.http for an apic project, --agents the Agent Skills and .mcp.json")
			}
			if err := checkURL(url); err != nil {
				return err
			}
			var written, skipped []string
			if apic {
				path := filepath.Join(dir, EventsFile)
				if err := writeNew(path, []byte(EventsHTTP(url)), force); errors.Is(err, fs.ErrExist) {
					return usagef(CodeInit, "%s already exists: --force overwrites it", path)
				} else if err != nil {
					return failf(CodeWrite, "%w", err)
				}
				written = append(written, path)
			}
			if agents {
				w, s, err := initAgents(dir, url, force, !noSkill, !noMCP)
				if err != nil {
					return err
				}
				written, skipped = append(written, w...), append(skipped, s...)
			}
			if a.json {
				return a.writeJSON(map[string]any{"written": orEmpty(written), "skipped": orEmpty(skipped)})
			}
			for _, f := range written {
				fmt.Fprintf(a.Stdout, "wrote %s\n", f)
			}
			for _, f := range skipped {
				fmt.Fprintf(a.Stdout, "kept %s\n", f)
			}
			if apic {
				fmt.Fprintln(a.Stdout, "next: evic serve, then apic test (apic test --steps lists the phrases)")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apic, "apic", false, "write events.http for an apic project")
	cmd.Flags().BoolVar(&agents, "agents", false, "install the Agent Skills and register the MCP server in .mcp.json")
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "the project's directory")
	cmd.Flags().StringVar(&url, "url", "http://"+DefaultAddr, "where evic serve listens, for the file's evicUrl and the MCP server")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing events.http and installed skills")
	cmd.Flags().BoolVar(&noSkill, "no-skill", false, "with --agents, do not install the Agent Skills")
	cmd.Flags().BoolVar(&noMCP, "no-mcp", false, "with --agents, do not register the MCP server")
	return cmd
}

// initAgents is the part of init that is for AI agents: the skills, each
// left alone when it is installed already unless force is set, and the
// evic entry in .mcp.json. It returns the files it wrote and what it
// kept as it found it.
func initAgents(dir, url string, force, withSkills, withMCP bool) (written, skipped []string, err error) {
	if withSkills {
		for _, name := range skills.Names() {
			targets, err := skillTargets(dir, []string{name}, force)
			if err != nil {
				// Installed already: init leaves it, where skill install refuses.
				for _, base := range SkillDirs {
					skipped = append(skipped, filepath.Join(dir, base, name))
				}
				continue
			}
			w, err := writeSkills(targets)
			if err != nil {
				return nil, nil, err
			}
			written = append(written, w...)
		}
	}
	if withMCP {
		w, unchanged, err := writeMCPConfig(dir, []string{MCPConfigFile}, url)
		if err != nil {
			return nil, nil, err
		}
		written, skipped = append(written, w...), append(skipped, unchanged...)
	}
	return written, skipped, nil
}

// checkURL refuses a --url that is not the address of an evic: it is
// written into a file of requests, where a line break would start
// another request.
func checkURL(raw string) error {
	u, err := neturl.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return usagef(CodeInit, "--url: %q is not an http(s) address", raw)
	}
	return nil
}

// writeNew writes a project file that must not be there already, or
// with force replaces whatever is. It does not write through a
// symbolic link: a link named events.http in a project someone else
// wrote would otherwise choose where the file went.
func writeNew(path string, data []byte, force bool) error {
	if force {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // a project file, read by editors and apic
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
