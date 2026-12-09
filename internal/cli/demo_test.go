package cli

import (
	"strings"
	"testing"
)

func TestDemoPublishesToItsOwnAPI(t *testing.T) {
	url, stdout, stderr, wait := start(t, "demo", "--every", "100ms")
	var body string
	eventually(t, "a round of the story is queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"id":"demo-6"`)
	})
	for _, want := range []string{
		`"id":"demo-2","type":"PaymentSettled","source":"demo-payments"`, `"paymentId":"p-1000"},"valid":true`,
		`"id":"demo-3","type":"ReceiptEmailed"`, `"valid":null`,
		`"id":"demo-5","type":"PaymentSettled"`, `"valid":false,"errors":[{"path":"data.amount"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the events lack %s: %s", want, body)
		}
	}
	// The story has no failure in it, so nothing goes wrong.
	if _, body := send(t, "GET", url+"/v1/events?type=PaymentFailed&absent=300ms", ""); !strings.Contains(body, `"held":true`) {
		t.Errorf("asking that no payment failed: %s", body)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	log := stderr.String()
	for _, want := range []string{"(webhook adapter)", "validating: PaymentFailed, PaymentRefunded, PaymentRequested, PaymentSettled",
		"publishes an event every 100ms", "curl '" + url + "/v1/events?type=PaymentFailed&absent=3s'", "PaymentSettled  demo-5 · INVALID"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
	if stdout.String() != "" {
		t.Errorf("stdout: %q", stdout.String())
	}
}

func TestDemoJSONLogIsOnlyJSON(t *testing.T) {
	url, _, stderr, wait := start(t, "demo", "--every", "100ms", "--json")
	eventually(t, "an event is logged", func() bool { return strings.Contains(stderr.String(), `"id":"demo-1"`) })
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d", code)
	}
	for i, line := range strings.Split(strings.TrimSpace(stderr.String()), "\n") {
		if !strings.HasPrefix(line, "{") || !strings.HasSuffix(line, "}") {
			t.Errorf("line %d of the log is not JSON: %s", i+1, line)
		}
	}
	if !strings.Contains(stderr.String(), `"listening":"`+url+`"`) {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestDemoUsage(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		code string
	}{
		"an interval too short to read": {[]string{"demo", "--every", "5ms"}, "E101"},
		"an argument":                   {[]string{"demo", "payments"}, "E101"},
		"a screen with no terminal":     {[]string{"demo", "--ui"}, "E109"},
		"an address that is not one":    {[]string{"demo", "--addr", "nope"}, "E103"},
	} {
		if code, _, stderr := run(t, append(tc.args, "--json")...); code != exitUsage || !strings.Contains(stderr, `"code":"`+tc.code+`"`) {
			t.Errorf("%s: exit %d %s, want 2 and %s", name, code, stderr, tc.code)
		}
	}
}
