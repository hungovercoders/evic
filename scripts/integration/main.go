// Command integration proves evic end to end with the payments example:
// it builds evic and the example's API, starts both on free ports, and
// has apic validate and run examples/payments against them. apic is not a
// dependency of evic (the HTTP API is the only contract between them), so
// it is found on PATH, or at the path in APIC.
//
//	task test:integration
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const project = "examples/payments"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "integration: "+err.Error())
		os.Exit(1)
	}
}

func run() error {
	apic, err := findApic()
	if err != nil {
		return err
	}
	bin, err := os.MkdirTemp("", "evic-integration")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(bin) }()
	evic, api := exe(bin, "evic"), exe(bin, "payments-api")
	for out, pkg := range map[string]string{evic: "./cmd/evic", api: "./" + project + "/api"} {
		if err := step("go", "build", "-o", out, pkg); err != nil {
			return err
		}
	}

	serve, evicLog, evicURL, err := startEvic(evic)
	if err != nil {
		return err
	}
	defer func() { _ = serve.Process.Kill() }() // a no-op once it has exited
	service, apiLog, apiURL, err := startAPI(api, evicURL)
	if err != nil {
		return err
	}
	defer func() { _ = service.Process.Kill() }()
	logs := func(err error) error { return fmt.Errorf("%w\nevic: %s\napi: %s", err, evicLog, apiLog) }
	for _, url := range []string{evicURL + "/v1/health", apiURL + "/health"} {
		if err := healthy(url); err != nil {
			return logs(err)
		}
	}

	for _, args := range [][]string{
		{"validate", "-C", project},
		{"fmt", "--check", "-C", project},
		{"test", "-C", project, "--var", "evicUrl=" + evicURL, "--var", "baseUrl=" + apiURL},
	} {
		if err := step(apic, args...); err != nil {
			return logs(err)
		}
	}
	if err := interrupt(serve); err != nil {
		return logs(err)
	}
	fmt.Println("integration: ok")
	return nil
}

func findApic() (string, error) {
	if path := os.Getenv("APIC"); path != "" {
		return path, nil
	}
	path, err := exec.LookPath("apic")
	if err != nil {
		return "", errors.New("apic is not on PATH: install it (https://apic.sh/getting-started/) or set APIC to its path")
	}
	return path, nil
}

// startEvic runs evic serve on a port of its own choosing and returns
// the base URL it announced on stderr.
func startEvic(evic string) (*exec.Cmd, *log, string, error) {
	out := &log{}
	serve := exec.Command(evic, "serve", "--json", "--addr", "127.0.0.1:0", "--contracts", filepath.Join(project, "asyncapi")) //nolint:gosec // the binary this script has just built
	serve.Stderr = out
	if err := serve.Start(); err != nil {
		return nil, nil, "", err
	}
	url, err := listening(out)
	if err != nil {
		_ = serve.Process.Kill()
		return nil, nil, "", fmt.Errorf("evic did not start: %w\n%s", err, out)
	}
	return serve, out, url, nil
}

// startAPI runs the example's API on a free port, publishing to evic.
func startAPI(api, evicURL string) (*exec.Cmd, *log, string, error) {
	addr, err := freeAddr()
	if err != nil {
		return nil, nil, "", err
	}
	out := &log{}
	service := exec.Command(api) //nolint:gosec // the binary this script has just built
	service.Env = append(os.Environ(), "PAYMENTS_ADDR="+addr, "EVENTS_URL="+evicURL+"/v1/ingest")
	service.Stderr = out
	if err := service.Start(); err != nil {
		return nil, nil, "", err
	}
	return service, out, "http://" + addr, nil
}

// interrupt asks evic to stop the way Ctrl-C does: it must clean up and
// exit 0. Windows has no interrupt to send a child, so it is killed there.
func interrupt(serve *exec.Cmd) error {
	if runtime.GOOS == "windows" {
		return serve.Process.Kill()
	}
	if err := serve.Process.Signal(os.Interrupt); err != nil {
		return err
	}
	if err := serve.Wait(); err != nil {
		return fmt.Errorf("evic did not stop cleanly on interrupt: %w", err)
	}
	return nil
}

func exe(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func step(name string, args ...string) error {
	fmt.Println("$", filepath.Base(name), strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", filepath.Base(name), args[0], err)
	}
	return nil
}

// log collects a process's stderr for the failure report.
type log struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// listening waits for the line evic serve --json writes once it is up.
func listening(l *log) (string, error) {
	for range 100 {
		first, _, _ := strings.Cut(l.String(), "\n")
		var line struct{ Listening string }
		if json.Unmarshal([]byte(first), &line) == nil && line.Listening != "" {
			return line.Listening, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", errors.New("no listening line within 10s")
}

func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String(), nil
}

func healthy(url string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s was not healthy within 10s", url)
		case <-time.After(100 * time.Millisecond):
		}
	}
}
