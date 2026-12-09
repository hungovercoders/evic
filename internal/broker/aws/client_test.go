package aws

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The get-vanilla case of AWS's published Signature Version 4 test suite.
func TestSignMatchesAWSsTestSuite(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.amazonaws.com/", nil)
	s := Settings{Region: "us-east-1", AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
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
	sign(req, []byte("{}"), Settings{Region: "eu-west-2", AccessKeyID: "k", SecretAccessKey: "s", SessionToken: "t"}, "events", time.Now())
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
func endpoint(t *testing.T, answers map[string]string) (*Client, *[]map[string]any) {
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
			_, _ = io.WriteString(w, `{"__type":"com.amazonaws.SQS#QueueDoesNotExist","message":"The specified queue does not exist."}`)
			return
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(Settings{Region: "eu-west-2", AccessKeyID: "k", SecretAccessKey: "s", Events: srv.URL, SQS: srv.URL, SNS: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c, &seen
}

func TestClientSpeaksSQS(t *testing.T) {
	c, seen := endpoint(t, map[string]string{
		"AmazonSQS.CreateQueue":        `{"QueueUrl":"https://q/1/evic-1"}`,
		"AmazonSQS.GetQueueAttributes": `{"Attributes":{"QueueArn":"arn:aws:sqs:eu-west-2:1:evic-1"}}`,
		"AmazonSQS.ReceiveMessage":     `{"Messages":[{"Body":"{}","ReceiptHandle":"r1","MessageId":"m","MessageAttributes":{"ce-type":{"StringValue":"OrderPlaced","DataType":"String"}}}]}`,
		"AmazonSQS.DeleteMessageBatch": `{"Successful":[{"Id":"m0"}],"Failed":[]}`,
		"AmazonSQS.DeleteQueue":        ``,
	})
	ctx := context.Background()
	url, err := c.CreateQueue(ctx, "evic-1", map[string]string{"Policy": "{}"})
	if err != nil || url != "https://q/1/evic-1" {
		t.Errorf("CreateQueue: %q %v", url, err)
	}
	if arn, err := c.QueueARN(ctx, url); err != nil || arn != "arn:aws:sqs:eu-west-2:1:evic-1" {
		t.Errorf("QueueARN: %q %v", arn, err)
	}
	msgs, err := c.ReceiveMessages(ctx, url, 1)
	if err != nil || len(msgs) != 1 || msgs[0].Body != "{}" || msgs[0].Receipt != "r1" || msgs[0].Attributes["ce-type"].StringValue != "OrderPlaced" {
		t.Errorf("ReceiveMessages: %+v %v", msgs, err)
	}
	if err := c.DeleteMessages(ctx, url, []string{"r1"}); err != nil {
		t.Errorf("DeleteMessages: %v", err)
	}
	if err := c.DeleteQueue(ctx, url); err != nil {
		t.Errorf("DeleteQueue: %v", err)
	}
	for _, call := range *seen {
		if call["type"] != "application/x-amz-json-1.0" || call["path"] != "/" || !strings.Contains(call["auth"].(string), "/sqs/") {
			t.Errorf("%s: content type %v, path %v, auth %v", call["target"], call["type"], call["path"], call["auth"])
		}
	}
	receive := (*seen)[2]["body"].(map[string]any)
	if receive["WaitTimeSeconds"] != float64(1) || receive["MaxNumberOfMessages"] != float64(10) || fmt.Sprint(receive["MessageAttributeNames"]) != "[All]" {
		t.Errorf("ReceiveMessage sent %v", receive)
	}
}

func TestClientReadsRefusals(t *testing.T) {
	c, _ := endpoint(t, map[string]string{
		"AmazonSQS.DeleteMessageBatch": `{"Failed":[{"Id":"m0","Code":"ReceiptHandleIsInvalid","Message":"stale"}]}`,
		"AmazonSQS.GetQueueAttributes": `{"Attributes":{}}`,
	})
	ctx := context.Background()
	err := c.DeleteQueue(ctx, "https://q/1/gone")
	var refused *Error
	if !errors.As(err, &refused) || refused.Code != "QueueDoesNotExist" || refused.Status != 400 || !Gone(err) || !Refused(err) {
		t.Errorf("a missing queue: %v", err)
	}
	if !strings.Contains(err.Error(), "DeleteQueue: QueueDoesNotExist: The specified queue") {
		t.Errorf("the message: %v", err)
	}
	if err := c.DeleteMessages(ctx, "u", []string{"r"}); !errors.As(err, &refused) || Gone(err) {
		t.Errorf("a failed entry returned %v", err)
	}
	if _, err := c.QueueARN(ctx, "u"); err == nil {
		t.Error("an answer with no QueueArn was accepted")
	}
	if Gone(errors.New("connection reset")) || Gone(nil) || Refused(errors.New("connection reset")) {
		t.Error("something else was taken for a refusal")
	}
}

// SNS speaks the query protocol: a form out, XML back.
func TestClientSpeaksTheQueryProtocol(t *testing.T) {
	var form url.Values
	var contentType, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form, contentType, auth = r.PostForm, r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		if r.PostForm.Get("Action") == "Unsubscribe" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<ErrorResponse xmlns="http://sns.amazonaws.com/doc/2010-03-31/"><Error><Type>Sender</Type><Code>NotFound</Code><Message>Subscription does not exist</Message></Error><RequestId>r</RequestId></ErrorResponse>`)
			return
		}
		_, _ = io.WriteString(w, `<SubscribeResponse xmlns="http://sns.amazonaws.com/doc/2010-03-31/"><SubscribeResult><SubscriptionArn>arn:aws:sns:eu-west-2:1:orders:abc</SubscriptionArn></SubscribeResult><ResponseMetadata><RequestId>r</RequestId></ResponseMetadata></SubscribeResponse>`)
	}))
	defer srv.Close()
	c, err := NewClient(Settings{Region: "eu-west-2", AccessKeyID: "k", SecretAccessKey: "s", SNS: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ARN string `xml:"SubscribeResult>SubscriptionArn"`
	}
	err = c.Query(context.Background(), srv.URL, "sns", "2010-03-31", "Subscribe", map[string]string{"TopicArn": "arn:aws:sns:eu-west-2:1:orders", "Protocol": "sqs"}, &out)
	if err != nil || out.ARN != "arn:aws:sns:eu-west-2:1:orders:abc" {
		t.Errorf("Subscribe: %q %v", out.ARN, err)
	}
	if form.Get("Action") != "Subscribe" || form.Get("Version") != "2010-03-31" || form.Get("TopicArn") != "arn:aws:sns:eu-west-2:1:orders" || form.Get("Protocol") != "sqs" {
		t.Errorf("the form: %v", form)
	}
	if !strings.HasPrefix(contentType, "application/x-www-form-urlencoded") || !strings.Contains(auth, "/eu-west-2/sns/aws4_request") || !strings.Contains(auth, "SignedHeaders=content-type;host;x-amz-date,") {
		t.Errorf("content type %q, auth %q", contentType, auth)
	}

	err = c.Query(context.Background(), srv.URL, "sns", "2010-03-31", "Unsubscribe", map[string]string{"SubscriptionArn": "x"}, nil)
	var refused *Error
	if !errors.As(err, &refused) || refused.Code != "NotFound" || refused.Status != 404 || refused.Message != "Subscription does not exist" || !Gone(err) {
		t.Errorf("a refusal: %v", err)
	}
}

func TestQueuePolicyNamesTheOneSender(t *testing.T) {
	policy := QueuePolicy("sns.amazonaws.com", "arn:aws:sns:eu-west-2:123456789012:orders", "evic-1")
	for _, want := range []string{`"Service":"sns.amazonaws.com"`, `"Resource":"arn:aws:sqs:eu-west-2:123456789012:evic-1"`, `"aws:SourceArn":"arn:aws:sns:eu-west-2:123456789012:orders"`, `"Action":"sqs:SendMessage"`} {
		if !strings.Contains(policy, want) {
			t.Errorf("the policy lacks %s: %s", want, policy)
		}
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
	s, err := Resolve(with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s", "AWS_SESSION_TOKEN": "t", "AWS_DEFAULT_REGION": "eu-west-2"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.AccessKeyID != "k" || s.SecretAccessKey != "s" || s.SessionToken != "t" || s.Region != "eu-west-2" ||
		s.Events != "https://events.eu-west-2.amazonaws.com" || s.SQS != "https://sqs.eu-west-2.amazonaws.com" || s.SNS != "https://sns.eu-west-2.amazonaws.com" {
		t.Errorf("resolved %+v", s)
	}

	s, _ = Resolve(with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s", "AWS_REGION": "cn-north-1", "AWS_DEFAULT_REGION": "x"}))
	if s.Events != "https://events.cn-north-1.amazonaws.com.cn" {
		t.Errorf("the China partition: %s", s.Events)
	}

	// An emulator: one endpoint for everything, or one per service.
	s, _ = Resolve(with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s", "AWS_REGION": "r",
		"AWS_ENDPOINT_URL": "http://localhost:4566/", "AWS_ENDPOINT_URL_SQS": "http://localhost:9324"}))
	if s.Events != "http://localhost:4566" || s.SQS != "http://localhost:9324" {
		t.Errorf("endpoints: %s %s", s.Events, s.SQS)
	}

	for name, getenv := range map[string]func(string) string{
		"no credentials": with(map[string]string{"AWS_REGION": "r"}),
		"half a key":     with(map[string]string{"AWS_REGION": "r", "AWS_ACCESS_KEY_ID": "k"}),
		"no region":      with(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s"}),
	} {
		if _, err := Resolve(getenv); err == nil {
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

	s, err := Resolve(env(files))
	if err != nil {
		t.Fatal(err)
	}
	if s.AccessKeyID != "dk" || s.SecretAccessKey != "ds" || s.Region != "us-east-1" || s.CABundle != "/tmp/ca.pem" ||
		s.Events != "https://127.0.0.1:9297" || s.SQS != "https://127.0.0.1:9297" {
		t.Errorf("the default profile: %+v", s)
	}

	files["AWS_PROFILE"] = "ci"
	s, err = Resolve(env(files))
	if err != nil || s.AccessKeyID != "ck" || s.SessionToken != "ct" || s.Region != "eu-west-1" || s.Events != "https://events.eu-west-1.amazonaws.com" {
		t.Errorf("the ci profile: %+v %v", s, err)
	}

	// The environment wins over the files.
	files["AWS_ACCESS_KEY_ID"], files["AWS_SECRET_ACCESS_KEY"], files["AWS_REGION"], files["AWS_CA_BUNDLE"] = "ek", "es", "ap-south-1", "/env.pem"
	s, _ = Resolve(env(files))
	if s.AccessKeyID != "ek" || s.SessionToken != "" || s.Region != "ap-south-1" || s.CABundle != "/env.pem" {
		t.Errorf("environment over files: %+v", s)
	}

	// Keys may live in the config file instead.
	write(config, "[default]\nregion=r\naws_access_key_id=fk\naws_secret_access_key=fs\n")
	s, err = Resolve(env(map[string]string{"AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "none"), "AWS_CONFIG_FILE": config}))
	if err != nil || s.AccessKeyID != "fk" {
		t.Errorf("keys in the config file: %+v %v", s, err)
	}
}

func TestCABundle(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{}`) }))
	defer srv.Close()
	s := Settings{Region: "r", AccessKeyID: "k", SecretAccessKey: "s", Events: srv.URL, SQS: srv.URL, SNS: srv.URL}

	c, _ := NewClient(s)
	if err := c.DeleteQueue(context.Background(), "u"); err == nil {
		t.Error("a server signed by an unknown CA was trusted without a bundle")
	}

	dir := t.TempDir()
	s.CABundle = filepath.Join(dir, "ca.pem")
	pemBytes := "-----BEGIN CERTIFICATE-----\n" + base64.StdEncoding.EncodeToString(srv.Certificate().Raw) + "\n-----END CERTIFICATE-----\n"
	if err := os.WriteFile(s.CABundle, []byte(pemBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteQueue(context.Background(), "u"); err != nil {
		t.Errorf("with the bundle: %v", err)
	}

	for name, text := range map[string]string{"missing.pem": "", "empty.pem": "not a certificate"} {
		s.CABundle = filepath.Join(dir, name)
		if text != "" {
			_ = os.WriteFile(s.CABundle, []byte(text), 0o600)
		}
		if _, err := NewClient(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
