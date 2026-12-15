// Package server implements hostpulse's HTTP endpoints, server timeouts, and graceful shutdown.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/nadarallen/hostpulse/internal/buildinfo"
	"github.com/nadarallen/hostpulse/internal/metrics"
	"github.com/nadarallen/hostpulse/internal/model"
)

const (
	defaultReadHeaderTimeout = 5 * time.Second
	defaultReadTimeout       = 10 * time.Second
	defaultWriteTimeout      = 30 * time.Second
	defaultIdleTimeout       = 60 * time.Second
	defaultMaxHeaderBytes    = 64 << 10 // 64 KiB
	defaultShutdownGrace     = 10 * time.Second
)

const indexHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>hostpulse</title></head>
<body>
  <h1>hostpulse</h1>
  <ul>
    <li><a href="/metrics">/metrics</a></li>
    <li><a href="/healthz">/healthz</a></li>
    <li><a href="/api/v1/snapshot">/api/v1/snapshot</a></li>
  </ul>
</body>
</html>
`

// Snapshotter produces the current Snapshot on demand.
type Snapshotter interface {
	Snapshot(ctx context.Context) (*model.Snapshot, error)
}

type promLogAdapter struct {
	log *slog.Logger
}

func (a promLogAdapter) Println(v ...any) {
	a.log.Warn("promhttp error", "msg", fmt.Sprint(v...))
}

// Handler constructs the HTTP router for /, /metrics, /healthz, and /api/v1/snapshot.
func Handler(g Snapshotter, b buildinfo.Info, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, indexHTML)
		}
	})

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, "ok\n")
		}
	})

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		var snap *model.Snapshot
		if g != nil {
			var err error
			snap, err = g.Snapshot(r.Context())
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Warn("snapshot unavailable for scrape", "error", err)
			}
		}

		reg := metrics.NewRegistry(snap, b, log)
		h := promhttp.HandlerFor(reg, promhttp.HandlerOpts{
			ErrorHandling: promhttp.ContinueOnError,
			ErrorLog:      promLogAdapter{log: log},
		})
		h.ServeHTTP(w, r)
	})

	mux.HandleFunc("GET /api/v1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		if g == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "snapshotter not configured")
			return
		}
		snap, err := g.Snapshot(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		if snap == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "snapshot unavailable")
			return
		}

		data, err := json.Marshal(snap)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(append(data, '\n'))
		}
	})

	return mux
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: msg})
}

// NewHTTPServer creates an http.Server configured with hostpulse's defensive timeouts.
func NewHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
	}
}

// Serve serves HTTP requests on ln until ctx is cancelled, then drains active requests
// for up to grace before returning.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, grace time.Duration, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if grace <= 0 {
		grace = defaultShutdownGrace
	}

	srv := NewHTTPServer(h)
	log.Info("listening", "addr", ln.Addr().String())

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
		return <-errCh
	}
}

// Run binds addr on TCP and calls Serve until ctx is cancelled.
func Run(ctx context.Context, addr string, h http.Handler, grace time.Duration, log *slog.Logger) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	return Serve(ctx, ln, h, grace, log)
}
