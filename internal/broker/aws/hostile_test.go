package aws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestARedirectIsNotFollowed(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect was followed, carrying the token %q", r.Header.Get("X-Amz-Security-Token"))
	}))
	defer elsewhere.Close()
	ts := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	defer ts.Close()
	c, err := NewClient(Settings{AccessKeyID: "k", SecretAccessKey: "s", SessionToken: "t", Region: "eu-west-2", SQS: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateQueue(context.Background(), "evic-1", nil); err == nil {
		t.Error("a redirect was taken for an answer")
	}
}

func TestAnAnswerTooLargeIsSaidToBe(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 1<<20)
		for range (largestAnswer >> 20) + 1 {
			_, _ = w.Write(chunk)
		}
	}))
	defer ts.Close()
	c, err := NewClient(Settings{AccessKeyID: "k", SecretAccessKey: "s", Region: "eu-west-2", SQS: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReceiveMessages(context.Background(), ts.URL, 1); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("got %v", err)
	}
}

func TestARegionIsARegionsName(t *testing.T) {
	_, err := Resolve(env(map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s", "AWS_REGION": "x.example.com/#"}))
	if err == nil || !strings.Contains(err.Error(), "region") {
		t.Errorf("got %v", err)
	}
}
