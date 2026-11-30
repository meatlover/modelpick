package web

import (
	"net/http"
	"strings"
	"testing"
)

const public = "https://modelpick.example.com"

func TestParseOrigin(t *testing.T) {
	good := map[string]struct{ origin, host string }{
		"https://modelpick.example.com":     {public, "modelpick.example.com"},
		"https://modelpick.example.com/":    {public, "modelpick.example.com"},
		"HTTPS://ModelPick.Example.COM":     {public, "modelpick.example.com"},
		"https://modelpick.example.com:443": {public, "modelpick.example.com"},
		"http://x.example:80":               {"http://x.example", "x.example"},
		"http://x.example:8080":             {"http://x.example:8080", "x.example:8080"},
		"https://x.example:80":              {"https://x.example:80", "x.example:80"},
	}
	for in, want := range good {
		o, err := ParseOrigin(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if o.origin != want.origin || o.host != want.host || o.String() != want.origin {
			t.Errorf("%q: origin %q host %q, want %q %q", in, o.origin, o.host, want.origin, want.host)
		}
	}
	bad := []string{
		"", "modelpick.example.com", "//x.example", "ftp://x.example", "ws://x.example",
		"https://", "https://:443", "https://x.example/ui", "https://x.example//",
		"https://x.example?a=1", "https://x.example/?", "https://x.example#f", "https://x.example/#",
		"https://u@x.example", "https://u:p@x.example", "https://x.example:0", "https://x.example:99999",
		"https://x.example:abc", "https://x .example", "mailto:a@x.example", "https://x.example:",
	}
	for _, in := range bad {
		if o, err := ParseOrigin(in); err == nil {
			t.Errorf("%q accepted as %+v", in, o)
		}
	}
}

func TestValidToken(t *testing.T) {
	tok, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if !ValidToken(tok) {
		t.Errorf("a new token %q is not valid", tok)
	}
	for _, s := range []string{"", "tok", tok[:63], tok + "0", strings.Repeat("g", 64), " " + tok[1:]} {
		if ValidToken(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

// The service behind nginx: Host is the public name ($host), Origin the
// browser's, unchanged.
func TestPublicOriginPassesGuardOnlyWhenSet(t *testing.T) {
	o, err := ParseOrigin(public)
	if err != nil {
		t.Fatal(err)
	}
	with := NewServer(&stub{}, testPort, testToken, WithOrigin(o))
	without := NewServer(&stub{}, testPort, testToken)
	const host = "modelpick.example.com"
	for _, tc := range []struct {
		name         string
		h            http.Handler
		host, origin string
		want         int
	}{
		{"with: GET state", with, host, "", 200},
		{"with: POST op, same origin", with, host, public, 200},
		{"with: Host in another case", with, "ModelPick.Example.COM", public, 200},
		{"with: loopback still works", with, goodHost, "http://127.0.0.1:4455", 200},
		{"with: loopback page, public origin", with, goodHost, public, 200},
		{"with: http origin", with, host, "http://modelpick.example.com", 403},
		{"with: origin with a port", with, host, public + ":8443", 403},
		{"with: origin with a path", with, host, public + "/", 403},
		{"with: foreign origin", with, host, "https://evil.example", 403},
		{"with: origin in another case", with, host, "https://ModelPick.example.com", 403},
		{"with: Host with a port", with, host + ":443", public, 403},
		{"with: foreign Host", with, "evil.example", public, 403},
		{"without: public Host", without, host, public, 403},
		{"without: public Host, GET", without, host, "", 403},
		{"without: loopback Host, public origin", without, goodHost, public, 403},
	} {
		method := "POST"
		path := "/api/op"
		if tc.origin == "" {
			method, path = "GET", "/api/state"
		}
		w := do(t, tc.h, method, path, tc.host, tc.origin, true)
		if w.Code != tc.want {
			t.Errorf("%s: %d, want %d (%s)", tc.name, w.Code, tc.want, strings.TrimSpace(w.Body.String()))
		}
	}
}

func TestPublicOriginTokenLinkSetsCookie(t *testing.T) {
	o, _ := ParseOrigin(public)
	h := NewServer(&stub{}, testPort, testToken, WithOrigin(o))
	w := do(t, h, "GET", "/?t="+testToken, "modelpick.example.com", "", false)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Set-Cookie"), cookieName(testPort)+"="+testToken+";") {
		t.Errorf("token link: %d, Set-Cookie %q", w.Code, w.Header().Get("Set-Cookie"))
	}
}

func TestPingHeaders(t *testing.T) {
	info := PingInfo{}
	h := NewServer(&stub{}, testPort, testToken, WithPingInfo(func() PingInfo { return info }))
	for _, tc := range []struct {
		info              PingInfo
		replaced, service string
	}{
		{PingInfo{}, "false", "false"},
		{PingInfo{BinaryReplaced: true}, "true", "false"},
		{PingInfo{Service: true}, "false", "true"},
		{PingInfo{BinaryReplaced: true, Service: true}, "true", "true"},
	} {
		info = tc.info
		for _, authed := range []bool{false, true} { // query token, then cookie
			path := "/api/ping"
			if !authed {
				path += "?t=" + testToken
			}
			w := do(t, h, "GET", path, goodHost, "", authed)
			if w.Code != 204 || w.Header().Get(HeaderBinaryReplaced) != tc.replaced || w.Header().Get(HeaderService) != tc.service {
				t.Errorf("%+v cookie=%v: %d %s=%q %s=%q", tc.info, authed, w.Code,
					HeaderBinaryReplaced, w.Header().Get(HeaderBinaryReplaced), HeaderService, w.Header().Get(HeaderService))
			}
		}
	}
	info = PingInfo{BinaryReplaced: true, Service: true}
	for _, tc := range []struct {
		path, host string
		want       int
	}{
		{"/api/ping", goodHost, 401},
		{"/api/ping?t=wrong", goodHost, 401},
		{"/api/ping?t=" + testToken, "evil.example:4455", 403},
	} {
		w := do(t, h, "GET", tc.path, tc.host, "", false)
		if w.Code != tc.want || w.Header().Get(HeaderBinaryReplaced) != "" || w.Header().Get(HeaderService) != "" {
			t.Errorf("%s from %s: %d, headers %v", tc.path, tc.host, w.Code, w.Header())
		}
	}
	// Without WithPingInfo the instance reports itself current and not a service.
	w := do(t, newTestServer(&stub{}), "GET", "/api/ping?t="+testToken, goodHost, "", false)
	if w.Code != 204 || w.Header().Get(HeaderBinaryReplaced) != "false" || w.Header().Get(HeaderService) != "false" {
		t.Errorf("default ping: %d %v", w.Code, w.Header())
	}
}

func TestPingReportsPid(t *testing.T) {
	h := NewServer(&stub{}, testPort, testToken, WithPingInfo(func() PingInfo { return PingInfo{Pid: 4242} }))
	if w := do(t, h, "GET", "/api/ping?t="+testToken, goodHost, "", false); w.Code != 204 || w.Header().Get(HeaderPid) != "4242" {
		t.Errorf("ping: %d %s=%q", w.Code, HeaderPid, w.Header().Get(HeaderPid))
	}
	if w := do(t, h, "GET", "/api/ping?t=wrong", goodHost, "", false); w.Code != 401 || w.Header().Get(HeaderPid) != "" {
		t.Errorf("refused ping: %d %s=%q", w.Code, HeaderPid, w.Header().Get(HeaderPid))
	}
	if w := do(t, newTestServer(&stub{}), "GET", "/api/ping?t="+testToken, goodHost, "", false); w.Header().Get(HeaderPid) != "" {
		t.Errorf("no pid configured, header %q", w.Header().Get(HeaderPid))
	}
}

// The token is long-lived: no response lets it leak through a Referer.
func TestReferrerPolicy(t *testing.T) {
	for _, path := range []string{"/", "/?t=" + testToken, "/api/state", "/api/ping?t=" + testToken} {
		w := do(t, newTestServer(&stub{}), "GET", path, goodHost, "", true)
		if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy %q", path, got)
		}
	}
	w := do(t, newTestServer(&stub{}), "GET", "/api/state", "evil.example", "", false)
	if w.Code != 403 || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("refused: %d Referrer-Policy %q", w.Code, w.Header().Get("Referrer-Policy"))
	}
}

// Secure on the cookie set through an https origin; the loopback URL is
// plain http, so its cookie stays without Secure (Safari drops a Secure
// cookie on http://127.0.0.1).
func TestCookieSecureThroughHTTPSOrigin(t *testing.T) {
	https, _ := ParseOrigin(public)
	http_, _ := ParseOrigin("http://modelpick.lan:8080")
	for _, tc := range []struct {
		name   string
		o      PublicOrigin
		host   string
		secure bool
	}{
		{"https origin, public host", https, "modelpick.example.com", true},
		{"https origin, loopback", https, goodHost, false},
		{"http origin, public host", http_, "modelpick.lan:8080", false},
		{"no origin, loopback", PublicOrigin{}, goodHost, false},
	} {
		h := NewServer(&stub{}, testPort, testToken, WithOrigin(tc.o))
		w := do(t, h, "GET", "/?t="+testToken, tc.host, "", false)
		c := w.Header().Get("Set-Cookie")
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(c, cookieName(testPort)+"="+testToken+";") {
			t.Fatalf("%s: %d Set-Cookie %q", tc.name, w.Code, c)
		}
		if got := strings.Contains(c, "; Secure"); got != tc.secure {
			t.Errorf("%s: Set-Cookie %q, Secure %v want %v", tc.name, c, got, tc.secure)
		}
	}
}
