package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

// MCPConfigFile is the project-scoped MCP configuration Claude Code reads
// from the directory it starts in. Its shape, {"mcpServers": {name:
// {"command", "args"}}}, is the one Cursor (.cursor/mcp.json) and the
// other clients take too.
const MCPConfigFile = ".mcp.json"

// mcpServerName is the entry `evic mcp install` writes and replaces.
const mcpServerName = "evic"

func (a *App) mcpInstallCmd() *cobra.Command {
	var (
		into []string
		url  string
	)
	cmd := &cobra.Command{
		Use:   "install [dir]",
		Short: "Register the server in the project's .mcp.json for the agents that read it",
		Long: `install writes an entry that runs "evic mcp" into <dir>/.mcp.json, the
project-scoped MCP configuration Claude Code reads from the directory it
starts in; dir is the current directory unless given. An agent then has
the tools "claude mcp add evic -- evic mcp" would register, from a file
every clone of the repository shares.

Other servers in the file are kept; an entry already named "evic" is
replaced, and one that says the same is left alone. --url is written into
the entry when evic serve listens somewhere other than the default. Cursor
reads the same shape from .cursor/mcp.json: --to names the file. Commit the
result.`,
		Example: `  evic mcp install                          # .mcp.json in the current directory
  evic mcp install ./api --url http://127.0.0.1:4011
  evic mcp install --to .cursor/mcp.json    # Cursor`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			if err := checkURL(url); err != nil {
				return err
			}
			if len(into) == 0 {
				into = []string{MCPConfigFile}
			}
			written, unchanged, err := writeMCPConfig(dir, into, url)
			if err != nil {
				return err
			}
			if a.json {
				return a.writeJSON(map[string]any{"written": orEmpty(written), "unchanged": orEmpty(unchanged)})
			}
			for _, f := range written {
				fmt.Fprintf(a.Stdout, "wrote %s\n", f)
			}
			for _, f := range unchanged {
				fmt.Fprintf(a.Stdout, "unchanged %s\n", f)
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&into, "to", nil, "file under dir to write instead of .mcp.json (repeatable)")
	cmd.Flags().StringVar(&url, "url", "http://"+DefaultAddr, "where evic serve is listening, written into the entry when it is not the default")
	return cmd
}

// orEmpty makes a nil list an empty one, so JSON carries [] and not null.
func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// mcpEntry is what the configuration runs: evic mcp, with --url when
// evic serve is not at the default address.
func mcpEntry(url string) map[string]any {
	args := []string{"mcp"}
	if url != "http://"+DefaultAddr {
		args = append(args, "--url", url)
	}
	return map[string]any{"command": "evic", "args": args}
}

// writeMCPConfig puts the evic entry into each of files under dir,
// keeping whatever else a file holds, and says which it wrote and which
// already said the same.
func writeMCPConfig(dir string, files []string, url string) (written, unchanged []string, err error) {
	entry, err := json.Marshal(mcpEntry(url))
	if err != nil {
		return nil, nil, failf(CodeFailure, "%w", err)
	}
	for _, name := range files {
		if !filepath.IsLocal(name) {
			return nil, nil, usagef(CodeMCP, "--to %s: name a file under %s", name, dir)
		}
		path := filepath.Join(dir, name)
		changed, err := mergeMCPEntry(path, entry)
		if err != nil {
			return nil, nil, err
		}
		if changed {
			written = append(written, path)
		} else {
			unchanged = append(unchanged, path)
		}
	}
	return written, unchanged, nil
}

// mergeMCPEntry sets mcpServers.evic in the file at path to entry and
// reports whether the file changed. The file's other servers and its
// other top-level keys are kept as they are. A symbolic link is refused
// rather than followed: a link in a project someone else wrote would
// otherwise choose which file is rewritten.
func mergeMCPEntry(path string, entry json.RawMessage) (bool, error) {
	top := map[string]json.RawMessage{}
	servers := map[string]json.RawMessage{}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, failf(CodeWrite, "%w", err)
	case !info.Mode().IsRegular():
		return false, usagef(CodeMCP, "%s is not a regular file: evic does not write through a link", path)
	default:
		data, err := os.ReadFile(path) //nolint:gosec // the MCP configuration of the project the user named
		if err != nil {
			return false, failf(CodeWrite, "%w", err)
		}
		if err := json.Unmarshal(data, &top); err != nil {
			return false, usagef(CodeMCP, "%s is not a JSON object: %v", path, err)
		}
		if raw, ok := top["mcpServers"]; ok {
			if err := json.Unmarshal(raw, &servers); err != nil {
				return false, usagef(CodeMCP, "%s: mcpServers is not an object: %v", path, err)
			}
		}
	}
	if existing, ok := servers[mcpServerName]; ok && sameJSON(existing, entry) {
		return false, nil
	}
	servers[mcpServerName] = entry
	raw, err := json.Marshal(servers)
	if err != nil {
		return false, failf(CodeFailure, "%w", err)
	}
	top["mcpServers"] = raw
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return false, failf(CodeFailure, "%w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // a project directory, read by editors and agents
		return false, failf(CodeWrite, "%w", err)
	}
	if err := writeNew(path, append(out, '\n'), true); err != nil {
		return false, failf(CodeWrite, "%w", err)
	}
	return true, nil
}

// sameJSON reports whether two documents hold the same value, however
// each is spaced.
func sameJSON(a, b json.RawMessage) bool {
	var x, y bytes.Buffer
	if json.Compact(&x, a) != nil || json.Compact(&y, b) != nil {
		return false
	}
	var u, v any
	if json.Unmarshal(x.Bytes(), &u) != nil || json.Unmarshal(y.Bytes(), &v) != nil {
		return false
	}
	ub, _ := json.Marshal(u)
	vb, _ := json.Marshal(v)
	return bytes.Equal(ub, vb)
}
