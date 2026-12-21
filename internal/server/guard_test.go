package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for name, c := range map[string]struct {
		host     string
		headers  map[string]string
		loopback bool
		want     int
	}{
		"a script on this machine":          {"127.0.0.1:4010", nil, true, 204},
		"by name":                           {"localhost:4010", nil, true, 204},
		"over IPv6":                         {"[::1]:4010", nil, true, 204},
		"from a container":                  {"host.docker.internal:4010", nil, true, 204},
		"a page of one's own":               {"localhost:4010", map[string]string{"Origin": "http://localhost:3000", "Sec-Fetch-Site": "same-site"}, true, 204},
		"a rebinding page":                  {"evil.example:4010", nil, true, 403},
		"a name ending like a private one":  {"evilinternal:4010", nil, true, 403},
		"a page elsewhere, by Origin":       {"127.0.0.1:4010", map[string]string{"Origin": "https://evil.example"}, true, 403},
		"a page elsewhere, by the browser":  {"127.0.0.1:4010", map[string]string{"Sec-Fetch-Site": "cross-site"}, true, 403},
		"a sandboxed page":                  {"127.0.0.1:4010", map[string]string{"Origin": "null"}, true, 403},
		"a cluster's service":               {"evic.test.svc:4010", nil, false, 204},
		"a cluster's full name":             {"evic.test.svc.cluster.local:4010", nil, false, 204},
		"a compose service":                 {"evic:4010", nil, false, 204},
		"an address, not on loopback":       {"192.168.1.20:4010", nil, false, 204},
		"a rebinding page, not on loopback": {"evil.example:4010", nil, false, 403},
		"a page at a public address":        {"127.0.0.1:4010", map[string]string{"Origin": "http://203.0.113.5"}, true, 403},
		"a page at a private address":       {"127.0.0.1:4010", map[string]string{"Origin": "http://192.168.1.20:3000"}, true, 204},
		"a page elsewhere, not on loopback": {"evic.test.svc:4010", map[string]string{"Origin": "https://evil.example"}, false, 403},
	} {
		req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
		req.Host = c.host
		for k, v := range c.headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		Guard(ok, c.loopback).ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, c.want)
		}
		if rec.Code == 403 && !strings.Contains(rec.Body.String(), `"code":"forbidden"`) {
			t.Errorf("%s: %s", name, rec.Body.String())
		}
	}
}

func TestAQuestionCarriesOnlySoManyConditions(t *testing.T) {
	ts, _ := fixture(t)
	conds := strings.Repeat(`"data.paymentId:p-1",`, MaxWhere)
	status, _ := call(t, http.MethodPost, ts.URL+"/v1/events/search", `{"where":[`+strings.TrimSuffix(conds, ",")+`]}`)
	if status != 200 {
		t.Errorf("%d conditions: %d", MaxWhere, status)
	}
	status, body := call(t, http.MethodPost, ts.URL+"/v1/events/search", `{"where":[`+conds+`"type:x"]}`)
	if status != 400 || !strings.Contains(body, `"code":"bad-where"`) {
		t.Errorf("%d conditions: %d %s", MaxWhere+1, status, body)
	}
}

func TestGuardAnswersToANameItIsGiven(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for name, c := range map[string]struct {
		host, origin string
		want         int
	}{
		"the name":           {"evic.example.com:4010", "", 204},
		"in any case":        {"EVIC.Example.com", "", 204},
		"a page at the name": {"evic.example.com", "https://evic.example.com", 204},
		"another name":       {"other.example.com", "", 403},
	} {
		req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
		req.Host = c.host
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		rec := httptest.NewRecorder()
		Guard(ok, false, " evic.example.com ", "").ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, c.want)
		}
	}
}
