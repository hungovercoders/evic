package eventbridge

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// settings is where AWS is and who evic is to it, resolved the way the
// AWS CLI resolves the same names: the environment first, then the
// shared credentials and config files.
type settings struct {
	region          string
	accessKeyID     string
	secretAccessKey string
	sessionToken    string
	// events and sqs are the two services' endpoints.
	events, sqs string
	// caBundle, when set, is a PEM file trusted beside the system's
	// roots: an emulator serving HTTPS signs with a CA of its own.
	caBundle string
}

// resolve reads the settings from getenv and the shared files it names.
// Only static keys are understood: SSO, assumed roles, credential
// processes and instance metadata are not (website/src/content/docs/cli.md says how to bridge).
func resolve(getenv func(string) string) (settings, error) {
	profile := first(getenv("AWS_PROFILE"), "default")
	home, _ := os.UserHomeDir()
	credentials := section(first(getenv("AWS_SHARED_CREDENTIALS_FILE"), filepath.Join(home, ".aws", "credentials")), profile)
	configName := "profile " + profile
	if profile == "default" {
		configName = profile
	}
	config := section(first(getenv("AWS_CONFIG_FILE"), filepath.Join(home, ".aws", "config")), configName)

	s := settings{
		region:   first(getenv("AWS_REGION"), getenv("AWS_DEFAULT_REGION"), config["region"]),
		caBundle: first(getenv("AWS_CA_BUNDLE"), config["ca_bundle"]),
	}
	switch {
	case getenv("AWS_ACCESS_KEY_ID") != "" && getenv("AWS_SECRET_ACCESS_KEY") != "":
		s.accessKeyID, s.secretAccessKey, s.sessionToken = getenv("AWS_ACCESS_KEY_ID"), getenv("AWS_SECRET_ACCESS_KEY"), getenv("AWS_SESSION_TOKEN")
	case credentials["aws_access_key_id"] != "":
		s.accessKeyID, s.secretAccessKey, s.sessionToken = credentials["aws_access_key_id"], credentials["aws_secret_access_key"], credentials["aws_session_token"]
	default:
		s.accessKeyID, s.secretAccessKey, s.sessionToken = config["aws_access_key_id"], config["aws_secret_access_key"], config["aws_session_token"]
	}
	if s.accessKeyID == "" || s.secretAccessKey == "" {
		return settings{}, errors.New("no AWS credentials: set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, or put static keys in the shared credentials file (evic does not read SSO, assumed-role or instance credentials)")
	}
	if s.region == "" {
		return settings{}, errors.New("no AWS region: set AWS_REGION")
	}
	everything := first(getenv("AWS_ENDPOINT_URL"), config["endpoint_url"])
	s.events = strings.TrimRight(first(getenv("AWS_ENDPOINT_URL_EVENTBRIDGE"), everything, regional("events", s.region)), "/")
	s.sqs = strings.TrimRight(first(getenv("AWS_ENDPOINT_URL_SQS"), everything, regional("sqs", s.region)), "/")
	return s, nil
}

// regional is a service's public endpoint in a region.
func regional(service, region string) string {
	suffix := "amazonaws.com"
	if strings.HasPrefix(region, "cn-") {
		suffix = "amazonaws.com.cn"
	}
	return "https://" + service + "." + region + "." + suffix
}

// httpClient trusts the CA bundle, if there is one, beside the system's
// roots. The timeout outlasts the longest long poll.
func (s settings) httpClient() (*http.Client, error) {
	client := &http.Client{Timeout: 2 * maxWait * time.Second}
	if s.caBundle == "" {
		return client, nil
	}
	pem, err := os.ReadFile(s.caBundle)
	if err != nil {
		return nil, fmt.Errorf("the CA bundle: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("the CA bundle %s holds no certificate", s.caBundle)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	client.Transport = transport
	return client, nil
}

// section reads one [name] section of an AWS shared file as its top-level
// key = value lines. A file that is not there is an empty section.
func section(path, name string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path) //nolint:gosec // the user's own AWS file, named by the standard variables
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	in := false
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := scan.Text()
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "" || trimmed[0] == '#' || trimmed[0] == ';':
		case trimmed[0] == '[':
			in = strings.TrimSpace(strings.Trim(trimmed, "[]")) == name
		case in && line == strings.TrimLeft(line, " \t"): // an indented line belongs to a nested setting
			if key, value, ok := strings.Cut(trimmed, "="); ok {
				out[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
			}
		}
	}
	return out
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
