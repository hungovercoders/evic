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
	apic := os.Getenv("APIC")
	if apic == "" {
		found, err := exec.LookPath("apic")
		if err != nil {
			return errors.New("apic is not on PATH: install it (https://apic.sh/getting-started/) or set APIC to its path")
		}
		apic = found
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

	// evic picks its own port and says which on stderr.
	evicLog := &log{}
	serve := exec.Command(evic, "serve", "--json", "--addr", "127.0.0.1:0", "--contracts", filepath.Join(project, "asyncapi")) //nolint:gosec // the binary this script has just built
	serve.Stderr = evicLog
	if err := serve.Start(); err != nil {
		return err
	}
	stopped := false
	defer func() {
		if !stopped {
			_ = serve.Process.Kill()
		}
	}()
	evicURL, err := listening(evicLog)
	if err != nil {
		return fmt.Errorf("evic did not start: %w\n%s", err, evicLog)
	}

	apiAddr, err := freeAddr()
	if err != nil {
		return err
	}
	apiLog := &log{}
	service := exec.Command(api) //nolint:gosec // the binary this script has just built
	service.Env = append(os.Environ(), "PAYMENTS_ADDR="+apiAddr, "EVENTS_URL="+evicURL+"/v1/ingest")
	service.Stderr = apiLog
	if err := service.Start(); err != nil {
		return err
	}
	defer func() { _ = service.Process.Kill() }()
	apiURL := "http://" + apiAddr
	for _, url := range []string{evicURL + "/v1/health", apiURL + "/health"} {
		if err := healthy(url); err != nil {
			return fmt.Errorf("%w\nevic: %s\napi: %s", err, evicLog, apiLog)
		}
	}

	vars := []string{"-C", project, "--var", "evicUrl=" + evicURL, "--var", "baseUrl=" + apiURL}
	for _, args := range [][]string{
		{"validate", "-C", project},
		{"fmt", "--check", "-C", project},
		append([]string{"test"}, vars...),
	} {
		if err := step(apic, args...); err != nil {
			return fmt.Errorf("%w\nevic: %s\napi: %s", err, evicLog, apiLog)
		}
	}

	// Ctrl-C is how evic is told to clean up; it must exit 0 when asked.
	// Windows has no interrupt to send a child, so it is killed there.
	stopped = true
	if runtime.GOOS == "windows" {
		return serve.Process.Kill()
	}
	if err := serve.Process.Signal(os.Interrupt); err != nil {
		return err
	}
	if err := serve.Wait(); err != nil {
		return fmt.Errorf("evic did not stop cleanly on interrupt: %w\n%s", err, evicLog)
	}
	fmt.Println("integration: ok")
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
