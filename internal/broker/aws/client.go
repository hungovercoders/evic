// Package aws is what evic's AWS adapters share: where AWS is and who
// evic is to it, Signature Version 4, the JSON and query protocols over
// signed HTTPS, and the SQS queue both adapters listen through. It is
// written against the standard library: there is no SDK in evic. An
// emulator is reached the way the AWS CLI reaches one, through
// AWS_ENDPOINT_URL (and AWS_CA_BUNDLE if it serves HTTPS).
package aws

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// MaxWait is SQS's longest long poll, in seconds.
const MaxWait = 20

// Error is AWS refusing a call.
type Error struct {
	Op      string
	Code    string
	Message string
	Status  int
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Op, e.Code, e.Status)
	}
	return fmt.Sprintf("%s: %s: %s", e.Op, e.Code, e.Message)
}

// Refused reports whether AWS answered and said no, as opposed to a
// timeout or a dropped connection, after which the call may have worked.
func Refused(err error) bool {
	var refused *Error
	return errors.As(err, &refused)
}

// Gone reports an error that says the thing is not there, which to a
// clean-up is the same as having removed it.
func Gone(err error) bool {
	var refused *Error
	if !errors.As(err, &refused) {
		return false
	}
	switch refused.Code {
	case "ResourceNotFoundException", "QueueDoesNotExist", "AWS.SimpleQueueService.NonExistentQueue", "NotFound":
		return true
	}
	return false
}

// Client speaks to AWS over signed HTTPS.
type Client struct {
	Settings Settings
	http     *http.Client
	now      func() time.Time
}

// New returns a client configured from the environment and the AWS
// shared files.
func New() (*Client, error) {
	s, err := Resolve(os.Getenv)
	if err != nil {
		return nil, err
	}
	return NewClient(s)
}

// NewClient returns a client for the settings.
func NewClient(s Settings) (*Client, error) {
	httpClient, err := s.httpClient()
	if err != nil {
		return nil, err
	}
	return &Client{Settings: s, http: httpClient, now: time.Now}, nil
}

// JSON makes a call in one of the AWS JSON protocols: contentType says
// which, and target is the X-Amz-Target header. service is the name the
// request is signed for.
func (c *Client) JSON(ctx context.Context, endpoint, service, contentType, target, op string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	raw, status, err := c.post(ctx, endpoint, service, op, body, map[string]string{"Content-Type": contentType, "X-Amz-Target": target})
	if err != nil {
		return err
	}
	if status >= 300 {
		return jsonRefusal(op, status, raw)
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: reading the answer: %w", op, err)
	}
	return nil
}

// Query makes a call in the AWS query protocol, which SNS speaks: the
// parameters go as a form and the answer comes back as XML, read into
// out when it is not nil.
func (c *Client) Query(ctx context.Context, endpoint, service, version, op string, params map[string]string, out any) error {
	form := url.Values{"Action": {op}, "Version": {version}}
	for name, value := range params {
		form.Set(name, value)
	}
	raw, status, err := c.post(ctx, endpoint, service, op, []byte(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded; charset=utf-8"})
	if err != nil {
		return err
	}
	if status >= 300 {
		return xmlRefusal(op, status, raw)
	}
	if out == nil {
		return nil
	}
	if err := xml.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: reading the answer: %w", op, err)
	}
	return nil
}

// largestAnswer is the most of one answer evic reads: ten messages of
// the largest size SQS carries, encoded, with room to spare.
const largestAnswer = 32 << 20

func (c *Client) post(ctx context.Context, endpoint, service, op string, body []byte, headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/", bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	sign(req, body, c.Settings, service, c.now())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, largestAnswer+1))
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	if len(raw) > largestAnswer {
		return nil, 0, fmt.Errorf("%s: the answer is larger than the %d MiB evic will read", op, largestAnswer>>20)
	}
	return raw, resp.StatusCode, nil
}

// jsonRefusal reads a JSON-protocol error: the code is the part of
// __type after any "#".
func jsonRefusal(op string, status int, raw []byte) error {
	var body struct {
		Type    string `json:"__type"`
		Message string `json:"message"`
		Upper   string `json:"Message"`
	}
	_ = json.Unmarshal(raw, &body)
	code := body.Type
	if i := strings.LastIndex(code, "#"); i >= 0 {
		code = code[i+1:]
	}
	return refusal(op, status, code, first(body.Message, body.Upper))
}

// xmlRefusal reads a query-protocol error: an ErrorResponse holding an
// Error with a Code and a Message.
func xmlRefusal(op string, status int, raw []byte) error {
	var body struct {
		Code    string `xml:"Error>Code"`
		Message string `xml:"Error>Message"`
	}
	_ = xml.Unmarshal(raw, &body)
	return refusal(op, status, body.Code, body.Message)
}

func refusal(op string, status int, code, message string) error {
	if code == "" {
		code = http.StatusText(status)
	}
	return &Error{Op: op, Code: code, Message: message, Status: status}
}
