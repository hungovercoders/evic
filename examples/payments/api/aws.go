package main

// The API's side of EventBridge: PutEvents, and creating the example's
// bus. A real service would use the AWS SDK for this; the example signs
// its own requests so that evic's module needs no SDK to build it.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// bus publishes to one EventBridge event bus.
type bus struct {
	name, endpoint, region string
	keyID, secret, token   string
	http                   *http.Client
}

// newBus reads where AWS is from the names the AWS CLI reads: the
// environment first, then the default profile of the shared files, which
// is where the AWS Emulator writes its endpoint, keys and CA.
func newBus(name string) (*bus, error) {
	home, _ := os.UserHomeDir()
	credentials := profile(env("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(home, ".aws", "credentials")))
	config := profile(env("AWS_CONFIG_FILE", filepath.Join(home, ".aws", "config")))
	b := &bus{
		name:   name,
		region: env("AWS_REGION", env("AWS_DEFAULT_REGION", config["region"])),
		keyID:  os.Getenv("AWS_ACCESS_KEY_ID"), secret: os.Getenv("AWS_SECRET_ACCESS_KEY"), token: os.Getenv("AWS_SESSION_TOKEN"),
		http: &http.Client{Timeout: 10 * time.Second},
	}
	if b.keyID == "" || b.secret == "" {
		b.keyID, b.secret, b.token = credentials["aws_access_key_id"], credentials["aws_secret_access_key"], credentials["aws_session_token"]
	}
	if b.keyID == "" || b.secret == "" || b.region == "" {
		return nil, errors.New("AWS credentials and a region are needed: see examples/payments/README.md")
	}
	b.endpoint = strings.TrimRight(env("AWS_ENDPOINT_URL_EVENTBRIDGE", env("AWS_ENDPOINT_URL", config["endpoint_url"])), "/")
	if b.endpoint == "" {
		b.endpoint = "https://events." + b.region + ".amazonaws.com"
	}
	if ca := env("AWS_CA_BUNDLE", config["ca_bundle"]); ca != "" {
		pem, err := os.ReadFile(ca) //nolint:gosec // the CA bundle the standard variable names
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pool.AppendCertsFromPEM(pem)
		b.http.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	}
	return b, nil
}

// create makes the bus if it is not there, as the example's
// infrastructure would have.
func (b *bus) create(ctx context.Context) error {
	err := b.call(ctx, "CreateEventBus", map[string]string{"Name": b.name}, nil)
	if err != nil && strings.Contains(err.Error(), "ResourceAlreadyExistsException") {
		return nil
	}
	return err
}

// put publishes one event: detailType is its name and detail its payload.
func (b *bus) put(ctx context.Context, source, detailType string, detail any) error {
	payload, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	var out struct {
		Entries []struct{ ErrorCode, ErrorMessage string }
	}
	err = b.call(ctx, "PutEvents", map[string]any{"Entries": []map[string]string{
		{"EventBusName": b.name, "Source": source, "DetailType": detailType, "Detail": string(payload)},
	}}, &out)
	if err == nil && len(out.Entries) > 0 && out.Entries[0].ErrorCode != "" {
		err = fmt.Errorf("%s: %s", out.Entries[0].ErrorCode, out.Entries[0].ErrorMessage)
	}
	return err
}

func (b *bus) call(ctx context.Context, op string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint+"/", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "AWSEvents."+op)
	b.sign(req, body, time.Now().UTC())
	resp, err := b.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s: %s: %s", op, resp.Status, raw)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// sign adds AWS Signature Version 4 headers for the "events" service.
func (b *bus) sign(req *http.Request, body []byte, now time.Time) {
	stamp := now.Format("20060102T150405Z")
	req.Header.Set("X-Amz-Date", stamp)
	names := []string{"content-type", "host", "x-amz-date"}
	values := map[string]string{"content-type": req.Header.Get("Content-Type"), "host": req.URL.Host, "x-amz-date": stamp, "x-amz-target": req.Header.Get("X-Amz-Target")}
	if b.token != "" {
		req.Header.Set("X-Amz-Security-Token", b.token)
		names, values["x-amz-security-token"] = append(names, "x-amz-security-token"), b.token
	}
	names = append(names, "x-amz-target") // already in alphabetical order
	var headers strings.Builder
	for _, name := range names {
		headers.WriteString(name + ":" + values[name] + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{"POST", "/", "", headers.String(), signed, sum(body)}, "\n")
	scope := stamp[:8] + "/" + b.region + "/events/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + sum([]byte(canonical))
	key := []byte("AWS4" + b.secret)
	for _, part := range []string{stamp[:8], b.region, "events", "aws4_request", toSign} {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(part))
		key = h.Sum(nil)
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+b.keyID+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(key))
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// profile reads the [default] section of an AWS shared file.
func profile(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path) //nolint:gosec // the user's own AWS file, named by the standard variables
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	in := false
	for scan := bufio.NewScanner(f); scan.Scan(); {
		line := scan.Text()
		if strings.HasPrefix(line, "[") {
			in = strings.TrimSpace(line) == "[default]"
		} else if key, value, ok := strings.Cut(line, "="); ok && in && line == strings.TrimLeft(line, " \t") {
			out[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return out
}
