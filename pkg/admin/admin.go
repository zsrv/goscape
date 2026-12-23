// Package admin provides the optional supervisor HTTP listener: a tiny server
// that answers two routes, meant to be wired as a container's Kubernetes
// probes, and — only when asked to — the Go profiler.
//
//	GET /healthz — liveness. 200 as soon as the process is up. It deliberately
//	               checks nothing: a process that is merely not ready must be
//	               taken out of Service endpoints, never restart-looped.
//	GET /readyz  — readiness. 200 only when the whole process is ready, else
//	               503 with a short reason and the state of every module.
//	/debug/pprof/ — the runtime profiler (net/http/pprof), only with
//	               admin.pprof: true. See Config.Pprof.
//
// Bind it to a cluster-internal or loopback address inside the pod
// (admin.listen: ":PORT") and probe it from the kubelet. Never publish it
// through a Service, Ingress or gateway: /readyz names the modules this
// process runs and the state each one is in, which is operational detail no
// player-facing port should carry.
//
// The design follows Grafana Loki's internal_server, which serves the same
// purpose for a dskit process. goscape needs its own because its modules do
// not share one HTTP server the way Loki's do — each module owns its listener,
// so a host running only --target=login has no HTTP surface at all, and
// Kubernetes could previously do no better than a tcpSocket probe. This
// listener is owned by the app root, outside the module graph, so it answers
// during module init (a slow cache load) and for targets that serve no HTTP.
//
// It is off by default: an empty Listen yields a server whose Start, Addr and
// Shutdown are all no-ops.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"net/http"
	"net/http/pprof"
	"time"
)

// readHeaderTimeout bounds how long a client may take to send its request
// headers, so a stuck or slow connection cannot hold a goroutine forever.
const readHeaderTimeout = 5 * time.Second

// Config configures the admin HTTP listener. An empty Listen disables it.
type Config struct {
	Listen string `yaml:"listen"`
	// Pprof also serves the Go runtime profiler under /debug/pprof/ on this
	// listener: CPU, heap, goroutine, block and mutex profiles and execution
	// traces, the input of `go tool pprof`. Off by default, and a separate
	// switch from Listen on purpose: a heap profile shows what the process
	// holds in memory, a goroutine dump shows what every connection is
	// doing, and a CPU profile or a trace costs the process time for as long
	// as the caller asks. None of that belongs on a port that anything but
	// an operator can reach.
	Pprof bool `yaml:"pprof"`
}

// RegisterFlagsAndApplyDefaults registers --admin.listen and --admin.pprof.
// The defaults are empty and false: nothing binds unless an operator asks.
func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.Listen, "admin.listen", "",
		"Address for the admin HTTP listener serving GET /healthz (liveness) and GET /readyz (readiness). Empty disables it. Bind it inside the pod only — /readyz reports module names and states.")
	f.BoolVar(&c.Pprof, "admin.pprof", false,
		"Also serve the Go runtime profiler under /debug/pprof/ on the admin listener. Needs admin.listen. Profiles show what the process holds in memory; keep the listener unreachable from outside.")
}

// Validate refuses a profiler with nowhere to serve it: the setting would
// otherwise do nothing, silently.
func (c *Config) Validate() error {
	if c.Pprof && c.Listen == "" {
		return errors.New("admin.pprof is on but admin.listen is empty: the profiler is served on the admin listener")
	}
	return nil
}

// ReadyFunc reports process readiness, a short human reason when not ready
// ("" when ready), and the per-module state map carried in the /readyz body.
// cmd/goscape/app.App.Ready implements it.
type ReadyFunc func(ctx context.Context) (ready bool, reason string, modules map[string]string)

// Server is the admin listener. Build it with NewServer.
type Server struct {
	addr  string
	ready ReadyFunc
	pprof bool

	ln  net.Listener
	srv *http.Server
}

// NewServer builds the server. An empty addr yields a disabled server whose
// Start, Addr and Shutdown are all no-ops.
func NewServer(addr string, ready ReadyFunc) *Server {
	return &Server{addr: addr, ready: ready}
}

// EnablePprof makes the server also answer /debug/pprof/ (Config.Pprof). Call
// it before Start or Handler.
func (s *Server) EnablePprof() { s.pprof = true }

// readyzResponse is the GET /readyz body. Reason is omitted when the process
// is ready; Modules is always an object, never null.
type readyzResponse struct {
	Status  string            `json:"status"`
	Reason  string            `json:"reason,omitempty"`
	Modules map[string]string `json:"modules"`
}

// Handler returns the route mux. Exported so callers and tests can drive the
// routes through httptest without binding a port.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		// A server built without a ReadyFunc fails closed rather than
		// claiming readiness it cannot verify.
		ready, reason, states := false, "no readiness check wired", map[string]string(nil)
		if s.ready != nil {
			ready, reason, states = s.ready(r.Context())
		}
		if states == nil {
			states = map[string]string{}
		}
		body := readyzResponse{Status: "ready", Modules: states}
		code := http.StatusOK
		if !ready {
			body.Status = "not ready"
			body.Reason = reason
			code = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	})
	if s.pprof {
		// The routes net/http/pprof registers on http.DefaultServeMux,
		// minus /debug/pprof/cmdline: `go tool pprof` does not need it, and
		// a command line can carry a secret passed as a flag. (Importing
		// the package registers its handlers on DefaultServeMux too;
		// nothing in goscape serves that mux — pinned by
		// TestNothingServesTheDefaultMux.)
		mux.HandleFunc("GET /debug/pprof/", pprof.Index) // index and the named profiles (heap, goroutine, ...)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
		mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("POST /debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("GET /debug/pprof/cmdline", http.NotFound)
	}
	return mux
}

// Start binds the listener synchronously — a port clash must fail the boot,
// not disappear into a goroutine — and then serves in the background. It is a
// no-op when the listener is disabled.
func (s *Server) Start() error {
	if s.addr == "" {
		return nil
	}
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.srv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
	}
	// Serve always ends in an error: http.ErrServerClosed on the Shutdown
	// path, and on any other path the bind has already succeeded, so the
	// failure is the listener dying under a process that is on its way down
	// anyway. Server carries no logger by design (this package stays
	// module-agnostic), so there is nowhere useful to report it — the
	// boot-blocking failure mode is the bind above, which Start returns
	// synchronously.
	go func() { _ = s.srv.Serve(ln) }()
	return nil
}

// Addr returns the bound address (resolved, so a :0 port is concrete), or ""
// when the listener is disabled or has not been started.
func (s *Server) Addr() string {
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// Shutdown gracefully stops the listener. It is a no-op when the listener is
// disabled or was never started.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.srv == nil {
		return nil
	}
	return s.srv.Shutdown(ctx)
}
