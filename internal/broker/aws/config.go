package aws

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

// Settings is where AWS is and who evic is to it, resolved the way the
// AWS CLI resolves the same names: the environment first, then the
// shared credentials and config files.
type Settings struct {
	// Region is the one every call is signed for.
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	// Events, SQS and SNS are the services' endpoints.
	Events, SQS, SNS string
	// CABundle, when set, is a PEM file trusted beside the system's
	// roots: an emulator serving HTTPS signs with a CA of its own.
	CABundle string
}

// Resolve reads the settings from getenv and the shared files it names.
// Only static keys are understood: SSO, assumed roles, credential
// processes and instance metadata are not (website/src/content/docs/cli.md says how to bridge).
func Resolve(getenv func(string) string) (Settings, error) {
	profile := first(getenv("AWS_PROFILE"), "default")
	home, _ := os.UserHomeDir()
	credentials := section(first(getenv("AWS_SHARED_CREDENTIALS_FILE"), filepath.Join(home, ".aws", "credentials")), profile)
	configName := "profile " + profile
	if profile == "default" {
		configName = profile
	}
	config := section(first(getenv("AWS_CONFIG_FILE"), filepath.Join(home, ".aws", "config")), configName)

	s := Settings{
		Region:   first(getenv("AWS_REGION"), getenv("AWS_DEFAULT_REGION"), config["region"]),
		CABundle: first(getenv("AWS_CA_BUNDLE"), config["ca_bundle"]),
	}
	switch {
	case getenv("AWS_ACCESS_KEY_ID") != "" && getenv("AWS_SECRET_ACCESS_KEY") != "":
		s.AccessKeyID, s.SecretAccessKey, s.SessionToken = getenv("AWS_ACCESS_KEY_ID"), getenv("AWS_SECRET_ACCESS_KEY"), getenv("AWS_SESSION_TOKEN")
	case credentials["aws_access_key_id"] != "":
		s.AccessKeyID, s.SecretAccessKey, s.SessionToken = credentials["aws_access_key_id"], credentials["aws_secret_access_key"], credentials["aws_session_token"]
	default:
		s.AccessKeyID, s.SecretAccessKey, s.SessionToken = config["aws_access_key_id"], config["aws_secret_access_key"], config["aws_session_token"]
	}
	if s.AccessKeyID == "" || s.SecretAccessKey == "" {
		return Settings{}, errors.New("no AWS credentials: set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, or put static keys in the shared credentials file (evic does not read SSO, assumed-role or instance credentials)")
	}
	if s.Region == "" {
		return Settings{}, errors.New("no AWS region: set AWS_REGION")
	}
	// The region becomes part of a hostname requests are signed for.
	if strings.Trim(s.Region, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return Settings{}, errors.New("the AWS region is not a region's name: letters, digits and hyphens only")
	}
	everything := first(getenv("AWS_ENDPOINT_URL"), config["endpoint_url"])
	endpoint := func(variable, service string) string {
		return strings.TrimRight(first(getenv(variable), everything, regional(service, s.Region)), "/")
	}
	s.Events, s.SQS, s.SNS = endpoint("AWS_ENDPOINT_URL_EVENTBRIDGE", "events"), endpoint("AWS_ENDPOINT_URL_SQS", "sqs"), endpoint("AWS_ENDPOINT_URL_SNS", "sns")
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
// roots. The timeout outlasts the longest long poll. A redirect is not
// followed: AWS answers these calls where they are sent, and following
// one would carry the session token to wherever it pointed.
func (s Settings) httpClient() (*http.Client, error) {
	client := &http.Client{
		Timeout:       2 * MaxWait * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if s.CABundle == "" {
		return client, nil
	}
	pem, err := os.ReadFile(s.CABundle)
	if err != nil {
		return nil, fmt.Errorf("the CA bundle: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("the CA bundle %s holds no certificate", s.CABundle)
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
