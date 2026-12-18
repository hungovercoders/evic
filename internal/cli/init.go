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
		apic, force bool
		dir, url    string
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write events.http into an apic project",
		Long: `init --apic writes events.http, a file of requests against evic's HTTP API
that apic runs like any other. Each carries a step phrase, so a feature
can say:

  Then a PaymentSettled event is published for paymentId "{{paymentId}}"
  And no PaymentFailed event is published for paymentId "{{paymentId}}"

The first polls until the event arrives; the second watches for three
seconds and fails if one does. The file is yours to edit afterwards: add
phrases in your own words beside the ones it starts with.`,
		Example: `  evic init --apic
  evic init --apic -C ./api --url http://localhost:4010`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if !apic {
				return usagef(CodeInit, "say what to write: --apic writes events.http for an apic project")
			}
			if err := checkURL(url); err != nil {
				return err
			}
			path := filepath.Join(dir, EventsFile)
			if err := writeNew(path, []byte(EventsHTTP(url)), force); errors.Is(err, fs.ErrExist) {
				return usagef(CodeInit, "%s already exists: --force overwrites it", path)
			} else if err != nil {
				return failf(CodeWrite, "%w", err)
			}
			if a.json {
				return a.writeJSON(map[string]any{"written": []string{path}})
			}
			fmt.Fprintf(a.Stdout, "wrote %s\n", path)
			fmt.Fprintln(a.Stdout, "next: evic serve, then apic test (apic test --steps lists the phrases)")
			return nil
		},
	}
	cmd.Flags().BoolVar(&apic, "apic", false, "write events.http for an apic project")
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "the apic project's directory")
	cmd.Flags().StringVar(&url, "url", "http://"+DefaultAddr, "where evic serve listens, for the file's evicUrl")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing events.http")
	return cmd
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
