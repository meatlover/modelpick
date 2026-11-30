package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/meatlover/modelpick/internal/web"
)

func (r *uiRig) tokenFile() string { return filepath.Join(r.cacheDir, "ui-token") }

func (r *uiRig) writeTokenFile(content string, mode os.FileMode) {
	r.t.Helper()
	if err := os.MkdirAll(r.cacheDir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.tokenFile(), []byte(content), mode); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chmod(r.tokenFile(), mode); err != nil {
		r.t.Fatal(err)
	}
}

// readToken returns ui-token's content, trimmed, and its mode.
func (r *uiRig) readToken() (string, os.FileMode) {
	r.t.Helper()
	b, err := os.ReadFile(r.tokenFile())
	if err != nil {
		r.t.Fatal(err)
	}
	fi, err := os.Stat(r.tokenFile())
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.TrimSpace(string(b)), fi.Mode().Perm()
}

var serviceLine = regexp.MustCompile(`^modelpick ui: http://127\.0\.0\.1:(\d+)/$`)

// linePort is the port of a URL line, with a token or (--service) without.
func linePort(t *testing.T, line string) string {
	t.Helper()
	if m := serviceLine.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	p, _ := lineToken(t, line)
	return p
}

func lineToken(t *testing.T, line string) (port, token string) {
	t.Helper()
	m := uiLine.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("line %q", line)
	}
	return m[1], m[2]
}

// Plan item 2: one token per user, in <cache>/ui-token (0600), reused by
// every run, so a cookie or a saved ?t= link survives an upgrade restart.
func TestUITokenPersists(t *testing.T) {
	r := newUIRig(t)
	done, line := r.start("--no-open")
	_, first := lineToken(t, line)
	r.stop(done)
	stored, mode := r.readToken()
	if stored != first || !web.ValidToken(first) || mode != 0o600 {
		t.Fatalf("ui-token %q mode %v; the printed token is %q", stored, mode, first)
	}

	r.out = syncBuf{}
	done, line = r.start("--no-open")
	_, second := lineToken(t, line)
	if second != first {
		t.Errorf("second run token %q, want the stored %q", second, first)
	}
	if got := readUIFile(t, r.uiFile()); got.Token != first {
		t.Errorf("ui.json token %q, want ui-token's %q", got.Token, first)
	}
	r.stop(done)
}

func TestUITokenRegenerated(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	for name, tc := range map[string]struct {
		content string
		mode    os.FileMode
	}{
		"not hex":         {"not a token\n", 0o600},
		"short":           {valid[:40] + "\n", 0o600},
		"empty":           {"", 0o600},
		"readable by all": {valid + "\n", 0o644},
	} {
		t.Run(name, func(t *testing.T) {
			r := newUIRig(t)
			r.writeTokenFile(tc.content, tc.mode)
			done, line := r.start("--no-open")
			_, tok := lineToken(t, line)
			r.stop(done)
			stored, mode := r.readToken()
			if !web.ValidToken(tok) || tok == valid || stored != tok || mode != 0o600 {
				t.Errorf("printed %q, ui-token %q mode %v", tok, stored, mode)
			}
		})
	}
	r := newUIRig(t)
	r.writeTokenFile(valid+"\n", 0o600)
	done, line := r.start("--no-open")
	if _, tok := lineToken(t, line); tok != valid {
		t.Errorf("a valid ui-token was not reused: %q", tok)
	}
	r.stop(done)
}

func TestUIOriginFlagRejectsBadValues(t *testing.T) {
	for _, v := range []string{"x.example", "ftp://x.example", "https://x.example/ui", "https://x.example?a=1",
		"https://x.example#f", "https://u@x.example", "https://x.example:0", ""} {
		r := newUIRig(t)
		code := runUIWith([]string{"--origin", v}, &r.out, &r.err, r.d, r.env)
		if code != 1 || !strings.Contains(r.err.String(), "--origin") || !strings.Contains(r.err.String(), "usage:") ||
			r.out.String() != "" || len(r.listened) != 0 {
			t.Errorf("--origin %q: exit %d stdout %q stderr %q listened %v", v, code, r.out.String(), r.err.String(), r.listened)
		}
	}
}

// Plan item 1: the public URL is a second line; a later run that reuses
// the instance prints both too.
func TestUIOriginPrintsBothURLs(t *testing.T) {
	r := newUIRig(t)
	done, lines := r.startN(2, "--no-open", "--port", "8793", "--origin", "https://Modelpick.Example/")
	tok, _ := r.readToken()
	want := []string{
		"modelpick ui: http://127.0.0.1:8793/?t=" + tok,
		"modelpick ui: https://modelpick.example/?t=" + tok,
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines %q, want %q", lines, want)
	}

	// While it runs, a plain `modelpick ui` reuses it and prints both URLs.
	r2 := newUIRig(t)
	r2.cacheDir, r2.d = r.cacheDir, r.d
	r2.alive = true
	r2.pingFn = func(port int, token string) pingReply {
		return pingReply{Answered: port == 8793 && token == tok, Service: true}
	}
	if code := runUIWith(nil, &r2.out, &r2.err, r2.d, r2.env); code != 0 {
		t.Fatalf("reuse exit %d: %s", code, r2.err.String())
	}
	if r2.out.String() != strings.Join(want, "\n")+"\n" {
		t.Errorf("reuse printed %q, want %q", r2.out.String(), want)
	}
	if len(r2.opened) != 1 || r2.opened[0] != "http://127.0.0.1:8793/?t="+tok {
		t.Errorf("reuse opened %v, want the local URL", r2.opened)
	}
	r.stop(done)
}

// A stale instance: alive, answering with ui.json's token, executable
// replaced, not a service. alive lasts until it is sent SIGTERM plus exitAfter
// sleeps; its port is busy while it lives.
func staleRig(t *testing.T, port int, service bool, exitAfter int) (r *uiRig, gone *bool) {
	r = newUIRig(t)
	r.writeUIFile(777, port, "old")
	dead := false
	sleepsLeft := -1
	r.aliveFn = func(pid int) bool { return pid == 777 && !dead }
	r.pingFn = func(p int, token string) pingReply {
		if p == port && token == "old" && !dead {
			return pingReply{Answered: true, Replaced: true, Service: service, Pid: 777}
		}
		return pingReply{}
	}
	r.onKill = func(pid int) {
		if pid == 777 {
			sleepsLeft = exitAfter
			if exitAfter == 0 {
				dead = true
			}
		}
	}
	r.onSleep = func() {
		if sleepsLeft > 0 {
			sleepsLeft--
			if sleepsLeft == 0 {
				dead = true
			}
		}
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	r.busy = func(a string) bool { return a == addr && !dead }
	return r, &dead
}

// Plan item 5, branch 1: a running instance that is current is reused.
func TestUIBranchFreshReuse(t *testing.T) {
	r := newUIRig(t)
	r.writeUIFile(777, 5555, "tok")
	r.alive = true
	r.pingFn = func(int, string) pingReply { return pingReply{Answered: true} }
	code := runUIWith([]string{"--no-open"}, &r.out, &r.err, r.d, r.env)
	if code != 0 || r.out.String() != "modelpick ui: http://127.0.0.1:5555/?t=tok\n" || len(r.killed) != 0 || len(r.listened) != 0 {
		t.Errorf("exit %d stdout %q killed %v listened %v", code, r.out.String(), r.killed, r.listened)
	}
}

// Plan item 5, branch 2: a stale instance that is not a service is sent
// SIGTERM, waited for, and replaced on its port.
func TestUIBranchStaleReplacedOnSamePort(t *testing.T) {
	r, _ := staleRig(t, 5555, false, 3)
	done, line := r.start("--no-open")
	port, tok := lineToken(t, line)
	stored, _ := r.readToken()
	if port != "5555" || tok != stored {
		t.Errorf("line %q, want port 5555 and ui-token %q", line, stored)
	}
	if strings.Join(r.killed, ",") != "777 terminated" {
		t.Errorf("killed %v, want only pid 777 SIGTERM", r.killed)
	}
	if got := readUIFile(t, r.uiFile()); got.Pid != 4242 || got.Port != 5555 || got.Token != stored {
		t.Errorf("ui.json %+v", got)
	}
	if want := "modelpick ui: stopping pid 777 on port 5555 (SIGTERM): its modelpick was replaced on disk\n"; !strings.HasPrefix(r.err.String(), want) {
		t.Errorf("stderr %q, want it to start %q", r.err.String(), want)
	}
	if r.slept == 0 || r.slept > uiStopWait {
		t.Errorf("slept %v; want a bounded poll", r.slept)
	}
	if code := r.stop(done); code != 0 {
		t.Errorf("exit %d", code)
	}
}

// Plan item 5, branch 3: a stale service is left to restart itself
// (launchd); the run waits for the new one and reuses it.
func TestUIBranchStaleServiceWaitedForThenReused(t *testing.T) {
	r, gone := staleRig(t, 8793, true, 0)
	sleeps := 0
	r.onSleep = func() {
		sleeps++
		switch sleeps {
		case 3: // the old service exits and removes its ui.json
			*gone = true
			_ = os.Remove(r.uiFile())
		case 6: // launchd started the new binary
			r.writeUIFile(888, 8793, "new")
		}
	}
	r.aliveFn = func(pid int) bool { return (pid == 777 && !*gone) || (pid == 888 && sleeps >= 6) }
	r.pingFn = func(p int, token string) pingReply {
		switch {
		case p == 8793 && token == "old" && !*gone:
			return pingReply{Answered: true, Replaced: true, Service: true, Pid: 777}
		case p == 8793 && token == "new" && sleeps >= 6:
			return pingReply{Answered: true, Service: true, Pid: 888}
		}
		return pingReply{}
	}
	code := runUIWith(nil, &r.out, &r.err, r.d, r.env)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, r.err.String())
	}
	if r.out.String() != "modelpick ui: http://127.0.0.1:8793/?t=new\n" {
		t.Errorf("stdout %q", r.out.String())
	}
	if len(r.opened) != 1 || r.opened[0] != "http://127.0.0.1:8793/?t=new" {
		t.Errorf("opened %v", r.opened)
	}
	if len(r.killed) != 0 || len(r.listened) != 0 {
		t.Errorf("killed %v listened %v; a service is never signalled by a plain run", r.killed, r.listened)
	}
	if !strings.Contains(r.err.String(), "waiting up to 30s for it to restart") {
		t.Errorf("stderr %q", r.err.String())
	}
}

// Plan item 5, branch 4: after the stale instance exits, an up-to-date one
// (say launchd respawned it) holds the port; it is reused, not fought.
func TestUIBranchRespawnedInstanceReused(t *testing.T) {
	r, gone := staleRig(t, 5555, false, 0)
	r.onKill = func(pid int) {
		*gone = true
		r.writeUIFile(888, 5555, "new")
	}
	r.aliveFn = func(pid int) bool { return (pid == 777 && !*gone) || (pid == 888 && *gone) }
	r.pingFn = func(p int, token string) pingReply {
		switch {
		case p == 5555 && token == "old" && !*gone:
			return pingReply{Answered: true, Replaced: true, Pid: 777}
		case p == 5555 && token == "new" && *gone:
			return pingReply{Answered: true, Service: true, Pid: 888}
		}
		return pingReply{}
	}
	r.busy = func(a string) bool { return a == "127.0.0.1:5555" }
	code := runUIWith([]string{"--no-open"}, &r.out, &r.err, r.d, r.env)
	if code != 0 || r.out.String() != "modelpick ui: http://127.0.0.1:5555/?t=new\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, r.out.String(), r.err.String())
	}
	if strings.Join(r.killed, ",") != "777 terminated" {
		t.Errorf("killed %v", r.killed)
	}
	for _, a := range r.listened {
		if a != "127.0.0.1:5555" {
			t.Errorf("listened %v; must not serve a second instance elsewhere", r.listened)
		}
	}
	if got := readUIFile(t, r.uiFile()); got.Pid != 888 {
		t.Errorf("ui.json %+v; the respawned instance's file was overwritten", got)
	}
}

// Plan item 5, branch 5: a stale service that does not come back in time
// ends the run with a message and exit 1, never signalled.
func TestUIBranchStaleServiceTimeout(t *testing.T) {
	r, _ := staleRig(t, 8793, true, 0)
	code := runUIWith([]string{"--no-open"}, &r.out, &r.err, r.d, r.env)
	if code != 1 || r.out.String() != "" {
		t.Fatalf("exit %d stdout %q", code, r.out.String())
	}
	want := "modelpick: ui: the service on port 8793 (pid 777) runs a replaced modelpick and no up-to-date one answered within 30s; " +
		"restart it (its launchd agent), or stop it and run modelpick ui again\n"
	if !strings.HasSuffix(r.err.String(), want) {
		t.Errorf("stderr %q, want it to end %q", r.err.String(), want)
	}
	if len(r.killed) != 0 || len(r.listened) != 0 {
		t.Errorf("killed %v listened %v", r.killed, r.listened)
	}
	if r.slept < 30*time.Second || r.slept > 31*time.Second {
		t.Errorf("slept %v, want about 30s", r.slept)
	}
	if got := readUIFile(t, r.uiFile()); got.Pid != 777 {
		t.Errorf("ui.json %+v was changed", got)
	}
}

// A stale instance that ignores SIGTERM: no SIGKILL, a message, exit 1.
func TestUIStopTimeoutNoKill(t *testing.T) {
	r, _ := staleRig(t, 5555, false, -1) // never exits
	code := runUIWith([]string{"--no-open"}, &r.out, &r.err, r.d, r.env)
	if code != 1 || r.out.String() != "" {
		t.Fatalf("exit %d stdout %q", code, r.out.String())
	}
	if strings.Join(r.killed, ",") != "777 terminated" {
		t.Errorf("killed %v; only SIGTERM, once", r.killed)
	}
	want := "modelpick: ui: pid 777 did not exit within 10s of SIGTERM; stop it (kill 777) and run modelpick ui again\n"
	if !strings.HasSuffix(r.err.String(), want) {
		t.Errorf("stderr %q, want it to end %q", r.err.String(), want)
	}
	if len(r.listened) != 0 {
		t.Errorf("listened %v", r.listened)
	}
}

// Only the pid in ui.json that answered with ui.json's token is signalled:
// a recycled pid or a foreign process on the port never is.
func TestUINeverSignalsUnverifiedPid(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		alive func(int) bool
		ping  func(int, string) pingReply
	}{
		"pid recycled, nothing answers": {nil, func(int) bool { return true },
			func(int, string) pingReply { return pingReply{} }},
		"port answers only another token": {nil, func(int) bool { return true },
			func(_ int, tok string) pingReply { return pingReply{Answered: tok != "old", Replaced: true} }},
		"pid gone, port answers": {nil, func(int) bool { return false },
			func(int, string) pingReply { return pingReply{Answered: true, Replaced: true} }},
		"service, pid recycled": {[]string{"--service", "--port", "8793"}, func(int) bool { return true },
			func(int, string) pingReply { return pingReply{} }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newUIRig(t)
			r.writeUIFile(777, 5555, "old")
			r.aliveFn, r.pingFn = tc.alive, tc.ping
			done, _ := r.start(append([]string{"--no-open"}, tc.args...)...)
			if len(r.killed) != 0 {
				t.Errorf("killed %v", r.killed)
			}
			if r.stop(done) != 0 {
				t.Error("exit not 0")
			}
		})
	}
}

// ui.json may hold a token other than ui-token's (an older binary made one
// per run): the reuse URL carries the token that answered, never ui-token's.
func TestUIReuseKeepsTheAnsweringToken(t *testing.T) {
	r := newUIRig(t)
	r.writeTokenFile(strings.Repeat("cd", 32)+"\n", 0o600)
	r.writeUIFile(777, 5555, "old")
	r.alive = true
	r.pingFn = func(_ int, tok string) pingReply { return pingReply{Answered: tok == "old"} }
	done := make(chan int, 1)
	go func() { done <- runUIWith([]string{"--no-open"}, &r.out, &r.err, r.d, r.env) }()
	select {
	case code := <-done:
		if code != 0 || r.out.String() != "modelpick ui: http://127.0.0.1:5555/?t=old\n" {
			t.Errorf("exit %d stdout %q", code, r.out.String())
		}
	case <-time.After(5 * time.Second):
		r.sig <- os.Interrupt
		<-done
		t.Fatalf("started a second server instead of reusing: stdout %q", r.out.String())
	}
}

// Plan item 4: --service never reuses; whatever answers is replaced, and it
// listens on --port.
func TestUIServiceTakesOver(t *testing.T) {
	for name, reply := range map[string]pingReply{
		"fresh instance": {Answered: true, Pid: 777},
		"fresh service":  {Answered: true, Service: true, Pid: 777},
		"stale instance": {Answered: true, Replaced: true, Pid: 777},
		"stale service":  {Answered: true, Replaced: true, Service: true, Pid: 777},
	} {
		t.Run(name, func(t *testing.T) {
			r, gone := staleRig(t, 5555, reply.Service, 2)
			r.pingFn = func(p int, tok string) pingReply {
				if p == 5555 && tok == "old" && !*gone {
					return reply
				}
				return pingReply{}
			}
			done, line := r.start("--service", "--no-open", "--port", "8793")
			if port := linePort(t, line); port != "8793" {
				t.Errorf("line %q", line)
			}
			if strings.Join(r.killed, ",") != "777 terminated" {
				t.Errorf("killed %v", r.killed)
			}
			if strings.Join(r.listened, ",") != "127.0.0.1:8793" {
				t.Errorf("listened %v", r.listened)
			}
			r.stop(done)
		})
	}
}

// --service with --port is strict: a port still taken after the old
// instance exited is an error (launchd tries again), not another port.
func TestUIServicePortStillTaken(t *testing.T) {
	r, _ := staleRig(t, 8793, true, 0)
	r.busy = func(a string) bool { return a == "127.0.0.1:8793" }
	code := runUIWith([]string{"--service", "--no-open", "--port", "8793"}, &r.out, &r.err, r.d, r.env)
	if code != 1 || r.out.String() != "" {
		t.Fatalf("exit %d stdout %q", code, r.out.String())
	}
	if want := "modelpick: ui: port 8793 is still in use 10s after pid 777 was stopped\n"; !strings.HasSuffix(r.err.String(), want) {
		t.Errorf("stderr %q, want it to end %q", r.err.String(), want)
	}
	for _, a := range r.listened {
		if a != "127.0.0.1:8793" {
			t.Errorf("listened %v", r.listened)
		}
	}
}

// Plan item 4: the service checks its executable every 10 s and exits 0
// when it was replaced, so launchd starts the new one.
func TestUIServiceExitsWhenBinaryReplaced(t *testing.T) {
	r := newUIRig(t)
	checked := make(chan bool, 8) // each answer the check gave, in order
	r.env.BinaryReplaced = func() bool {
		v := r.replaced.Load()
		checked <- v
		return v
	}
	done, _ := r.start("--service", "--no-open", "--port", "8793")
	if r.tickedAt != 10*time.Second {
		t.Errorf("check interval %v, want 10s", r.tickedAt)
	}
	r.tick <- time.Time{}
	if <-checked {
		t.Fatal("first check said replaced")
	}
	r.replaced.Store(true)
	r.tick <- time.Time{} // taken only if the first false check kept it serving
	if !<-checked {
		t.Fatal("second check said not replaced")
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not exit after the binary was replaced")
	}
	want := "modelpick ui: the modelpick executable was replaced on disk; exiting so it restarts with the new one\n"
	if r.err.String() != want {
		t.Errorf("stderr %q, want %q", r.err.String(), want)
	}
	if _, err := os.Stat(r.uiFile()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ui.json after exit: %v", err)
	}
}

// Plan item 3, end to end over the real ping: the headers report --service
// and a replaced executable, and the page still sees binary_replaced.
func TestUIPingReportsState(t *testing.T) {
	for _, service := range []bool{false, true} {
		r := newUIRig(t)
		args := []string{"--no-open"}
		if service {
			args = append(args, "--service")
		}
		done, line := r.start(args...)
		portS := linePort(t, line)
		tok, _ := r.readToken()
		var port int
		fmt.Sscan(portS, &port)
		if got := pingInstance(port, tok); got != (pingReply{Answered: true, Service: service, Pid: r.env.Pid}) {
			t.Errorf("service=%v: ping %+v", service, got)
		}
		if got := pingInstance(port, strings.Repeat("0", 64)); got != (pingReply{}) {
			t.Errorf("service=%v: ping with a wrong token %+v", service, got)
		}
		r.replaced.Store(true)
		if got := pingInstance(port, tok); got != (pingReply{Answered: true, Replaced: true, Service: service, Pid: r.env.Pid}) {
			t.Errorf("service=%v: ping after replace %+v", service, got)
		}
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/state", port), nil)
		req.AddCookie(&http.Cookie{Name: "modelpick_ui_" + portS, Value: tok})
		resp, err := pingClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var st struct {
			BinaryReplaced bool `json:"binary_replaced"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&st)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || !st.BinaryReplaced {
			t.Errorf("service=%v: state %d binary_replaced %v; the page's note must still show", service, resp.StatusCode, st.BinaryReplaced)
		}
		r.stop(done)
	}
}

// An instance from before the headers existed answers 204 without them: it
// is older than this binary, so it counts as replaced, and not a service.
func TestPingInstanceWithoutHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") != "tok" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	var port int
	fmt.Sscan(srv.URL[strings.LastIndex(srv.URL, ":")+1:], &port)
	if got := pingInstance(port, "tok"); got != (pingReply{Answered: true, Replaced: true}) {
		t.Errorf("ping %+v", got)
	}
	if got := pingInstance(port, "bad"); got != (pingReply{}) {
		t.Errorf("401 ping %+v", got)
	}
}

// holderRig: ui-token holds tok; pid 888, a modelpick answering on port
// with tok and the given reply, is alive (and holds the port) until it is
// sent SIGTERM.
func holderRig(t *testing.T, port int, reply pingReply) (r *uiRig, tok string) {
	r = newUIRig(t)
	tok = strings.Repeat("ef", 32)
	r.writeTokenFile(tok+"\n", 0o600)
	dead := false
	reply.Answered, reply.Pid = true, 888
	r.aliveFn = func(pid int) bool { return pid != 888 || !dead }
	r.pingFn = func(p int, token string) pingReply {
		if p == port && token == tok && !dead {
			return reply
		}
		return pingReply{}
	}
	r.onKill = func(pid int) { dead = dead || pid == 888 }
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	r.busy = func(a string) bool { return a == addr && !dead }
	return r, tok
}

// Review S2: every instance shares the token, so an answer does not tell
// which pid answered; the ping's X-Modelpick-Pid does. ui.json's pid 777 is
// alive (reused by another process) but 888 answered: 777 is never signalled.
func TestUISignalsOnlyThePidThatAnswered(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		reply  pingReply
		killed string
	}{
		"plain, current holder is reused": {nil, pingReply{}, ""},
		"plain, stale holder is stopped":  {nil, pingReply{Replaced: true}, "888 terminated"},
		"service, holder is stopped":      {[]string{"--service", "--port", "5555"}, pingReply{}, "888 terminated"},
	} {
		t.Run(name, func(t *testing.T) {
			r, tok := holderRig(t, 5555, tc.reply)
			r.writeUIFile(777, 5555, tok)
			done := make(chan int, 1)
			go func() { done <- runUIWith(append([]string{"--no-open"}, tc.args...), &r.out, &r.err, r.d, r.env) }()
			if tc.killed == "" {
				select {
				case code := <-done:
					if code != 0 || r.out.String() != "modelpick ui: http://127.0.0.1:5555/?t="+tok+"\n" {
						t.Errorf("exit %d stdout %q", code, r.out.String())
					}
				case <-time.After(5 * time.Second):
					r.sig <- os.Interrupt
					<-done
					t.Errorf("served instead of reusing: stdout %q", r.out.String())
				}
			} else {
				deadline := time.Now().Add(5 * time.Second)
				for !strings.Contains(r.out.String(), "\n") && time.Now().Before(deadline) {
					select {
					case code := <-done:
						t.Fatalf("exit %d: stdout %q stderr %q killed %v", code, r.out.String(), r.err.String(), r.killed)
					case <-time.After(5 * time.Millisecond):
					}
				}
				r.stop(done)
			}
			if strings.Join(r.killed, ",") != tc.killed {
				t.Errorf("killed %v, want %q; pid 777 did not answer", r.killed, tc.killed)
			}
		})
	}
}

// Review L1: ui.json is missing or names another port, but a modelpick
// holds the fixed --port. It is found by pinging that port with ui-token's
// token and handled by the usual rules, instead of "address in use".
func TestUIFixedPortHolderWithoutUIJSON(t *testing.T) {
	for name, tc := range map[string]struct {
		args      []string
		reply     pingReply
		staleFile bool // ui.json names pid 777 (gone) on port 5555
		killed    string
		reuse     bool
	}{
		"service, no ui.json, stale service":   {[]string{"--service"}, pingReply{Replaced: true, Service: true}, false, "888 terminated", false},
		"service, no ui.json, current plain":   {[]string{"--service"}, pingReply{}, false, "888 terminated", false},
		"service, ui.json elsewhere":           {[]string{"--service"}, pingReply{Service: true}, true, "888 terminated", false},
		"plain --port, no ui.json, current":    {nil, pingReply{Service: true}, false, "", true},
		"plain --port, no ui.json, stale":      {nil, pingReply{Replaced: true}, false, "888 terminated", false},
		"plain --port, ui.json elsewhere, cur": {nil, pingReply{}, true, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			r, tok := holderRig(t, 8793, tc.reply)
			if tc.staleFile {
				r.writeUIFile(777, 5555, "old")
				prev := r.aliveFn
				r.aliveFn = func(pid int) bool { return pid != 777 && prev(pid) }
			}
			args := append([]string{"--no-open", "--port", "8793"}, tc.args...)
			done := make(chan int, 1)
			go func() { done <- runUIWith(args, &r.out, &r.err, r.d, r.env) }()
			if tc.reuse {
				select {
				case code := <-done:
					if code != 0 || r.out.String() != "modelpick ui: http://127.0.0.1:8793/?t="+tok+"\n" || len(r.listened) != 0 {
						t.Errorf("exit %d stdout %q listened %v", code, r.out.String(), r.listened)
					}
				case <-time.After(5 * time.Second):
					r.sig <- os.Interrupt
					<-done
					t.Errorf("served instead of reusing: stdout %q listened %v", r.out.String(), r.listened)
				}
			} else {
				deadline := time.Now().Add(5 * time.Second)
				for !strings.Contains(r.out.String(), "\n") && time.Now().Before(deadline) {
					select {
					case code := <-done:
						t.Fatalf("exit %d: stdout %q stderr %q killed %v", code, r.out.String(), r.err.String(), r.killed)
					case <-time.After(5 * time.Millisecond):
					}
				}
				if p := linePort(t, strings.SplitN(r.out.String(), "\n", 2)[0]); p != "8793" {
					t.Errorf("serving on %s", p)
				}
				for _, a := range r.listened {
					if a != "127.0.0.1:8793" {
						t.Errorf("listened %v", r.listened)
					}
				}
				r.stop(done)
			}
			if strings.Join(r.killed, ",") != tc.killed {
				t.Errorf("killed %v, want %q", r.killed, tc.killed)
			}
		})
	}
}

// Review S1: a service's stdout goes to a log file, so it never prints the
// token; it says where the token is.
func TestUIServiceLogsNoToken(t *testing.T) {
	r := newUIRig(t)
	done, lines := r.startN(3, "--service", "--no-open", "--port", "8793", "--origin", "https://x.example")
	tok, _ := r.readToken()
	want := []string{
		"modelpick ui: http://127.0.0.1:8793/",
		"modelpick ui: https://x.example/",
		"modelpick ui: the token is in " + r.tokenFile() + "; run modelpick ui for the URL with it",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines %q, want %q", lines, want)
	}
	r.stop(done)
	if strings.Contains(r.out.String()+r.err.String(), tok) {
		t.Errorf("the token was printed: stdout %q stderr %q", r.out.String(), r.err.String())
	}
}
