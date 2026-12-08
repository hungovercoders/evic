package eventbridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The get-vanilla case of AWS's published Signature Version 4 test suite.
func TestSignMatchesAWSsTestSuite(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.amazonaws.com/", nil)
	s := settings{region: "us-east-1", accessKeyID: "AKIDEXAMPLE", secretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	sign(req, nil, s, "service", time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, " +
		"SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization\n got %s\nwant %s", got, want)
	}
}

func TestSignCoversTheTokenTargetAndContentType(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://events.eu-west-2.amazonaws.com/", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "AWSEvents.PutRule")
	sign(req, []byte("{}"), settings{region: "eu-west-2", accessKeyID: "k", secretAccessKey: "s", sessionToken: "t"}, "events", time.Now())
	if req.Header.Get("X-Amz-Security-Token") != "t" {
		t.Error("the session token was not sent")
	}
	if auth := req.Header.Get("Authorization"); !strings.Contains(auth, "SignedHeaders=content-type;host;x-amz-date;x-amz-security-token;x-amz-target,") ||
		!strings.Contains(auth, "/eu-west-2/events/aws4_request") {
		t.Errorf("Authorization: %s", auth)
	}
}

// aws is a stand-in endpoint that records each call and answers from a
// table keyed by target.
func aws(t *testing.T, answers map[string]string) (*client, *[]map[string]any) {
	t.Helper()
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		target := r.Header.Get("X-Amz-Target")
		seen = append(seen, map[string]any{"target": target, "type": r.Header.Get("Content-Type"), "auth": r.Header.Get("Authorization"), "path": r.URL.Path, "body": body})
		answer, ok := answers[target]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"__type":"com.amazonaws.sqs#QueueDoesNotExist","message":"The specified queue does not exist."}`)
			return
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c, err := newClient(settings{region: "eu-west-2", accessKeyID: "k", secretAccessKey: "s", events: srv.URL, sqs: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c, &seen
}

func TestClientSpeaksBothJSONProtocols(t *testing.T) {
	c, seen := aws(t, map[string]string{
		"AWSEvents.PutRule":            `{"RuleArn":"arn:aws:events:eu-west-2:1:rule/b/evic-1"}`,
		"AWSEvents.PutTargets":         `{"FailedEntryCount":0,"FailedEntries":[]}`,
		"AWSEvents.PutEvents":          `{"FailedEntryCount":0,"Entries":[{"EventId":"e"}]}`,
		"AmazonSQS.CreateQueue":        `{"QueueUrl":"https://q/1/evic-1"}`,
		"AmazonSQS.GetQueueAttributes": `{"Attributes":{"QueueArn":"arn:aws:sqs:eu-west-2:1:evic-1"}}`,
		"AmazonSQS.ReceiveMessage":     `{"Messages":[{"Body":"{}","ReceiptHandle":"r1","MessageId":"m"}]}`,
		"AmazonSQS.DeleteMessageBatch": `{"Successful":[{"Id":"m0"}],"Failed":[]}`,
		"AmazonSQS.DeleteQueue":        ``,
		"AWSEvents.DeleteRule":         `{}`,
	})
	ctx := context.Background()
	if arn, err := c.PutRule(ctx, "b", "evic-1", everything); err != nil || arn != "arn:aws:events:eu-west-2:1:rule/b/evic-1" {
		t.Errorf("PutRule: %q %v", arn, err)
	}
	if err := c.PutTargets(ctx, "b", "evic-1", "evic", "arn:q"); err != nil {
		t.Errorf("PutTargets: %v", err)
	}
	if err := c.PutEvent(ctx, "b", "s", "T", "{}"); err != nil {
		t.Errorf("PutEvent: %v", err)
	}
	url, err := c.CreateQueue(ctx, "evic-1", map[string]string{"Policy": "{}"})
	if err != nil || url != "https://q/1/evic-1" {
		t.Errorf("CreateQueue: %q %v", url, err)
	}
	if arn, err := c.QueueARN(ctx, url); err != nil || arn != "arn:aws:sqs:eu-west-2:1:evic-1" {
		t.Errorf("QueueARN: %q %v", arn, err)
	}
	msgs, err := c.ReceiveMessages(ctx, url, 1)
	if err != nil || len(msgs) != 1 || msgs[0].Body != "{}" || msgs[0].Receipt != "r1" {
		t.Errorf("ReceiveMessages: %+v %v", msgs, err)
	}
	if err := c.DeleteMessages(ctx, url, []string{"r1"}); err != nil {
		t.Errorf("DeleteMessages: %v", err)
	}
	if err := c.DeleteQueue(ctx, url); err != nil {
		t.Errorf("DeleteQueue: %v", err)
	}
	if err := c.DeleteRule(ctx, "b", "evic-1"); err != nil {
		t.Errorf("DeleteRule: %v", err)
	}

	for _, call := range *seen {
		target := call["target"].(string)
		wantType, service := "application/x-amz-json-1.1", "/events/"
		if strings.HasPrefix(target, "AmazonSQS.") {
			wantType, service = "application/x-amz-json-1.0", "/sqs/"
		}
		if call["type"] != wantType || call["path"] != "/" || !strings.Contains(call["auth"].(string), service) {
			t.Errorf("%s: content type %v, path %v, auth %v", target, call["type"], call["path"], call["auth"])
		}
	}
	rule := (*seen)[0]["body"].(map[string]any)
	if rule["Name"] != "evic-1" || rule["EventBusName"] != "b" || rule["State"] != "ENABLED" || rule["EventPattern"] != everything {
		t.Errorf("PutRule sent %v", rule)
	}
	receive := (*seen)[5]["body"].(map[string]any)
	if receive["WaitTimeSeconds"] != float64(1) || receive["MaxNumberOfMessages"] != float64(10) {
		t.Errorf("ReceiveMessage sent %v", receive)
	}
}

func TestClientReadsRefusals(t *testing.T) {
	c, _ := aws(t, map[string]string{
		"AWSEvents.PutTargets":         `{"FailedEntryCount":1,"FailedEntries":[{"TargetId":"evic","ErrorCode":"ConcurrentModificationException","ErrorMessage":"busy"}]}`,
		"AWSEvents.PutEvents":          `{"FailedEntryCount":1,"Entries":[{"ErrorCode":"InternalFailure","ErrorMessage":"oops"}]}`,
		"AmazonSQS.DeleteMessageBatch": `{"Failed":[{"Id":"m0","Code":"ReceiptHandleIsInvalid","Message":"stale"}]}`,
		"AmazonSQS.GetQueueAttributes": `{"Attributes":{}}`,
	})
	ctx := context.Background()
	err := c.DeleteQueue(ctx, "https://q/1/gone")
	var refused *apiError
	if !errors.As(err, &refused) || refused.Code != "QueueDoesNotExist" || refused.Status != 400 || !gone(err) {
		t.Errorf("a missing queue: %v", err)
	}
	if !strings.Contains(err.Error(), "DeleteQueue: QueueDoesNotExist: The specified queue") {
		t.Errorf("the message: %v", err)
	}
	for name, err := range map[string]error{
		"PutTargets":     c.PutTargets(ctx, "b", "r", "evic", "arn"),
		"PutEvent":       c.PutEvent(ctx, "b", "s", "T", "{}"),
		"DeleteMessages": c.DeleteMessages(ctx, "u", []string{"r"}),
	} {
		if !errors.As(err, &refused) || gone(err) {
			t.Errorf("%s: a failed entry returned %v", name, err)
		}
	}
	if _, err := c.QueueARN(ctx, "u"); err == nil {
		t.Error("an answer with no QueueArn was accepted")
	}
	if gone(errors.New("connection reset")) || gone(nil) {
		t.Error("gone took something else for a missing resource")
	}
}

func env(pairs map[string]string) func(string) string {
	return func(name string) string { return pairs[name] }
}

func TestResolveFromTheEnvironment(t *testing.T) {
	none := filepath.Join(t.TempDir(), "none")
	base := map[string]string{"AWS_SHARED_CREDENTIALS_FILE": none, "AWS_CONFIG_FILE": none}
	with := func(more map[string]string) func(string) string {
		all := map[string]string{}
		for k, v := range base {
			all[k] = v
		}
		for k, v := range more {
			all[k] = v
		}
		return env(all)
	}
	s, err := resolve(with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s", "AWS_SESSION_TOKEN": "t", "AWS_DEFAULT_REGION": "eu-west-2"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.accessKeyID != "k" || s.secretAccessKey != "s" || s.sessionToken != "t" || s.region != "eu-west-2" ||
		s.events != "https://events.eu-west-2.amazonaws.com" || s.sqs != "https://sqs.eu-west-2.amazonaws.com" {
		t.Errorf("resolved %+v", s)
	}

	s, _ = resolve(with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s", "AWS_REGION": "cn-north-1", "AWS_DEFAULT_REGION": "x"}))
	if s.events != "https://events.cn-north-1.amazonaws.com.cn" {
		t.Errorf("the China partition: %s", s.events)
	}

	// An emulator: one endpoint for everything, or one per service.
	s, _ = resolve(with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s", "AWS_REGION": "r",
		"AWS_ENDPOINT_URL": "http://localhost:4566/", "AWS_ENDPOINT_URL_SQS": "http://localhost:9324"}))
	if s.events != "http://localhost:4566" || s.sqs != "http://localhost:9324" {
		t.Errorf("endpoints: %s %s", s.events, s.sqs)
	}

	for name, getenv := range map[string]func(string) string{
		"no credentials": with(map[string]string{"AWS_REGION": "r"}),
		"half a key":     with(map[string]string{"AWS_REGION": "r", "AWS_ACCESS_KEY_ID": "k"}),
		"no region":      with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s"}),
	} {
		if _, err := resolve(getenv); err == nil {
			t.Errorf("%s: resolved", name)
		}
	}
}

func TestResolveFromTheSharedFiles(t *testing.T) {
	dir := t.TempDir()
	credentials, config := filepath.Join(dir, "credentials"), filepath.Join(dir, "config")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(credentials, "# a comment\n[default]\naws_access_key_id = dk\naws_secret_access_key = ds\n\n[ci]\naws_access_key_id=ck\naws_secret_access_key=cs\naws_session_token = ct\n")
	write(config, "[default]\nregion = us-east-1\nendpoint_url = https://127.0.0.1:9297\nca_bundle = /tmp/ca.pem\ns3 =\n  region = nested-is-not-ours\n\n[profile ci]\nregion = eu-west-1\n")
	files := map[string]string{"AWS_SHARED_CREDENTIALS_FILE": credentials, "AWS_CONFIG_FILE": config}

	s, err := resolve(env(files))
	if err != nil {
		t.Fatal(err)
	}
	if s.accessKeyID != "dk" || s.secretAccessKey != "ds" || s.region != "us-east-1" || s.caBundle != "/tmp/ca.pem" ||
		s.events != "https://127.0.0.1:9297" || s.sqs != "https://127.0.0.1:9297" {
		t.Errorf("the default profile: %+v", s)
	}

	files["AWS_PROFILE"] = "ci"
	s, err = resolve(env(files))
	if err != nil || s.accessKeyID != "ck" || s.sessionToken != "ct" || s.region != "eu-west-1" || s.events != "https://events.eu-west-1.amazonaws.com" {
		t.Errorf("the ci profile: %+v %v", s, err)
	}

	// The environment wins over the files.
	files["AWS_ACCESS_KEY_ID"], files["AWS_SECRET_ACCESS_KEY"], files["AWS_REGION"], files["AWS_CA_BUNDLE"] = "ek", "es", "ap-south-1", "/env.pem"
	s, _ = resolve(env(files))
	if s.accessKeyID != "ek" || s.sessionToken != "" || s.region != "ap-south-1" || s.caBundle != "/env.pem" {
		t.Errorf("environment over files: %+v", s)
	}

	// Keys may live in the config file instead.
	write(config, "[default]\nregion=r\naws_access_key_id=fk\naws_secret_access_key=fs\n")
	s, err = resolve(env(map[string]string{"AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "none"), "AWS_CONFIG_FILE": config}))
	if err != nil || s.accessKeyID != "fk" {
		t.Errorf("keys in the config file: %+v %v", s, err)
	}
}

func TestCABundle(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{}`) }))
	defer srv.Close()
	s := settings{region: "r", accessKeyID: "k", secretAccessKey: "s", events: srv.URL, sqs: srv.URL}

	c, _ := newClient(s)
	if err := c.DeleteRule(context.Background(), "b", "r"); err == nil {
		t.Error("a server signed by an unknown CA was trusted without a bundle")
	}

	dir := t.TempDir()
	s.caBundle = filepath.Join(dir, "ca.pem")
	pemBytes := "-----BEGIN CERTIFICATE-----\n" + base64.StdEncoding.EncodeToString(srv.Certificate().Raw) + "\n-----END CERTIFICATE-----\n"
	if err := os.WriteFile(s.caBundle, []byte(pemBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := newClient(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteRule(context.Background(), "b", "r"); err != nil {
		t.Errorf("with the bundle: %v", err)
	}

	for name, text := range map[string]string{"missing.pem": "", "empty.pem": "not a certificate"} {
		s.caBundle = filepath.Join(dir, name)
		if text != "" {
			_ = os.WriteFile(s.caBundle, []byte(text), 0o600)
		}
		if _, err := newClient(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
