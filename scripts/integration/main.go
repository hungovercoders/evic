// Command integration proves evic end to end with the payments example:
// it starts the AWS Emulator, builds evic and the example's API, starts
// the API publishing to an EventBridge bus and evic listening on it, and
// has apic validate and run examples/payments against them. It then has
// evic listen on an SNS topic in the same emulator (sns.go), and runs the
// example's @mock scenarios against evic mock. apic is not a
// dependency of evic (the HTTP API is the only contract between them), so
// it is found on PATH, or at the path in APIC.
//
// The emulator is run from the aws-emulator command when that is on
// PATH, and otherwise with docker compose (examples/payments/compose.yaml).
// EVIC_EMULATOR=native or =compose insists on one; =running uses an
// emulator that is already up on port 9297.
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

const (
	project = "examples/payments"
	bus     = "payments"
)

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

	aws, stop, err := startEmulator()
	if err != nil {
		return err
	}
	defer stop()

	// The API first: it creates the bus evic is about to listen on.
	service, apiLog, apiURL, err := startAPI(api, aws)
	if err != nil {
		return err
	}
	defer func() { _ = service.Process.Kill() }()
	if err := healthy(apiURL + "/health"); err != nil {
		return fmt.Errorf("%w\napi: %s", err, apiLog)
	}
	serve, evicLog, evicURL, err := startEvic(evic, aws)
	if err != nil {
		return fmt.Errorf("%w\napi: %s", err, apiLog)
	}
	defer func() { _ = serve.Process.Kill() }() // a no-op once it has exited
	logs := func(err error) error { return fmt.Errorf("%w\nevic: %s\napi: %s", err, evicLog, apiLog) }
	if err := healthy(evicURL + "/v1/health"); err != nil {
		return logs(err)
	}

	for _, args := range [][]string{
		{"validate", "-C", project},
		{"fmt", "--check", "-C", project},
		{"test", "-C", project, "--tags", "~@mock", "--var", "evicUrl=" + evicURL, "--var", "baseUrl=" + apiURL},
	} {
		if err := step(apic, args...); err != nil {
			return logs(err)
		}
	}
	if err := interrupt(serve); err != nil {
		return logs(err)
	}
	for _, topic := range []string{"orders", "orders.fifo"} {
		if err := onTopic(evic, aws, topic); err != nil {
			return err
		}
	}
	if err := mocked(apic, evic); err != nil {
		return err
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

// startEvic runs evic serve --bus on a port of its own choosing and
// returns the base URL it announced on stderr, which it does only once
// its rule on the bus is live.
func startEvic(evic string, aws []string) (*exec.Cmd, *log, string, error) {
	out := &log{}
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the binary this script has just built
	serve := exec.Command(evic, "serve", "--json", "--bus", bus, "--addr", "127.0.0.1:0", "--contracts", filepath.Join(project, "asyncapi")) //nolint:gosec // the binary this script has just built
	serve.Env = aws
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

// mocked runs the scenarios that need no API and no bus: evic mock
// publishes events made from the example's contract when apic asks.
func mocked(apic, evic string) error {
	out := &log{}
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the binary this script has just built
	mock := exec.Command(evic, "mock", "--json", "--every", "0", "--addr", "127.0.0.1:0", "--contracts", filepath.Join(project, "asyncapi")) //nolint:gosec // the binary this script has just built
	mock.Stderr = out
	if err := mock.Start(); err != nil {
		return err
	}
	defer func() { _ = mock.Process.Kill() }() // a no-op once it has exited
	url, err := listening(out)
	if err != nil {
		return fmt.Errorf("evic mock did not start: %w\n%s", err, out)
	}
	if err := step(apic, "test", "-C", project, "--tags", "@mock", "--var", "evicUrl="+url); err != nil {
		return fmt.Errorf("%w\nevic mock: %s", err, out)
	}
	if err := interrupt(mock); err != nil {
		return fmt.Errorf("%w\nevic mock: %s", err, out)
	}
	return nil
}

// startAPI runs the example's API on a free port, publishing to the bus.
func startAPI(api string, aws []string) (*exec.Cmd, *log, string, error) {
	addr, err := freeAddr()
	if err != nil {
		return nil, nil, "", err
	}
	out := &log{}
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the binary this script has just built
	service := exec.Command(api) //nolint:gosec // the binary this script has just built
	service.Env = append(append([]string{}, aws...), "PAYMENTS_ADDR="+addr, "EVENT_BUS="+bus)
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
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- go, or the apic the person running the test named
	cmd := exec.Command(name, args...) //nolint:gosec // go, or the apic the person running the test named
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
	for range 900 {
		first, _, _ := strings.Cut(l.String(), "\n")
		var line struct{ Listening string }
		if json.Unmarshal([]byte(first), &line) == nil && line.Listening != "" {
			return line.Listening, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", errors.New("no listening line within 90s")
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
