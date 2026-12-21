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
//   - a page can have its own name resolve to evic's address (DNS
//     rebinding) and then read the answers as its own. Its requests
//     still carry its name in Host, so evic answers only to a name no
//     public DNS serves. On a loopback listener that is a name that
//     can only mean this machine. On any other, where a container's
//     port is often published to the loopback interface, it is also a
//     private name: a compose service, a cluster's service.
//
// allowed are further names to answer to and to take as an Origin,
// for an evic reached by a public name. A client that is not a browser
// sends neither header, and is not affected by the first check.
func Guard(next http.Handler, loopback bool, allowed ...string) http.Handler {
	extra := map[string]bool{}
	for _, name := range allowed {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			extra[name] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from := origin(r)
		known := nearby(from) || extra[strings.ToLower(hostname(from))]
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" || !known {
			fail(w, http.StatusForbidden, "forbidden", "", "a web page on another site may not call evic")
			return
		}
		name := strings.ToLower(hostname(r.Host))
		switch {
		case local(r.Host), extra[name], !loopback && private(name):
		case loopback:
			fail(w, http.StatusForbidden, "forbidden", "", "evic is listening on this machine only, and was asked for as "+hostname(r.Host)+": use localhost or 127.0.0.1")
			return
		default:
			fail(w, http.StatusForbidden, "forbidden", "", "evic was asked for as "+hostname(r.Host)+", a name a web page could own: use an IP address, or name it in EVIC_ALLOWED_HOSTS")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// nearby reports whether an Origin's host is this machine or its
// network: none given, a local name, or a loopback, private or
// link-local address. A page served from a public address is not.
func nearby(host string) bool {
	if ip := net.ParseIP(strings.ToLower(hostname(host))); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return local(host)
}

// private reports whether a name is one no public DNS serves: a single
// label (a compose service), or one under .local or .svc (a cluster's
// service, an mDNS name).
func private(name string) bool {
	if name == "" {
		return false
	}
	return !strings.Contains(name, ".") || strings.HasSuffix(name, ".local") || strings.HasSuffix(name, ".svc")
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
