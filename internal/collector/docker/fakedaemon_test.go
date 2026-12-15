package docker

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
)

type fakeDaemon struct {
	socket  string
	server  *httptest.Server
	mu      sync.Mutex
	methods []string
}

func newFakeDaemon(t *testing.T, handler http.Handler) *fakeDaemon {
	t.Helper()

	sock := filepath.Join(t.TempDir(), "docker.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", sock)
	if err != nil {
		t.Fatalf("listen unix %s: %v", sock, err)
	}

	fd := &fakeDaemon{socket: sock}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fd.mu.Lock()
		fd.methods = append(fd.methods, r.Method)
		fd.mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()

	fd.server = srv
	t.Cleanup(srv.Close)
	return fd
}

func (fd *fakeDaemon) seenMethods() []string {
	fd.mu.Lock()
	defer fd.mu.Unlock()
	out := make([]string, len(fd.methods))
	copy(out, fd.methods)
	return out
}
