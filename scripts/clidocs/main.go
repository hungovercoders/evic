// Command clidocs generates the "Commands and flags" section at the end
// of the site's cli.md and the man pages, from evic's own command tree, so the
// reference cannot drift from what the binary accepts. The hand-written
// parts of the site's cli.md stay as they are; only the text between the
// markers is replaced.
//
//	go run ./scripts/clidocs            rewrite the site's cli.md (task docs:cli)
//	go run ./scripts/clidocs -check     exit 1 when the site's cli.md is stale
//	go run ./scripts/clidocs -man man   write man/evic.1, man/evic-serve.1, …
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/scripts/internal/gen"
)

// Page is the CLI reference, relative to the repository root, and Begin
// and End mark its generated section.
const (
	Page  = "website/src/content/docs/cli.md"
	Begin = "<!-- BEGIN GENERATED: go run ./scripts/clidocs (task docs:cli) rewrites this section; edit the flags in internal/cli instead -->"
	End   = "<!-- END GENERATED -->"
)

func main() {
	check := flag.Bool("check", false, "exit 1 if the page is stale instead of rewriting it")
	man := flag.String("man", "", "write man pages into this directory instead of updating the page")
	flag.Parse()
	if *man != "" {
		if err := os.MkdirAll(*man, 0o755); err != nil { //nolint:gosec // a build output directory
			log.Fatal(err)
		}
		for name, text := range Man(cli.New().Root) {
			if err := os.WriteFile(filepath.Join(*man, name), []byte(text), 0o644); err != nil { //nolint:gosec // man pages are public
				log.Fatal(err)
			}
		}
		return
	}
	page, err := Updated()
	if err == nil {
		err = gen.Sync(map[string]string{Page: page}, *check, "task docs:cli")
	}
	if err != nil {
		log.Fatal(err)
	}
}

// Updated is the site's cli.md with its generated section rewritten.
func Updated() (string, error) {
	current, err := gen.Read(Page)
	if err != nil {
		return "", err
	}
	head, rest, ok := strings.Cut(current, Begin)
	_, tail, ok2 := strings.Cut(rest, End)
	if !ok || !ok2 {
		return "", errors.New(Page + " has lost its BEGIN GENERATED and END GENERATED markers")
	}
	return head + Begin + "\n\n" + Markdown(cli.New().Root) + "\n" + End + tail, nil
}

// commands lists the tree depth first, skipping cobra's own help and
// completion commands.
func commands(root *cobra.Command) []*cobra.Command {
	out := []*cobra.Command{root}
	for _, c := range root.Commands() {
		if c.Name() == "help" || c.Name() == "completion" || c.Hidden {
			continue
		}
		out = append(out, commands(c)...)
	}
	return out
}

type flagRow struct{ name, value, usage string }

func flags(set *pflag.FlagSet) []flagRow {
	var rows []flagRow
	set.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		name := "--" + f.Name
		if f.Shorthand != "" {
			name = "-" + f.Shorthand + ", " + name
		}
		value := f.DefValue
		if f.Value.Type() == "bool" {
			value = ""
		}
		rows = append(rows, flagRow{name, value, f.Usage})
	})
	return rows
}

// Markdown renders the generated section: every command's usage line and
// flags, as the binary has them.
func Markdown(root *cobra.Command) string {
	var b strings.Builder
	b.WriteString("Every command also takes the global flags:\n\n")
	table(&b, flags(root.PersistentFlags()))
	for _, c := range commands(root)[1:] {
		fmt.Fprintf(&b, "\n### `%s`\n\n%s.\n\n```sh\n%s\n```\n", c.CommandPath(), c.Short, c.UseLine())
		if rows := flags(c.LocalNonPersistentFlags()); len(rows) > 0 {
			b.WriteString("\n")
			table(&b, rows)
		}
	}
	return b.String()
}

func table(b *strings.Builder, rows []flagRow) {
	b.WriteString("| Flag | Default | Means |\n| --- | --- | --- |\n")
	for _, r := range rows {
		value := ""
		if r.value != "" {
			value = "`" + r.value + "`"
		}
		usage := address.ReplaceAllString(r.usage, "`$0`")
		fmt.Fprintf(b, "| `%s` | %s | %s |\n", r.name, value, strings.ReplaceAll(usage, "|", "\\|"))
	}
}

// address matches an address in a flag's help, such as tls://host:port. The
// page shows it as code: it is a shape to type, not a link to follow, and
// the docs' link check would otherwise try to read it as one.
var address = regexp.MustCompile(`[a-z][a-z0-9+.-]*://[^\s,)]+`)

// Man renders one roff page per command, by file name: evic.1 for the
// root and evic-<command>.1 for the rest.
func Man(root *cobra.Command) map[string]string {
	out := map[string]string{}
	all := commands(root)
	for _, c := range all {
		name := strings.ReplaceAll(c.CommandPath(), " ", "-")
		var b strings.Builder
		fmt.Fprintf(&b, ".TH %s 1 \"\" \"evic %s\" \"evic\"\n", strings.ToUpper(name), cli.Version)
		fmt.Fprintf(&b, ".SH NAME\n%s \\- %s\n", roff(name), roff(c.Short))
		fmt.Fprintf(&b, ".SH SYNOPSIS\n.B %s\n", roff(c.UseLine()))
		if c.Long != "" {
			fmt.Fprintf(&b, ".SH DESCRIPTION\n.nf\n%s\n.fi\n", roff(c.Long))
		}
		rows := append(flags(c.LocalNonPersistentFlags()), flags(root.PersistentFlags())...)
		if len(rows) > 0 {
			b.WriteString(".SH OPTIONS\n")
			for _, r := range rows {
				fmt.Fprintf(&b, ".TP\n.B %s\n%s", roff(r.name), roff(r.usage))
				if r.value != "" {
					fmt.Fprintf(&b, " (default %s)", roff(r.value))
				}
				b.WriteString("\n")
			}
		}
		if c.Example != "" {
			fmt.Fprintf(&b, ".SH EXAMPLES\n.nf\n%s\n.fi\n", roff(c.Example))
		}
		b.WriteString(".SH EXIT STATUS\n0 ok; 1 evic could not do what was asked; 2 usage.\n.SH SEE ALSO\n")
		var others []string
		for _, o := range all {
			if o != c {
				others = append(others, "\\fB"+roff(strings.ReplaceAll(o.CommandPath(), " ", "-"))+"\\fR(1)")
			}
		}
		b.WriteString(strings.Join(others, ", ") + "\n")
		out[name+".1"] = b.String()
	}
	return out
}

// roff escapes text for a man page: backslashes and hyphens, and a line
// that would start with a control character.
func roff(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\e")
	s = strings.ReplaceAll(s, "-", "\\-")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, ".") || strings.HasPrefix(line, "'") {
			lines[i] = "\\&" + line
		}
	}
	return strings.Join(lines, "\n")
}
