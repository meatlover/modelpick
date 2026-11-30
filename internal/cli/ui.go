package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/meatlover/modelpick/internal/app"
	"github.com/meatlover/modelpick/internal/platform"
	"github.com/meatlover/modelpick/internal/web"
	"github.com/meatlover/modelpick/internal/web/live"
)

// uiEnv is what `modelpick ui` takes from the machine; tests replace it.
type uiEnv struct {
	Listen   func(addr string) (net.Listener, error)
	Ping     func(port int, token string) pingReply // the instance on port, asked with token
	Open     func(url string) error
	Signal   func() (<-chan os.Signal, func()) // the stop request, and its release
	PidAlive func(pid int) bool
	Kill     func(pid int, sig syscall.Signal) error
	// Now and Sleep pace the bounded waits for another instance.
	Now   func() time.Time
	Sleep func(time.Duration)
	// Tick is a ticker for the service's check of its own executable, and
	// its release.
	Tick func(time.Duration) (<-chan time.Time, func())
	// BinaryReplaced says whether the running executable was replaced on disk
	// since start; nil means never.
	BinaryReplaced func() bool
	Pid            int
}

// pingReply is what an instance answered to GET /api/ping?t=<token>.
type pingReply struct {
	Answered bool // 204: it takes the token
	Replaced bool // its executable was replaced on disk, or it predates the header
	Service  bool // it runs with --service
	Pid      int  // the pid it reported; 0 when it predates the header
}

// uiState is the content of <cache>/ui.json.
type uiState struct {
	Pid    int    `json:"pid"`
	Port   int    `json:"port"`
	Token  string `json:"token"`            // the token the instance answers to
	Origin string `json:"origin,omitempty"` // its --origin, if any
}

func realUIEnv() uiEnv {
	return uiEnv{
		Listen: func(addr string) (net.Listener, error) { return net.Listen("tcp", addr) },
		Ping:   pingInstance,
		Open:   platform.OpenBrowser,
		Signal: func() (<-chan os.Signal, func()) {
			ch := make(chan os.Signal, 1)
			signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
			return ch, func() { signal.Stop(ch) }
		},
		PidAlive: pidAlive,
		Kill:     syscall.Kill,
		Now:      time.Now,
		Sleep:    time.Sleep,
		Tick: func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		},
		BinaryReplaced: binaryReplacedFunc(executablePath, os.Stat),
		Pid:            os.Getpid(),
	}
}

// pidAlive: signal 0 reports whether the process exists; EPERM means it
// exists under another user.
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// pingClient talks to 127.0.0.1 only. Proxy nil says so outright: the
// default transport reads HTTP_PROXY, and only Go's loopback bypass would
// keep the ping off a proxy.
func pingClient() *http.Client {
	return &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
}

// pingInstance asks the instance on port whether it takes token, within 1 s,
// and reads its state from the headers. An instance that answers without
// web.HeaderBinaryReplaced predates it, so it is older than this binary and
// counts as replaced.
func pingInstance(port int, token string) pingReply {
	c := pingClient()
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping?t=%s", port, token))
	if err != nil {
		return pingReply{}
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return pingReply{}
	}
	pid, err := strconv.Atoi(resp.Header.Get(web.HeaderPid))
	if err != nil || pid < 0 {
		pid = 0
	}
	return pingReply{
		Answered: true,
		Replaced: resp.Header.Get(web.HeaderBinaryReplaced) != "false",
		Service:  resp.Header.Get(web.HeaderService) == "true",
		Pid:      pid,
	}
}

func runUI(args []string, stdout, stderr io.Writer, d app.Deps) int {
	return runUIWith(args, stdout, stderr, d, realUIEnv())
}

// uiRun is one `modelpick ui`: its flags, its seams and its files.
type uiRun struct {
	env            uiEnv
	stdout, stderr io.Writer
	file           string // <cache>/ui.json
	tokenFile      string // <cache>/ui-token
	port           int    // --port, 0 when not given
	noOpen         bool
	service        bool
	origin         web.PublicOrigin
}

// runUIWith is `modelpick ui`: serve the page against the real config until
// SIGINT or SIGTERM, or reuse an up-to-date instance that is already
// serving. A stale instance (its executable replaced on disk) is replaced:
// stopped and served over, or, when it is a service, waited for until it
// restarts itself. With --service it never reuses: whatever answers is
// stopped, and the service exits once its own executable is replaced.
func runUIWith(args []string, stdout, stderr io.Writer, d app.Deps, env uiEnv) int {
	u, code := parseUIArgs(args, stdout, stderr, env)
	if u == nil {
		return code
	}
	if d.Home == "" {
		fmt.Fprintf(stderr, "modelpick: %v\n", app.ErrNoHome)
		return 1
	}
	cache := platform.CacheDir(d.Getenv, d.Home)
	u.file, u.tokenFile = filepath.Join(cache, "ui.json"), filepath.Join(cache, "ui-token")
	token, err := loadUIToken(u.tokenFile)
	if err != nil {
		fmt.Fprintf(stderr, "modelpick: ui: %v\n", err)
		return 1
	}
	prev, _ := readUIState(u.file) // zero when missing or unreadable
	var victims []int
	var deadline time.Time
	for _, c := range u.candidates(prev, token) {
		victim, dl, code, exit := u.settle(c, victims)
		if exit {
			return code
		}
		if victim > 0 {
			victims, deadline = append(victims, victim), dl
		}
	}
	var ln net.Listener
	if len(victims) > 0 {
		var reused bool
		if ln, reused, err = u.listenAfterStop(prev.Port, victims, deadline); reused {
			return 0
		}
	} else {
		ln, err = listenUI(env, u.port, prev.Port)
	}
	if err != nil {
		fmt.Fprintf(stderr, "modelpick: ui: %v\n", err)
		return 1
	}
	return u.serve(ln, token, d)
}

// parseUIArgs reads the flags; a nil run means exit with the code.
func parseUIArgs(args []string, stdout, stderr io.Writer, env uiEnv) (*uiRun, int) {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	port := fs.Int("port", 0, "")
	noOpen := fs.Bool("no-open", false, "")
	service := fs.Bool("service", false, "")
	origin := fs.String("origin", "", "")
	if err := fs.Parse(args); err != nil {
		return nil, badUsage(stderr, "ui: "+err.Error())
	}
	if fs.NArg() > 0 {
		return nil, badUsage(stderr, fmt.Sprintf("ui: unexpected argument %q", fs.Arg(0)))
	}
	u := &uiRun{env: env, stdout: stdout, stderr: stderr, port: *port, noOpen: *noOpen, service: *service}
	originSet := false
	fs.Visit(func(f *flag.Flag) { originSet = originSet || f.Name == "origin" })
	if originSet {
		o, err := web.ParseOrigin(*origin)
		if err != nil {
			return nil, badUsage(stderr, fmt.Sprintf("ui: --origin %q: %v", *origin, err))
		}
		u.origin = o
	}
	return u, 0
}

// candidates are where another instance may answer: the one ui.json
// names, and with --port that port, asked with ui-token's token, since
// ui.json may be missing or name another port or an older token (so a
// deleted cache cannot leave a service failing on "address in use").
func (u *uiRun) candidates(prev uiState, token string) []uiState {
	var cs []uiState
	if prev.Port > 0 {
		cs = append(cs, prev)
	}
	if u.port > 0 && (prev.Port != u.port || prev.Token != token) {
		cs = append(cs, uiState{Port: u.port, Token: token})
	}
	return cs
}

// holder asks c's port, with c's token, who answers. Every instance of a
// user shares the token, so the answer alone names no process: the pid is
// the one the answer reports. An instance from before that header has a
// token of its own, so it is c's recorded pid, if that is alive.
func (u *uiRun) holder(c uiState) (uiState, pingReply, bool) {
	r := u.env.Ping(c.Port, c.Token)
	if !r.Answered {
		return uiState{}, r, false
	}
	if r.Pid <= 0 {
		if c.Pid <= 0 || !u.env.PidAlive(c.Pid) {
			return uiState{}, r, false
		}
		r.Pid = c.Pid
	}
	c.Pid = r.Pid
	return c, r, true
}

// settle deals with whatever answers at c. Only the pid that answered is
// ever signalled, never one merely recorded in ui.json, which may have been
// reused. exit says the run ends with code (reused, or failed); otherwise
// victim, when > 0, was stopped and its port may be waited for until
// deadline. A pid already stopped is skipped.
func (u *uiRun) settle(c uiState, stopped []int) (victim int, deadline time.Time, code int, exit bool) {
	h, reply, ok := u.holder(c)
	switch {
	case !ok || slices.Contains(stopped, h.Pid):
		return 0, deadline, 0, false
	case !u.service && !reply.Replaced:
		u.announce(h)
		return 0, deadline, 0, true
	case !u.service && reply.Service:
		return 0, deadline, u.waitForService(h), true
	}
	reason := "its modelpick was replaced on disk"
	if !reply.Replaced {
		reason = "--service replaces it"
	}
	deadline, ok = u.stop(h, reason)
	if !ok {
		return 0, deadline, 1, true
	}
	return h.Pid, deadline, 0, false
}

const (
	uiStopWait         = 10 * time.Second // for a stopped instance to exit and free its port
	uiServiceWait      = 30 * time.Second // for a stale service to restart itself (launchd throttles 10 s)
	uiPoll             = 250 * time.Millisecond
	uiBinaryCheckEvery = 10 * time.Second // the service's check of its own executable
)

// stop sends SIGTERM to the instance in s and waits, bounded, for its pid to
// go. It returns the deadline the port may still be waited for until.
// SIGKILL is never sent: an instance that ignores SIGTERM is reported.
func (u *uiRun) stop(s uiState, reason string) (time.Time, bool) {
	fmt.Fprintf(u.stderr, "modelpick ui: stopping pid %d on port %d (SIGTERM): %s\n", s.Pid, s.Port, reason)
	deadline := u.env.Now().Add(uiStopWait)
	if err := u.env.Kill(s.Pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		fmt.Fprintf(u.stderr, "modelpick: ui: stop pid %d: %v\n", s.Pid, err)
		return deadline, false
	}
	for u.env.PidAlive(s.Pid) {
		if !u.env.Now().Before(deadline) {
			fmt.Fprintf(u.stderr, "modelpick: ui: pid %d did not exit within %s of SIGTERM; stop it (kill %d) and run modelpick ui again\n",
				s.Pid, uiStopWait, s.Pid)
			return deadline, false
		}
		u.env.Sleep(uiPoll)
	}
	return deadline, true
}

// listenAfterStop listens on --port, else the stopped instance's port,
// retrying until deadline while it frees. Meanwhile an up-to-date instance
// that took it (launchd respawned one) is reused instead (reused true),
// except by --service. A port still taken at the deadline is an error with
// --port; without it any free port does.
func (u *uiRun) listenAfterStop(prevPort int, victims []int, deadline time.Time) (ln net.Listener, reused bool, err error) {
	port := u.port
	if port == 0 {
		port = prevPort
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for {
		if ln, err = u.env.Listen(addr); err == nil {
			return ln, false, nil
		}
		if cur, ok := u.current(victims); ok && !u.service {
			u.announce(cur)
			return nil, true, nil
		}
		if !u.env.Now().Before(deadline) {
			break
		}
		u.env.Sleep(uiPoll)
	}
	if u.port != 0 {
		return nil, false, fmt.Errorf("port %d is still in use %s after pid %d was stopped", port, uiStopWait, victims[len(victims)-1])
	}
	ln, err = u.env.Listen("127.0.0.1:0")
	return ln, false, err
}

// current returns the instance ui.json names when it answers with its
// token, runs an executable that was not replaced and is not one of skip.
func (u *uiRun) current(skip []int) (uiState, bool) {
	cur, ok := readUIState(u.file)
	if !ok {
		return uiState{}, false
	}
	h, r, ok := u.holder(cur)
	return h, ok && !r.Replaced && !slices.Contains(skip, h.Pid)
}

// waitForService waits, bounded, for a stale service to be restarted with
// the new executable (it exits by itself and launchd starts it again), and
// reuses the new one. It never signals the service.
func (u *uiRun) waitForService(stale uiState) int {
	fmt.Fprintf(u.stderr, "modelpick ui: the service on port %d runs a replaced modelpick; waiting up to %s for it to restart\n",
		stale.Port, uiServiceWait)
	deadline := u.env.Now().Add(uiServiceWait)
	for u.env.Now().Before(deadline) {
		u.env.Sleep(uiPoll)
		if cur, ok := u.current(nil); ok {
			u.announce(cur)
			return 0
		}
	}
	fmt.Fprintf(u.stderr, "modelpick: ui: the service on port %d (pid %d) runs a replaced modelpick and no up-to-date one answered within %s; "+
		"restart it (its launchd agent), or stop it and run modelpick ui again\n", stale.Port, stale.Pid, uiServiceWait)
	return 1
}

// listenUI listens on loopback: the asked-for port, else the previous run's
// port when it is free (the page keeps its localStorage), else a free one.
func listenUI(env uiEnv, port, prevPort int) (net.Listener, error) {
	if port == 0 && prevPort > 0 {
		if ln, err := env.Listen(fmt.Sprintf("127.0.0.1:%d", prevPort)); err == nil {
			return ln, nil
		}
	}
	return env.Listen(fmt.Sprintf("127.0.0.1:%d", port))
}

func (u *uiRun) serve(ln net.Listener, token string, d app.Deps) int {
	env := u.env
	port := ln.Addr().(*net.TCPAddr).Port
	state := uiState{Pid: env.Pid, Port: port, Token: token, Origin: u.origin.String()}
	if err := writeUIState(u.file, state); err != nil {
		_ = ln.Close()
		fmt.Fprintf(u.stderr, "modelpick: ui: write %s: %v\n", u.file, err)
		return 1
	}
	replaced := env.BinaryReplaced
	if replaced == nil {
		replaced = func() bool { return false }
	}
	backend := live.New(d, platform.ConfigPath(d.Getenv, d.Home), live.WithBinaryCheck(replaced))
	opts := []web.Option{web.WithPingInfo(func() web.PingInfo {
		return web.PingInfo{BinaryReplaced: replaced(), Service: u.service, Pid: env.Pid}
	})}
	if !u.origin.IsZero() {
		opts = append(opts, web.WithOrigin(u.origin))
	}
	srv := &http.Server{Handler: web.NewServer(backend, port, token, opts...), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(u.stderr, "modelpick ui: %v\n", err)
		}
	}()
	stop, release := env.Signal()
	defer release()
	var tick <-chan time.Time // nil, never ready, unless --service
	if u.service {
		c, stopTick := env.Tick(uiBinaryCheckEvery)
		defer stopTick()
		tick = c
	}
	u.announceSelf(state)
wait:
	for {
		select {
		case <-stop:
			break wait
		case <-tick:
			if replaced() {
				fmt.Fprintln(u.stderr, "modelpick ui: the modelpick executable was replaced on disk; exiting so it restarts with the new one")
				break wait
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx) // a slow client does not delay exit
	backend.Close()
	if cur, ok := readUIState(u.file); ok && cur.Pid == env.Pid {
		_ = os.Remove(u.file)
	}
	return 0
}

func uiURL(port int, token string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/?t=%s", port, token)
}

// announce prints the instance's URLs with its token and opens the local
// one unless noOpen; a failed open is a note.
func (u *uiRun) announce(s uiState) {
	u.printURLs(s, true)
	u.open(s)
}

// announceSelf is announce for the instance this run serves. A service's
// stdout goes to a log file, so it prints the URLs without the token and
// says where the token is.
func (u *uiRun) announceSelf(s uiState) {
	if !u.service {
		u.announce(s)
		return
	}
	u.printURLs(s, false)
	fmt.Fprintf(u.stdout, "modelpick ui: the token is in %s; run modelpick ui for the URL with it\n", u.tokenFile)
	u.open(s)
}

// printURLs prints the local URL and, when the instance has one, the
// public URL, each with ?t=<token> when withToken.
func (u *uiRun) printURLs(s uiState, withToken bool) {
	q := "/"
	if withToken {
		q = "/?t=" + s.Token
	}
	fmt.Fprintf(u.stdout, "modelpick ui: http://127.0.0.1:%d%s\n", s.Port, q)
	if o, err := web.ParseOrigin(s.Origin); s.Origin != "" && err == nil {
		fmt.Fprintf(u.stdout, "modelpick ui: %s%s\n", o, q)
	}
}

func (u *uiRun) open(s uiState) {
	if u.noOpen {
		return
	}
	if err := u.env.Open(uiURL(s.Port, s.Token)); err != nil {
		fmt.Fprintf(u.stderr, "modelpick ui: could not open a browser: %v\n", err)
	}
}

// loadUIToken returns the token in file, the one every run of this user
// serves with, so a cookie or a saved link outlives a restart. A file that
// is missing, not 64 hex digits, or readable by others is replaced by a new
// token, written atomically with mode 0600.
func loadUIToken(file string) (string, error) {
	if fi, err := os.Lstat(file); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 == 0 {
		if b, err := os.ReadFile(file); err == nil {
			if tok := strings.TrimSpace(string(b)); web.ValidToken(tok) {
				return tok, nil
			}
		}
	}
	tok, err := web.NewToken()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	// WriteFileAtomic keeps an existing file's mode; a new file is 0600.
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := platform.WriteFileAtomic(file, []byte(tok+"\n")); err != nil {
		return "", fmt.Errorf("write %s: %w", file, err)
	}
	return tok, nil
}

func readUIState(file string) (uiState, bool) {
	var s uiState
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &s) != nil || s.Pid <= 0 || s.Port <= 0 || s.Token == "" {
		return uiState{}, false
	}
	return s, true
}

func writeUIState(file string, s uiState) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return platform.WriteFileAtomic(file, append(data, '\n'))
}
