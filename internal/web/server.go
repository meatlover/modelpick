package web

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
)

// errorLog receives the detail of every error the page is not shown.
var errorLog = log.New(os.Stderr, "modelpick ui: ", log.LstdFlags)

//go:embed static
var staticFS embed.FS

// Option configures NewServer.
type Option func(*serverConfig)

type serverConfig struct {
	origin   PublicOrigin
	pingInfo func() PingInfo
}

// WithOrigin also accepts requests addressed to o: Host o's host[:port]
// (any case) and Origin o exactly. Loopback stays accepted.
func WithOrigin(o PublicOrigin) Option { return func(c *serverConfig) { c.origin = o } }

// PingInfo is what an authenticated GET /api/ping reports in its headers.
type PingInfo struct {
	BinaryReplaced bool
	Service        bool
	Pid            int // 0: not sent
}

// WithPingInfo sets what GET /api/ping reports (HeaderBinaryReplaced,
// HeaderService); without it both are "false".
func WithPingInfo(f func() PingInfo) Option { return func(c *serverConfig) { c.pingInfo = f } }

// NewServer returns the page's handler. port is what Host and Origin are
// checked against; token is the only credential.
func NewServer(b Backend, port int, token string, opts ...Option) http.Handler {
	var cfg serverConfig
	for _, o := range opts {
		o(&cfg)
	}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err) // the embedded tree always has static/
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ping", only(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		var info PingInfo
		if cfg.pingInfo != nil {
			info = cfg.pingInfo()
		}
		w.Header().Set(HeaderBinaryReplaced, strconv.FormatBool(info.BinaryReplaced))
		w.Header().Set(HeaderService, strconv.FormatBool(info.Service))
		if info.Pid > 0 {
			w.Header().Set(HeaderPid, strconv.Itoa(info.Pid))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("/api/state", only(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, normalState(b.State()))
	}))
	mux.HandleFunc("/api/usage", only(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, normalUsage(b.Usage()))
	}))
	mux.HandleFunc("/api/doctor", only(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, normalDoctor(b.Doctor()))
	}))
	mux.HandleFunc("/api/usage/{account}/refresh", only(http.MethodPost, refreshHandler(b)))
	mux.HandleFunc("/api/doctor/all", only(http.MethodPost, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, normalDoctor(b.DoctorAll()))
	}))
	mux.HandleFunc("/api/op", only(http.MethodPost, opHandler(b)))
	mux.Handle("/", http.FileServerFS(sub))
	return withHeaders(guard(mux, port, token, cfg.origin))
}

// only answers any method but method (and HEAD, for GET) 405 with Allow.
// The routes it wraps carry no method, because the catch-all "/" would
// otherwise turn a wrong method into 404.
func only(method string, next http.HandlerFunc) http.HandlerFunc {
	allow := method
	if method == http.MethodGet {
		allow = "GET, HEAD"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method && (method != http.MethodGet || r.Method != http.MethodHead) {
			w.Header().Set("Allow", allow)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next(w, r)
	}
}

func refreshHandler(b Backend) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		account := r.PathValue("account")
		row, err := b.Refresh(account)
		if err != nil {
			reason := account + ": refresh failed"
			if ref, ok := asRefused(err); ok {
				reason = ref.Reason
			} else {
				errorLog.Printf("refresh %s: %v", account, err)
			}
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"reason": reason})
			return
		}
		writeJSON(w, http.StatusOK, normalRow(row))
	}
}

func opHandler(b Backend) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req OpRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"reason": "request body too large"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"reason": "bad request body"})
			return
		}
		res, err := b.Apply(req)
		if err == nil {
			writeJSON(w, http.StatusOK, normalOpResult(res))
			return
		}
		if c, ok := asConflict(err); ok {
			writeJSON(w, http.StatusConflict, map[string]string{"sha256": c.SHA256})
			return
		}
		if ref, ok := asRefused(err); ok {
			body := map[string]any{"reason": ref.Reason}
			if ref.Uses > 0 {
				body["uses"] = ref.Uses
			}
			writeJSON(w, http.StatusUnprocessableEntity, body)
			return
		}
		// Final review Important 5: the detail can hold a path or a vendor's
		// words; the page gets a fixed text and stderr gets the error.
		errorLog.Printf("op %s: %v", req.Op, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"reason": "internal error"})
	}
}

// asConflict finds a Conflict in err's chain, as a value or a pointer.
func asConflict(err error) (Conflict, bool) {
	var v Conflict
	if errors.As(err, &v) {
		return v, true
	}
	var p *Conflict
	if errors.As(err, &p) && p != nil {
		return *p, true
	}
	return Conflict{}, false
}

// asRefused finds a Refused in err's chain, as a value or a pointer.
func asRefused(err error) (Refused, bool) {
	var v Refused
	if errors.As(err, &v) {
		return v, true
	}
	var p *Refused
	if errors.As(err, &p) && p != nil {
		return *p, true
	}
	return Refused{}, false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // a failed write means the client left
}

// withHeaders sets the CSP (and no CORS) before anything else can respond;
// frame-ancestors 'none' keeps the page out of another site's frame, and
// no Referer ever carries a URL of the page.
func withHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer") // the token is long-lived
		next.ServeHTTP(w, r)
	})
}
