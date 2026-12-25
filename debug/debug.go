// Package debug serves debugging endpoints on their own port: pprof,
// runtime stats, build info and the live log level.
//
// Run it on an address that only you can reach, never on the public port:
//
//	if cfg.DebugAddr != "" { // off unless an address is set
//		a.Add("debug", debug.NewServer(cfg.DebugAddr, debug.WithLogLevel(levelVar)))
//	}
//
// An address without a host (":6060") binds to 127.0.0.1. Give the host
// explicitly ("0.0.0.0:6060") to reach it from outside, for example from
// the host into a container.
//
// Endpoints:
//
//	/debug/pprof/          profiles (go tool pprof http://127.0.0.1:6060/debug/pprof/profile)
//	/debug/vars            expvar (memstats, cmdline, your own vars)
//	/debug/runtime         goroutines, GOMAXPROCS, memory, GC, uptime (JSON)
//	/debug/buildinfo       module, version, VCS revision, Go version, deps (JSON)
//	/debug/loglevel        GET the level; PUT {"level":"debug"} to change it (with WithLogLevel)
//
// Importing this package imports net/http/pprof and expvar, which also
// register their handlers on [http.DefaultServeMux]. Serve your public
// handlers from your own [http.ServeMux], not the default one.
package debug

import (
	"expvar"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"runtime"
	rdebug "runtime/debug"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
)

type config struct {
	level *slog.LevelVar
	extra []route
}

type route struct {
	pattern string
	h       http.Handler
}

// Option configures [Handler] and [NewServer].
type Option func(*config)

// WithLogLevel serves /debug/loglevel, which reads and sets lv. Pass the
// LevelVar given to logger.Options so a change applies to the running
// logger.
func WithLogLevel(lv *slog.LevelVar) Option { return func(c *config) { c.level = lv } }

// WithHandler serves h at pattern (a [http.ServeMux] pattern) next to the
// built-in endpoints.
func WithHandler(pattern string, h http.Handler) Option {
	return func(c *config) { c.extra = append(c.extra, route{pattern, h}) }
}

var started = time.Now()

// Handler returns the debug endpoints. Use it to mount them on a server of
// your own; [NewServer] is the usual way.
func Handler(opts ...Option) http.Handler {
	var c config
	for _, o := range opts {
		o(&c)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	mux.Handle("GET /debug/vars", expvar.Handler())
	mux.HandleFunc("GET /debug/runtime", runtimeStats)
	mux.HandleFunc("GET /debug/buildinfo", buildInfo)
	if c.level != nil {
		mux.HandleFunc("GET /debug/loglevel", getLevel(c.level))
		mux.HandleFunc("PUT /debug/loglevel", setLevel(c.level))
	}
	for _, r := range c.extra {
		mux.Handle(r.pattern, r.h)
	}
	return mux
}

// NewServer returns the debug endpoints as an [httpx.Server] on addr. An
// address without a host binds to 127.0.0.1. The write timeout is off, so
// CPU profiles and traces longer than a minute work.
func NewServer(addr string, opts ...Option) *httpx.Server {
	s := httpx.NewServer(LocalAddr(addr), Handler(opts...))
	s.HTTP.WriteTimeout = 0
	return s
}

// LocalAddr returns addr with host 127.0.0.1 when addr has no host
// (":6060" -> "127.0.0.1:6060"). Other addresses are returned unchanged.
func LocalAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "" {
		return addr
	}
	return net.JoinHostPort("127.0.0.1", port)
}

// Runtime is the body of /debug/runtime.
type Runtime struct {
	GoVersion    string  `json:"go_version"`
	GOMAXPROCS   int     `json:"gomaxprocs"`
	NumCPU       int     `json:"num_cpu"`
	Goroutines   int     `json:"goroutines"`
	HeapAlloc    uint64  `json:"heap_alloc_bytes"`
	HeapObjects  uint64  `json:"heap_objects"`
	Sys          uint64  `json:"sys_bytes"`
	NumGC        uint32  `json:"num_gc"`
	PauseTotal   string  `json:"gc_pause_total"`
	LastGC       string  `json:"last_gc,omitempty"`
	GCCPUPercent float64 `json:"gc_cpu_percent"`
	Uptime       string  `json:"uptime"`
}

func runtimeStats(w http.ResponseWriter, _ *http.Request) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	rt := Runtime{
		GoVersion:    runtime.Version(),
		GOMAXPROCS:   runtime.GOMAXPROCS(0),
		NumCPU:       runtime.NumCPU(),
		Goroutines:   runtime.NumGoroutine(),
		HeapAlloc:    m.HeapAlloc,
		HeapObjects:  m.HeapObjects,
		Sys:          m.Sys,
		NumGC:        m.NumGC,
		PauseTotal:   time.Duration(m.PauseTotalNs).String(),
		GCCPUPercent: m.GCCPUFraction * 100,
		Uptime:       time.Since(started).Round(time.Second).String(),
	}
	if m.LastGC != 0 {
		rt.LastGC = time.Unix(0, int64(m.LastGC)).UTC().Format(time.RFC3339) //nolint:gosec // nanoseconds since 1970 fit in int64
	}
	httpx.WriteJSON(w, http.StatusOK, rt)
}

// BuildInfo is the body of /debug/buildinfo.
type BuildInfo struct {
	GoVersion string            `json:"go_version"`
	Path      string            `json:"path"`
	Module    string            `json:"module"`
	Version   string            `json:"version"`
	Settings  map[string]string `json:"settings,omitempty"`
	Deps      map[string]string `json:"deps,omitempty"`
}

func buildInfo(w http.ResponseWriter, r *http.Request) {
	bi, ok := rdebug.ReadBuildInfo()
	if !ok {
		httpx.WriteError(w, r, errs.New(errs.Unavailable, "build info not available"))
		return
	}
	out := BuildInfo{
		GoVersion: bi.GoVersion,
		Path:      bi.Path,
		Module:    bi.Main.Path,
		Version:   bi.Main.Version,
		Settings:  map[string]string{},
		Deps:      map[string]string{},
	}
	for _, s := range bi.Settings {
		out.Settings[s.Key] = s.Value
	}
	for _, d := range bi.Deps {
		v := d.Version
		if d.Replace != nil {
			v += " => " + d.Replace.Path + " " + d.Replace.Version
		}
		out.Deps[d.Path] = v
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// Level is the body of /debug/loglevel.
type Level struct {
	Level string `json:"level"`
}

func getLevel(lv *slog.LevelVar) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, Level{Level: lv.Level().String()})
	}
}

func setLevel(lv *slog.LevelVar) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in Level
		if err := httpx.DecodeJSON(r, &in); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		var l slog.Level
		if err := l.UnmarshalText([]byte(in.Level)); err != nil {
			httpx.WriteError(w, r, errs.New(errs.Invalid, `level must be "debug", "info", "warn" or "error"`))
			return
		}
		old := lv.Level()
		lv.Set(l)
		slog.InfoContext(r.Context(), "log level changed", "from", old.String(), "to", l.String())
		httpx.WriteJSON(w, http.StatusOK, Level{Level: l.String()})
	}
}
