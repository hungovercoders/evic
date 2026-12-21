package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/hungovercoders/evic/internal/mcp"
	"github.com/hungovercoders/evic/internal/server"
)

// mcpHTTP serves the tools over the streamable HTTP transport until ctx
// ends. Off the loopback interface it needs a token, since whoever can
// call the tools can read every event; on it, a browser's pages are
// kept out as evic serve keeps them out.
func (a *App) mcpHTTP(ctx context.Context, srv *mcp.Server, addr, token string) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return usagef(CodeAddr, "--http: %v", err)
	}
	tcp, _ := ln.Addr().(*net.TCPAddr)
	loopback := tcp != nil && tcp.IP.IsLoopback()
	if !loopback && token == "" {
		_ = ln.Close()
		return usagef(CodeFlag, "--http %s can be reached from other machines: give --token, or set EVIC_MCP_TOKEN, or listen on 127.0.0.1", addr)
	}
	httpServer := &http.Server{
		Handler: server.Guard(srv.Handler(token), loopback, allowedHosts()...),
		// As evic serve has them: a request is read within these, and
		// nothing bounds the answer, which an absent window holds open.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(ln) }()

	listening, auth := "http://"+ln.Addr().String()+mcp.Path, "none"
	if token != "" {
		auth = "bearer"
	}
	if a.json {
		if err := a.writeJSON(map[string]any{"listening": listening, "auth": auth}); err != nil {
			return err
		}
	} else if token != "" {
		fmt.Fprintf(a.Stdout, "evic mcp listening on %s, for clients that send the bearer token\n", listening)
	} else {
		fmt.Fprintf(a.Stdout, "evic mcp listening on %s, for this machine only\n", listening)
	}
	if a.Listening != nil {
		a.Listening(ln.Addr().String())
	}
	select {
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			return failf(CodeFailure, "mcp: %w", err)
		}
	case <-ctx.Done():
		// A call in flight gets a moment to finish; one holding an
		// absent window open is cut short.
		stopping, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(stopping); err != nil {
			_ = httpServer.Close()
		}
	}
	return nil
}
