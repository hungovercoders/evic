package server

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// MaxWhere is the most conditions one question may carry. A test asks
// a handful; thousands are a way to keep evic busy.
const MaxWhere = 64

// Guard refuses what only a web page would send. evic has no
// authentication and listens on the loopback interface, which keeps
// other machines out but not the browser on this one:
//
//   - a page on another site can post to a local address without being
//     able to read the answer, which is enough to plant an event. The
//     browser says where such a request comes from, in Sec-Fetch-Site
//     and Origin, and evic refuses one from elsewhere;
//   - a page can have its own name resolve to 127.0.0.1 (DNS rebinding)
//     and then read the answers as its own. Its requests still carry
//     its name in Host, so on a loopback listener evic answers only to
//     a name that can only mean this machine.
//
// A client that is not a browser sends neither header, and is not
// affected.
func Guard(next http.Handler, loopback bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" || !local(origin(r)) {
			fail(w, http.StatusForbidden, "forbidden", "", "a web page on another site may not call evic")
			return
		}
		if loopback && !local(r.Host) {
			fail(w, http.StatusForbidden, "forbidden", "", "evic is listening on this machine only, and was asked for as "+hostname(r.Host)+": use localhost or 127.0.0.1")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// origin is the host of the Origin header, or "" when there is none or
// it is "null".
func origin(r *http.Request) string {
	raw := r.Header.Get("Origin")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "invalid" // "null", a sandboxed page, or nothing readable
	}
	return u.Host
}

// local reports whether a host can only be this machine or a private
// name: none given, an IP address (a rebinding page needs a name),
// localhost, or a name under .localhost or .internal, which no public
// DNS serves (host.docker.internal is how a container reaches evic).
func local(host string) bool {
	name := strings.ToLower(hostname(host))
	if name == "" || net.ParseIP(name) != nil {
		return true
	}
	return name == "localhost" || strings.HasSuffix(name, ".localhost") || strings.HasSuffix(name, ".internal")
}

func hostname(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	return strings.Trim(host, "[]")
}
