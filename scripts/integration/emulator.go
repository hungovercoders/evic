package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// composePort is the port examples/payments/compose.yaml publishes.
const composePort = "9297"

// startEmulator brings up the AWS Emulator and returns the environment a
// process needs to use it, and a function that stops it. The emulator
// serves HTTPS with a CA of its own and wants requests signed with keys
// it makes up each run; it writes all three, and its endpoint, under
// ~/.aws/emulator/<port>/, in the AWS shared-file format evic and the
// example API both read.
func startEmulator() (env []string, stop func(), err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	mode := os.Getenv("EVIC_EMULATOR")
	if mode == "" {
		mode = "compose"
		if _, err := exec.LookPath("aws-emulator"); err == nil {
			mode = "native"
		}
	}
	port, stop := composePort, func() {}
	switch mode {
	case "running":
	case "native":
		port, stop, err = startNative()
	case "compose":
		stop, err = startCompose(home)
	default:
		err = fmt.Errorf("EVIC_EMULATOR=%s: want native, compose or running", mode)
	}
	if err != nil {
		return nil, nil, err
	}
	files := filepath.Join(home, ".aws", "emulator", port)
	if err := emulatorReady(files, port); err != nil {
		stop()
		return nil, nil, err
	}
	fmt.Printf("integration: the AWS Emulator (%s) is up on port %s\n", mode, port)

	// Whatever AWS settings this shell has must not reach the emulator's
	// clients: its files say everything.
	for _, pair := range os.Environ() {
		if !strings.HasPrefix(pair, "AWS_") {
			env = append(env, pair)
		}
	}
	env = append(env,
		"AWS_CONFIG_FILE="+filepath.Join(files, "config"),
		"AWS_SHARED_CREDENTIALS_FILE="+filepath.Join(files, "emulator_credentials"))
	return env, stop, nil
}

// startNative runs the installed emulator on a free port, telemetry off.
func startNative() (port string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	port = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	out := &log{}
	emulator := exec.Command("aws-emulator", "-p", port, "-t", "off") //nolint:gosec // a fixed command; the port is this script's own
	emulator.Stdout, emulator.Stderr = out, out
	if err := emulator.Start(); err != nil {
		return "", nil, err
	}
	return port, func() {
		// It deletes its files and stops cleanly on an interrupt.
		_ = emulator.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = emulator.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = emulator.Process.Kill()
		}
	}, nil
}

// startCompose builds and runs the emulator's container. The container
// writes its files into ~/.aws/emulator as this user, so the directory
// has to exist first: Docker would create it owned by root.
func startCompose(home string) (stop func(), err error) {
	if err := os.MkdirAll(filepath.Join(home, ".aws", "emulator"), 0o700); err != nil {
		return nil, err
	}
	arch := "x86_64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	file := filepath.Join(project, "compose.yaml")
	compose := func(args ...string) error {
		cmd := exec.Command("docker", append([]string{"compose", "-f", file}, args...)...) //nolint:gosec // fixed arguments
		cmd.Env = append(os.Environ(), "EMULATOR_ARCH="+arch,
			"EMULATOR_UID="+strconv.Itoa(os.Getuid()), "EMULATOR_GID="+strconv.Itoa(os.Getgid()))
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		fmt.Println("$ docker compose -f", file, strings.Join(args, " "))
		return cmd.Run()
	}
	stop = func() { _ = compose("down", "--timeout", "10") }
	if err := compose("up", "--detach", "--build"); err != nil {
		stop()
		return nil, fmt.Errorf("docker compose up: %w", err)
	}
	return stop, nil
}

// emulatorReady waits for the emulator's files and then its health route.
func emulatorReady(files, port string) error {
	ca := filepath.Join(files, "ca.pem")
	deadline := time.Now().Add(90 * time.Second)
	var client *http.Client
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		if client == nil {
			pem, err := os.ReadFile(ca) //nolint:gosec // the emulator's own CA file
			pool := x509.NewCertPool()
			if err != nil || !pool.AppendCertsFromPEM(pem) {
				continue
			}
			client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
		}
		resp, err := client.Get("https://127.0.0.1:" + port + "/__admin/health")
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
	}
	return errors.New("the AWS Emulator was not healthy within 90s (looked for " + ca + ")")
}
