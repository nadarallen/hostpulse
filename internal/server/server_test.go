package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/buildinfo"
	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

type fakeSnapshotter struct {
	fn func(ctx context.Context) (*model.Snapshot, error)
}

func (f fakeSnapshotter) Snapshot(ctx context.Context) (*model.Snapshot, error) {
	return f.fn(ctx)
}

func sampleSnapshot() *model.Snapshot {
	return &model.Snapshot{
		Timestamp: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		Hostname:  "node-1",
		Host: &model.Host{
			CPU:  model.CPU{Count: 4},
			Load: model.Load{Load1: 0.75},
		},
		Collectors: []model.CollectorStatus{
			{Name: "host", Success: true, DurationSeconds: 0.01},
		},
	}
}

func TestHealthz(t *testing.T) {
	t.Parallel()

	h := Handler(nil, buildinfo.Get(), nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "ok\n" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "ok\n")
	}
}

func TestMetricsEndpoint(t *testing.T) {
	t.Parallel()

	g := fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
		return sampleSnapshot(), nil
	}}
	h := Handler(g, buildinfo.Info{Version: "1.0.0", Commit: "abc", GoVersion: "go1.27.0"}, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"hostpulse_build_info", "hostpulse_cpus 4"} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics body missing %q", want)
		}
	}
}

func TestMetricsEndpointSurvivesBadLabel(t *testing.T) {
	t.Parallel()

	snap := sampleSnapshot()
	snap.Host.Filesystems = []model.Filesystem{
		{Device: "/dev/sda1", Mountpoint: "/mnt/\xff", FSType: "ext4", SizeBytes: 100, FreeBytes: 50, AvailBytes: 50},
	}

	g := fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
		return snap, nil
	}}
	h := Handler(g, buildinfo.Get(), nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "hostpulse_load1 0.75") {
		t.Errorf("metrics body missing hostpulse_load1 0.75")
	}
}

func TestMetricsHandlerUsesRequestContext(t *testing.T) {
	t.Parallel()

	var sawCancelled bool
	g := fakeSnapshotter{fn: func(ctx context.Context) (*model.Snapshot, error) {
		<-ctx.Done()
		sawCancelled = errors.Is(ctx.Err(), context.Canceled)
		return nil, ctx.Err()
	}}
	h := Handler(g, buildinfo.Get(), nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil)
	h.ServeHTTP(rec, req)

	if !sawCancelled {
		t.Fatal("Snapshotter did not observe cancelled request context")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with snapshot_success 0", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "hostpulse_snapshot_success 0") {
		t.Errorf("missing hostpulse_snapshot_success 0")
	}
}

func TestSnapshotEndpointJSON(t *testing.T) {
	t.Parallel()

	want := sampleSnapshot()
	g := fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
		return want, nil
	}}
	h := Handler(g, buildinfo.Get(), nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/snapshot", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var got model.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode JSON failed: %v", err)
	}
	if got.Hostname != want.Hostname || got.Host == nil || got.Host.CPU.Count != 4 {
		t.Errorf("decoded snapshot = %+v", got)
	}
}

func TestSnapshotEndpointUnavailable(t *testing.T) {
	t.Parallel()

	g := fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
		return nil, errors.New("timed out after 15s")
	}}
	h := Handler(g, buildinfo.Get(), nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/snapshot", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error JSON failed: %v", err)
	}
	if !strings.Contains(payload["error"], "timed out") {
		t.Errorf("error payload = %+v", payload)
	}
}

func TestSnapshotJSONHasNoSecret(t *testing.T) {
	t.Parallel()

	creds := "u:p"
	p := config.Probe{
		Type:   "http",
		Target: "https://" + creds + "@example.com/health?token=secret123#frag",
	}
	snap := sampleSnapshot()
	snap.Probes = []model.Probe{
		{Name: "api", Type: "http", Target: p.DisplayTarget(), Success: true},
	}

	g := fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
		return snap, nil
	}}
	h := Handler(g, buildinfo.Get(), nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/snapshot", nil)
	h.ServeHTTP(rec, req)

	body := rec.Body.String()
	if strings.Contains(body, "token=") || strings.Contains(body, creds) {
		t.Fatalf("secret leaked in snapshot JSON: %s", body)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	t.Parallel()

	h := Handler(nil, buildinfo.Get(), nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/metrics", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, "GET") {
		t.Errorf("Allow header = %q, want GET", allow)
	}
}

func TestNotFound(t *testing.T) {
	t.Parallel()

	h := Handler(nil, buildinfo.Get(), nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/nonexistent", nil)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}

	recRoot := httptest.NewRecorder()
	reqRoot := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	h.ServeHTTP(recRoot, reqRoot)
	if recRoot.Code != http.StatusOK || !strings.Contains(recRoot.Body.String(), "/metrics") {
		t.Errorf("GET / = %d %q", recRoot.Code, recRoot.Body.String())
	}
}

func TestServerTimeoutsSet(t *testing.T) {
	t.Parallel()

	srv := NewHTTPServer(Handler(nil, buildinfo.Get(), nil))
	if srv.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, want 5s", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 10*time.Second {
		t.Errorf("ReadTimeout = %v, want 10s", srv.ReadTimeout)
	}
	if srv.WriteTimeout != 30*time.Second {
		t.Errorf("WriteTimeout = %v, want 30s", srv.WriteTimeout)
	}
	if srv.IdleTimeout != 60*time.Second {
		t.Errorf("IdleTimeout = %v, want 60s", srv.IdleTimeout)
	}
	if srv.MaxHeaderBytes != 64<<10 {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, 64<<10)
	}
}

func TestServeGracefulShutdown(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "done\n")
	})

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	ctx, cancel := context.WithCancel(context.Background())
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- Serve(ctx, ln, h, 2*time.Second, logger)
	}()

	reqDone := make(chan int, 1)
	go func() {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+addr+"/", nil)
		if err != nil {
			reqDone <- -1
			return
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			reqDone <- -2
			return
		}
		_ = resp.Body.Close()
		reqDone <- resp.StatusCode
	}()

	<-started
	cancel()
	time.Sleep(20 * time.Millisecond)
	close(release)

	if code := <-reqDone; code != http.StatusOK {
		t.Fatalf("in-flight request status = %d, want 200", code)
	}
	if err := <-serveErrCh; err != nil {
		t.Fatalf("Serve returned %v, want nil", err)
	}
	if !strings.Contains(logBuf.String(), "listening") || !strings.Contains(logBuf.String(), "addr="+addr) {
		t.Errorf("log = %q, want listening addr=%s", logBuf.String(), addr)
	}
}
