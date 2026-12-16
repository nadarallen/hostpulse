package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/buildinfo"
	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

func TestHTTPProbeSuccess(t *testing.T) {
	t.Parallel()

	var gotUA string
	var gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	res := Run(context.Background(), config.Probe{
		Name:    "ok",
		Type:    "http",
		Target:  srv.URL + "/healthz",
		Timeout: config.Duration(time.Second),
	}, nil)

	if !res.Success || res.StatusCode != http.StatusNoContent {
		t.Fatalf("res = %+v, want Success=true StatusCode=204", res)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	wantUA := "hostpulse/" + buildinfo.Version
	if gotUA != wantUA {
		t.Errorf("User-Agent = %q, want %q", gotUA, wantUA)
	}
}

func TestHTTPProbeUnexpectedStatus(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	res := Run(context.Background(), config.Probe{
		Name:    "unhealthy",
		Type:    "http",
		Target:  srv.URL,
		Timeout: config.Duration(time.Second),
	}, nil)

	if res.Success || res.StatusCode != http.StatusServiceUnavailable || res.Error == "" {
		t.Fatalf("res = %+v, want Success=false StatusCode=503 with Error", res)
	}
}

func TestHTTPProbeExpectedStatusList(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	res := Run(context.Background(), config.Probe{
		Name:           "accepted",
		Type:           "http",
		Target:         srv.URL,
		Timeout:        config.Duration(time.Second),
		ExpectedStatus: []int{http.StatusOK, http.StatusAccepted},
	}, nil)

	if !res.Success || res.StatusCode != http.StatusAccepted {
		t.Fatalf("res = %+v, want Success=true StatusCode=202", res)
	}
}

func TestHTTPProbeTimeout(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	defer close(done)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-done:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	const timeout = 80 * time.Millisecond
	start := time.Now()
	res := Run(context.Background(), config.Probe{
		Name:    "slow",
		Type:    "http",
		Target:  srv.URL,
		Timeout: config.Duration(timeout),
	}, nil)
	elapsed := time.Since(start)

	if res.Success {
		t.Fatalf("res.Success = true, want false on timeout")
	}
	if elapsed > timeout+200*time.Millisecond {
		t.Fatalf("probe took %v, want <= %v", elapsed, timeout+200*time.Millisecond)
	}
}

func TestTCPProbeSuccess(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	res := Run(context.Background(), config.Probe{
		Name:    "db",
		Type:    "tcp",
		Target:  ln.Addr().String(),
		Timeout: config.Duration(time.Second),
	}, nil)

	if !res.Success || res.Target != ln.Addr().String() {
		t.Fatalf("res = %+v, want Success=true", res)
	}
}

func TestTCPProbeRefused(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	res := Run(context.Background(), config.Probe{
		Name:    "closed",
		Type:    "tcp",
		Target:  addr,
		Timeout: config.Duration(time.Second),
	}, nil)

	if res.Success || res.Error == "" {
		t.Fatalf("res = %+v, want Success=false with Error", res)
	}
}

func TestProbeBasicAuthFromEnv(t *testing.T) {
	t.Parallel()

	var gotUser, gotPass string
	var gotOK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	getenv := func(k string) (string, bool) {
		if k == "PROBE_PASS" {
			return "s3cr3t!", true
		}
		return "", false
	}

	res := Run(context.Background(), config.Probe{
		Name:      "auth",
		Type:      "http",
		Target:    srv.URL,
		Timeout:   config.Duration(time.Second),
		BasicAuth: &config.BasicAuth{Username: "alice", PasswordEnv: "PROBE_PASS"},
	}, getenv)

	if !res.Success || !gotOK || gotUser != "alice" || gotPass != "s3cr3t!" {
		t.Fatalf("res=%+v ok=%v user=%q pass=%q", res, gotOK, gotUser, gotPass)
	}
}

func TestProbeBearerTokenFromEnv(t *testing.T) {
	t.Parallel()

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	getenv := func(k string) (string, bool) {
		if k == "API_TOKEN" {
			return "tok-xyz", true
		}
		return "", false
	}

	res := Run(context.Background(), config.Probe{
		Name:           "bearer",
		Type:           "http",
		Target:         srv.URL,
		Timeout:        config.Duration(time.Second),
		BearerTokenEnv: "API_TOKEN",
	}, getenv)

	if !res.Success || gotAuth != "Bearer tok-xyz" {
		t.Fatalf("res=%+v auth=%q", res, gotAuth)
	}
}

func TestProbeMissingEnvFailsWithoutValue(t *testing.T) {
	t.Parallel()

	getenv := func(string) (string, bool) {
		return "", false
	}

	res := Run(context.Background(), config.Probe{
		Name:           "missing",
		Type:           "http",
		Target:         "https://example.com/",
		Timeout:        config.Duration(time.Second),
		BearerTokenEnv: "MISSING_SECRET_VAR",
	}, getenv)

	if res.Success {
		t.Fatal("expected failure when env var is missing")
	}
	want := "environment variable MISSING_SECRET_VAR is not set"
	if res.Error != want {
		t.Errorf("Error = %q, want %q", res.Error, want)
	}
}

func TestProbeResultNeverContainsSecret(t *testing.T) {
	t.Parallel()

	const secret = "super-secret-password-99"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, "denied for password=%s", secret)
	}))
	defer srv.Close()

	getenv := func(k string) (string, bool) {
		if k == "SECRET_PW" {
			return secret, true
		}
		return "", false
	}

	res := Run(context.Background(), config.Probe{
		Name:      "echo401",
		Type:      "http",
		Target:    srv.URL + "/login?token=" + secret,
		Timeout:   config.Duration(time.Second),
		BasicAuth: &config.BasicAuth{Username: "bob", PasswordEnv: "SECRET_PW"},
	}, getenv)

	if res.Success {
		t.Fatal("expected 401 probe to fail")
	}
	if strings.Contains(res.Target, secret) || strings.Contains(res.Error, secret) {
		t.Fatalf("secret leaked in result: Target=%q Error=%q", res.Target, res.Error)
	}
}

func TestProbeTargetIsDisplayTarget(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // closed port so client.Do returns a dial error containing the URL

	res := Run(context.Background(), config.Probe{
		Name:    "redacted",
		Type:    "http",
		Target:  "http://" + addr + "/status?token=x#frag",
		Timeout: config.Duration(time.Second),
	}, nil)

	if res.Success {
		t.Fatal("expected dial failure")
	}
	wantTarget := "http://" + addr + "/status"
	if res.Target != wantTarget {
		t.Errorf("Target = %q, want %q", res.Target, wantTarget)
	}
	if strings.Contains(res.Target, "token") || strings.Contains(res.Error, "token=x") {
		t.Errorf("query leaked: Target=%q Error=%q", res.Target, res.Error)
	}
}

func TestCollectRunsProbesConcurrently(t *testing.T) {
	t.Parallel()

	var active atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		active.Add(1)
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var probes []config.Probe
	for i := range 5 {
		probes = append(probes, config.Probe{
			Name:    fmt.Sprintf("p%d", i),
			Type:    "http",
			Target:  srv.URL,
			Timeout: config.Duration(2 * time.Second),
		})
	}

	c := New(probes)
	if c.Name() != "probes" {
		t.Errorf("Name() = %q, want probes", c.Name())
	}

	start := time.Now()
	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	elapsed := time.Since(start)

	if elapsed >= 600*time.Millisecond {
		t.Fatalf("5 probes took %v, want < 600ms (concurrent)", elapsed)
	}
	if len(snap.Probes) != 5 {
		t.Fatalf("len(snap.Probes) = %d, want 5", len(snap.Probes))
	}
	for i, p := range snap.Probes {
		if !p.Success {
			t.Errorf("probe[%d] failed: %+v", i, p)
		}
	}
}

func TestHTTPProbeRedirectLimit(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	defer srv.Close()

	res := Run(context.Background(), config.Probe{
		Name:    "redirects",
		Type:    "http",
		Target:  srv.URL + "/loop",
		Timeout: config.Duration(time.Second),
	}, nil)

	if res.Success || !strings.Contains(res.Error, "stopped after 5 redirects") {
		t.Fatalf("res = %+v, want redirect limit error", res)
	}
}

func TestCollectReturnsPartialResultsOnCtxDone(t *testing.T) {
	t.Parallel()

	// Closed port -> fails immediately with connection refused.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	// Slow HTTP server that blocks past ctx deadline.
	release := make(chan struct{})
	defer close(release)
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer slowSrv.Close()

	c := New([]config.Probe{
		{
			Name:    "refused",
			Type:    "tcp",
			Target:  closedAddr,
			Timeout: config.Duration(5 * time.Second),
		},
		{
			Name:    "slow",
			Type:    "http",
			Target:  slowSrv.URL,
			Timeout: config.Duration(5 * time.Second),
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	var snap model.Snapshot
	if err := c.Collect(ctx, &snap); err != nil {
		t.Fatalf("Collect returned error %v, want nil with partial results", err)
	}
	if len(snap.Probes) != 2 {
		t.Fatalf("len(snap.Probes) = %d, want 2 (%+v)", len(snap.Probes), snap.Probes)
	}
	if snap.Probes[0].Success || snap.Probes[0].Error == "" || snap.Probes[0].Error == "timed out" {
		t.Errorf("Probes[0] (refused) = %+v, want immediate connection error preserved", snap.Probes[0])
	}
	if snap.Probes[1].Success || snap.Probes[1].Error != "timed out" {
		t.Errorf("Probes[1] (slow) = %+v, want Success=false Error=\"timed out\"", snap.Probes[1])
	}
}

func TestProbeCredentialsNotSentOnHTTPSDowngradeRedirect(t *testing.T) {
	t.Parallel()

	var plainGotAuth atomic.Value
	plainGotAuth.Store("")
	plainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainGotAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer plainSrv.Close()

	now := time.Now().Truncate(time.Second)
	rootCert, rootKey, _ := genCert(t, "Test Root", now.Add(-time.Hour), now.Add(24*time.Hour), true, nil, nil)
	_, leafKey, leafDER := genCert(t, "Leaf", now.Add(-time.Hour), now.Add(24*time.Hour), false, rootCert, rootKey)
	pool := x509.NewCertPool()
	pool.AddCert(rootCert)

	tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plainSrv.URL+"/downgraded", http.StatusFound)
	}))
	tlsSrv.TLS = &tls.Config{
		MinVersion: tls.VersionTLS12,
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{leafDER},
			PrivateKey:  leafKey,
		}},
	}
	tlsSrv.StartTLS()
	defer tlsSrv.Close()

	getenv := func(k string) (string, bool) {
		if k == "API_TOKEN" {
			return "tok123", true
		}
		return "", false
	}

	res := runProbe(context.Background(), config.Probe{
		Name:           "downgrade",
		Type:           "http",
		Target:         tlsSrv.URL,
		Timeout:        config.Duration(2 * time.Second),
		BearerTokenEnv: "API_TOKEN",
	}, getenv, pool)

	if res.Success {
		t.Fatalf("expected HTTPS->HTTP redirect to fail, got res=%+v", res)
	}
	if got := plainGotAuth.Load().(string); got != "" {
		t.Fatalf("plain HTTP target received Authorization header %q", got)
	}
}

func TestProbeCredentialsNotSentOnCrossHostRedirect(t *testing.T) {
	t.Parallel()

	var crossGotAuth atomic.Value
	crossGotAuth.Store("")
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		crossGotAuth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer otherSrv.Close()

	// Replace 127.0.0.1 with localhost so both hostname and port differ from originSrv.
	otherURL := strings.Replace(otherSrv.URL, "127.0.0.1", "localhost", 1)

	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, otherURL+"/stolen", http.StatusFound)
	}))
	defer originSrv.Close()

	getenv := func(k string) (string, bool) {
		if k == "BASIC_PW" {
			return "secret-pw", true
		}
		return "", false
	}

	res := Run(context.Background(), config.Probe{
		Name:      "cross-host",
		Type:      "http",
		Target:    originSrv.URL,
		Timeout:   config.Duration(2 * time.Second),
		BasicAuth: &config.BasicAuth{Username: "alice", PasswordEnv: "BASIC_PW"},
	}, getenv)

	if res.Success {
		t.Fatalf("expected cross-host redirect with credentials to fail, got res=%+v", res)
	}
	if got := crossGotAuth.Load().(string); got != "" {
		t.Fatalf("cross-host target received Authorization header %q", got)
	}
}

func TestProbeRedirectQueryRedacted(t *testing.T) {
	t.Parallel()

	// Closed port for the redirect target so client.Do fails with a *url.Error
	// whose URL is the redirect destination containing a query secret and userinfo.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://u:p@"+deadAddr+"/cb?sig=TOPSECRET#frag", http.StatusFound)
	}))
	defer srv.Close()

	res := Run(context.Background(), config.Probe{
		Name:    "redir-secret",
		Type:    "http",
		Target:  srv.URL + "/start",
		Timeout: config.Duration(time.Second),
	}, nil)

	if res.Success {
		t.Fatalf("expected failure when redirect target is closed, got %+v", res)
	}
	for _, leak := range []string{"TOPSECRET", "sig=", "u:p", "#frag"} {
		if strings.Contains(res.Error, leak) {
			t.Errorf("redirect target secret %q leaked in Error: %q", leak, res.Error)
		}
	}
	if !strings.Contains(res.Error, deadAddr+"/cb") {
		t.Errorf("Error %q should retain redacted redirect target path", res.Error)
	}
}

func TestTLSExpiryAfterRedirectUsesFailedHost(t *testing.T) {
	t.Parallel()

	now := time.Now().Truncate(time.Second)
	rootCert, rootKey, _ := genCert(t, "Test Root", now.Add(-time.Hour), now.Add(365*24*time.Hour), true, nil, nil)
	originExpiry := now.Add(90 * 24 * time.Hour)
	_, originKey, originDER := genCert(t, "Origin Leaf", now.Add(-time.Hour), originExpiry, false, rootCert, rootKey)
	pool := x509.NewCertPool()
	pool.AddCert(rootCert)

	// Target B has an untrusted self-signed cert with a distinct 15-day expiry.
	targetExpiry := now.Add(15 * 24 * time.Hour)
	_, targetKey, targetDER := genCert(t, "Untrusted Target", now.Add(-time.Hour), targetExpiry, false, nil, nil)
	targetSrv := startTLSServer(t, tls.Certificate{
		Certificate: [][]byte{targetDER},
		PrivateKey:  targetKey,
	})

	originSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/dest", http.StatusFound)
	}))
	originSrv.TLS = &tls.Config{
		MinVersion: tls.VersionTLS12,
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{originDER},
			PrivateKey:  originKey,
		}},
	}
	originSrv.StartTLS()
	defer originSrv.Close()

	res := runProbe(context.Background(), config.Probe{
		Name:    "redir-tls",
		Type:    "http",
		Target:  originSrv.URL,
		Timeout: config.Duration(2 * time.Second),
	}, nil, pool)

	if res.Success || res.TLSVerified {
		t.Fatalf("expected failure and TLSVerified=false, got %+v", res)
	}
	if res.TLSNotAfter != targetExpiry.Unix() {
		t.Errorf("TLSNotAfter = %d, want failed redirect target expiry %d (origin was %d)", res.TLSNotAfter, targetExpiry.Unix(), originExpiry.Unix())
	}
}
