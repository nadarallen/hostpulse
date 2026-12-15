package docker

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClientGetDecodesJSON(t *testing.T) {
	t.Parallel()

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" || r.URL.RawQuery != "all=1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"Id":"abc","Names":["/web"]}]`))
	}))

	c := newClient(fd.socket, 2*time.Second)
	t.Cleanup(c.http.CloseIdleConnections)

	var out []struct {
		ID    string   `json:"Id"`
		Names []string `json:"Names"`
	}
	if err := c.get(context.Background(), "/containers/json?all=1", &out); err != nil {
		t.Fatalf("get failed: %v", err)
	}
	if len(out) != 1 || out[0].ID != "abc" || len(out[0].Names) != 1 || out[0].Names[0] != "/web" {
		t.Fatalf("decoded = %+v", out)
	}
}

func TestClientNon2xxReturnsAPIError(t *testing.T) {
	t.Parallel()

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"boom"}`))
	}))

	c := newClient(fd.socket, 2*time.Second)
	t.Cleanup(c.http.CloseIdleConnections)

	err := c.get(context.Background(), "/containers/json", nil)
	if err == nil {
		t.Fatal("expected error for 500 response, got nil")
	}

	var ae *apiError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *apiError, got %T (%v)", err, err)
	}
	if ae.Status != 500 || ae.Message != "boom" {
		t.Errorf("apiError = %+v, want Status=500 Message=boom", ae)
	}
	if !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "boom") {
		t.Errorf("error = %q, want 500 and boom", err.Error())
	}
}

func TestClientOnlySendsGET(t *testing.T) {
	t.Parallel()

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))

	c := newClient(fd.socket, 2*time.Second)
	t.Cleanup(c.http.CloseIdleConnections)

	for _, path := range []string{"/containers/json?all=1", "/containers/1/json", "/containers/1/stats?stream=false&one-shot=true"} {
		var out map[string]any
		if err := c.get(context.Background(), path, &out); err != nil {
			t.Fatalf("get(%s) failed: %v", path, err)
		}
	}

	methods := fd.seenMethods()
	if len(methods) != 3 {
		t.Fatalf("seen %d requests, want 3", len(methods))
	}
	for i, m := range methods {
		if m != http.MethodGet {
			t.Errorf("method[%d] = %q, want GET", i, m)
		}
	}
}

func TestClientSocketMissing(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing.sock")
	c := newClient(missing, time.Second)
	t.Cleanup(c.http.CloseIdleConnections)

	err := c.get(context.Background(), "/containers/json", nil)
	if err == nil {
		t.Fatal("expected dial error for missing socket, got nil")
	}

	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		t.Fatalf("expected *net.OpError in error chain, got %T (%v)", err, err)
	}
}

func TestClientHonoursTimeout(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	defer close(done)

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-done:
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{}`))
	}))

	c := newClient(fd.socket, 100*time.Millisecond)
	t.Cleanup(c.http.CloseIdleConnections)

	start := time.Now()
	err := c.get(context.Background(), "/containers/json", nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("timeout took %v, want <= 500ms", elapsed)
	}
}

func TestClientRejectsOversizedResponse(t *testing.T) {
	t.Parallel()

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 1<<20) // 1 MiB
		for i := range chunk {
			chunk[i] = 'a'
		}
		for range 11 {
			_, _ = w.Write(chunk)
		}
	}))

	c := newClient(fd.socket, 5*time.Second)
	t.Cleanup(c.http.CloseIdleConnections)

	var out any
	err := c.get(context.Background(), "/huge", &out)
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("expected size limit error, got %v", err)
	}
}
