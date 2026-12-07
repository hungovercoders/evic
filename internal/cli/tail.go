package cli

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/internal/store"
)

func (a *App) tailCmd() *cobra.Command {
	var addr, contractsDir string
	cmd := &cobra.Command{
		Use:   "tail",
		Short: "Print events as JSON lines as they arrive",
		Long: `tail listens as serve does, for deliveries to POST /v1/ingest, and writes
each event to stdout as one line of JSON, in the shape /v1/events returns
them. Nothing is kept and there is no /v1/events to ask. It runs until
interrupted, and its output is the same with or without --json.`,
		Example: `  evic tail
  evic tail --contracts ./asyncapi | jq 'select(.valid == false)'`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			set, err := loadContracts(contractsDir)
			if err != nil {
				return err
			}
			out := json.NewEncoder(a.Stdout)
			out.SetEscapeHTML(false)
			return a.listen(listening{
				addr: addr, set: set, buffer: 1,
				routes: func(api http.Handler) http.Handler {
					mux := http.NewServeMux()
					mux.Handle("/v1/ingest", api)
					mux.Handle("/v1/health", api)
					return mux
				},
				started: func(url, adapter string) {
					fmt.Fprintf(a.Stderr, "evic %s tailing %s/v1/ingest (%s adapter)\n", Version, url, adapter)
				},
				heard: func(rec store.Record) { _ = out.Encode(server.EventOf(rec)) },
			})
		},
	}
	cmd.Flags().StringVar(&addr, "addr", DefaultAddr, "address to listen on (port 0 picks a free one)")
	cmd.Flags().StringVar(&contractsDir, "contracts", "", "directory of AsyncAPI 3 documents to validate payloads against")
	return cmd
}
