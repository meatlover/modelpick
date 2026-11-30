package web

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// PublicOrigin is the one address besides loopback that a server accepts,
// for a server behind a reverse proxy (`modelpick ui --origin`).
type PublicOrigin struct {
	origin string // scheme://host[:port], lowercase, default port dropped
	host   string // host[:port], as the Host header carries it
}

// ParseOrigin reads an origin: http or https, a host and an optional port,
// and nothing else (a lone trailing "/" is allowed). Scheme and host are
// lowercased and a default port (80 for http, 443 for https) is dropped, as
// a browser serialises its Origin header.
func ParseOrigin(s string) (PublicOrigin, error) {
	u, err := url.Parse(s)
	if err != nil {
		return PublicOrigin{}, err
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme != "http" && scheme != "https":
		return PublicOrigin{}, errors.New("the scheme must be http or https")
	case u.Opaque != "" || u.Hostname() == "":
		return PublicOrigin{}, errors.New("no host")
	case u.User != nil:
		return PublicOrigin{}, errors.New("a user name or password is not allowed")
	case u.Path != "" && u.Path != "/", u.RawPath != "":
		return PublicOrigin{}, errors.New("a path is not allowed")
	case u.RawQuery != "" || u.ForceQuery:
		return PublicOrigin{}, errors.New("a query is not allowed")
	case strings.Contains(s, "#"):
		return PublicOrigin{}, errors.New("a fragment is not allowed")
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if strings.HasSuffix(u.Host, ":") {
		return PublicOrigin{}, errors.New("an empty port")
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return PublicOrigin{}, errors.New("the port must be 1-65535")
		}
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		}
	}
	hostPort := host
	if strings.Contains(host, ":") { // IPv6
		hostPort = "[" + host + "]"
	}
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	}
	return PublicOrigin{origin: scheme + "://" + hostPort, host: hostPort}, nil
}

// String is the origin, scheme://host[:port].
func (o PublicOrigin) String() string { return o.origin }

// IsZero reports whether o is unset.
func (o PublicOrigin) IsZero() bool { return o.origin == "" }

// https reports whether the origin's scheme is https.
func (o PublicOrigin) https() bool { return strings.HasPrefix(o.origin, "https://") }

// allowsHost: the Host header names the public host, in any case.
func (o PublicOrigin) allowsHost(host string) bool {
	return o.host != "" && strings.EqualFold(host, o.host)
}

// allowsOrigin: the Origin header is the public origin, exactly.
func (o PublicOrigin) allowsOrigin(origin string) bool {
	return o.origin != "" && origin == o.origin
}
