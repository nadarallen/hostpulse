package config

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestValidateReportsAllProblems(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.Listen = "not-a-port"
	cfg.Log.Level = "verbose"
	cfg.Docker.Timeout = 0
	cfg.Probes = []Probe{
		{Name: "p", Type: "tcp", Target: "bad", Timeout: Duration(5 * time.Second)},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}

	msg := err.Error()
	for _, wantKey := range []string{"listen", "log.level", "docker.timeout", "probes[0].target"} {
		if !strings.Contains(msg, wantKey) {
			t.Errorf("error message %q missing key path %q", msg, wantKey)
		}
	}
}

func TestValidateListen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		addr    string
		wantErr bool
	}{
		{addr: "127.0.0.1:9877", wantErr: false},
		{addr: ":9877", wantErr: false},
		{addr: "[::1]:9877", wantErr: false},
		{addr: "localhost", wantErr: true},
		{addr: "x:0", wantErr: true},
		{addr: "x:70000", wantErr: true},
		{addr: "x:+80", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.addr, func(t *testing.T) {
			t.Parallel()

			cfg := Default()
			cfg.Listen = tc.addr
			err := cfg.Validate()
			if (err != nil) != tc.wantErr {
				t.Errorf("Listen=%q: err=%v, wantErr=%v", tc.addr, err, tc.wantErr)
			}
		})
	}
}

func TestValidateRejectsUserinfoInTarget(t *testing.T) {
	t.Parallel()

	creds := "u:p"
	cfg := Default()
	cfg.Probes = []Probe{
		{
			Name:    "secret-url",
			Type:    "http",
			Target:  "https://" + creds + "@h/",
			Timeout: Duration(5 * time.Second),
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for URL userinfo, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "probes[0].target") {
		t.Errorf("error = %q, want probes[0].target", msg)
	}
	if strings.Contains(msg, creds) {
		t.Errorf("error = %q must not echo credentials", msg)
	}
}

func TestValidateTCPTarget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		target  string
		wantErr bool
	}{
		{target: "db:5432", wantErr: false},
		{target: "[::1]:22", wantErr: false},
		{target: "localhost:abc", wantErr: true},
		{target: "h:0", wantErr: true},
		{target: "h:65536", wantErr: true},
		{target: ":22", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.target, func(t *testing.T) {
			t.Parallel()

			cfg := Default()
			cfg.Probes = []Probe{
				{Name: "tcp", Type: "tcp", Target: tc.target, Timeout: Duration(5 * time.Second)},
			}
			err := cfg.Validate()
			if (err != nil) != tc.wantErr {
				t.Errorf("TCP target=%q: err=%v, wantErr=%v", tc.target, err, tc.wantErr)
			}
		})
	}
}

func TestValidateProbeNames(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.Probes = []Probe{
		{Name: "", Type: "tcp", Target: "db:5432", Timeout: Duration(5 * time.Second)},
		{Name: "good_name-1.0", Type: "tcp", Target: "db:5432", Timeout: Duration(5 * time.Second)},
		{Name: "good_name-1.0", Type: "tcp", Target: "db:5433", Timeout: Duration(5 * time.Second)},
		{Name: "bad name", Type: "tcp", Target: "db:5434", Timeout: Duration(5 * time.Second)},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for invalid probe names, got nil")
	}
	msg := err.Error()
	for _, key := range []string{"probes[0].name", "probes[2].name", "probes[3].name"} {
		if !strings.Contains(msg, key) {
			t.Errorf("error %q missing %q", msg, key)
		}
	}
	if strings.Contains(msg, "probes[1].name") {
		t.Errorf("error %q unexpectedly flagged valid probes[1].name", msg)
	}
}

func TestValidateAuthExclusive(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.Probes = []Probe{
		{
			Name:           "api",
			Type:           "http",
			Target:         "https://example.com/",
			Timeout:        Duration(5 * time.Second),
			BasicAuth:      &BasicAuth{Username: "u", PasswordEnv: "API_PASS"},
			BearerTokenEnv: "API_TOKEN",
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error when both basic_auth and bearer_token_env are set, got nil")
	}
	if !strings.Contains(err.Error(), "basic_auth and bearer_token_env") {
		t.Errorf("error = %q, want exclusivity message", err.Error())
	}
}

func TestValidateThresholdOrder(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.Thresholds.MemoryUsedPercent = Threshold{Warn: 95, Crit: 85}
	cfg.Thresholds.TLSExpiryDays = Threshold{Warn: 7, Crit: 14}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for inverted thresholds, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "thresholds.memory_used_percent") {
		t.Errorf("error %q missing thresholds.memory_used_percent", msg)
	}
	if !strings.Contains(msg, "thresholds.tls_expiry_days") {
		t.Errorf("error %q missing thresholds.tls_expiry_days", msg)
	}
}

func TestValidateDurationsAndLogAndHost(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.CacheTTL = Duration(-time.Second)
	cfg.CollectorTimeout = Duration(2 * time.Second)
	cfg.Host.StatfsTimeout = Duration(2 * time.Second)
	cfg.Systemd.Timeout = 0
	cfg.Log.Format = "xml"
	cfg.Host.ExcludeInterfaces = []string{"["}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	msg := err.Error()
	for _, key := range []string{
		"cache_ttl",
		"host.statfs_timeout",
		"systemd.timeout",
		"log.format",
		"host.exclude_interfaces[0]",
	} {
		if !strings.Contains(msg, key) {
			t.Errorf("error %q missing %q", msg, key)
		}
	}
}

func TestValidateHTTPAndTCPExtraRules(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.Probes = []Probe{
		{
			Name:           "bad-http",
			Type:           "http",
			Target:         "ftp://example.com/",
			Timeout:        Duration(5 * time.Second),
			ExpectedStatus: []int{99, 600},
			BasicAuth:      &BasicAuth{Username: "u", PasswordEnv: "1BAD"},
		},
		{
			Name:               "bad-tcp",
			Type:               "tcp",
			Target:             "db:5432",
			Timeout:            Duration(5 * time.Second),
			ExpectedStatus:     []int{200},
			InsecureSkipVerify: true,
			BasicAuth:          &BasicAuth{Username: "u", PasswordEnv: "PASS"},
			BearerTokenEnv:     "TOKEN",
		},
		{
			Name:    "bad-type",
			Type:    "icmp",
			Target:  "127.0.0.1",
			Timeout: Duration(5 * time.Second),
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation errors, got nil")
	}
	msg := err.Error()
	for _, key := range []string{
		"probes[0].target",
		"probes[0].expected_status[0]",
		"probes[0].expected_status[1]",
		"probes[0].basic_auth.password_env",
		"probes[1].expected_status",
		"probes[1].insecure_skip_verify",
		"probes[1].basic_auth",
		"probes[1].bearer_token_env",
		"probes[2].type",
	} {
		if !strings.Contains(msg, key) {
			t.Errorf("error %q missing %q", msg, key)
		}
	}
}

func TestValidateThresholdsZeroAndNonFinite(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.Thresholds.MemoryUsedPercent = Threshold{Warn: 0, Crit: 95}
	cfg.Thresholds.DiskUsedPercent = Threshold{Warn: 80, Crit: 0}
	cfg.Thresholds.LoadPerCPU = Threshold{Warn: 2, Crit: 2}
	cfg.Thresholds.TLSExpiryDays = Threshold{Warn: 7, Crit: 7}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("unexpected error for disabled/equal thresholds: %v", err)
	}

	cfg.Thresholds.MemoryUsedPercent = Threshold{Warn: -1, Crit: math.NaN()}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for negative and NaN thresholds")
	}
	msg := err.Error()
	if !strings.Contains(msg, "thresholds.memory_used_percent.warn") || !strings.Contains(msg, "thresholds.memory_used_percent.crit") {
		t.Errorf("error %q missing threshold field paths", msg)
	}
}

func TestValidateProbeTimeoutBelowCollectorTimeout(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.CollectorTimeout = Duration(5 * time.Second)
	cfg.Docker.Timeout = Duration(5 * time.Second)
	cfg.Systemd.Timeout = Duration(6 * time.Second)
	cfg.Probes = []Probe{
		{
			Name:    "eq",
			Type:    "tcp",
			Target:  "127.0.0.1:80",
			Timeout: Duration(5 * time.Second),
		},
		{
			Name:    "gt",
			Type:    "tcp",
			Target:  "127.0.0.1:81",
			Timeout: Duration(10 * time.Second),
		},
		{
			Name:    "ok",
			Type:    "tcp",
			Target:  "127.0.0.1:82",
			Timeout: Duration(4 * time.Second),
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error when sub-timeouts >= collector_timeout, got nil")
	}
	msg := err.Error()
	for _, wantKey := range []string{"docker.timeout", "systemd.timeout", "probes[0].timeout", "probes[1].timeout"} {
		if !strings.Contains(msg, wantKey) {
			t.Errorf("error %q missing %q", msg, wantKey)
		}
	}
	if strings.Contains(msg, "probes[2].timeout") {
		t.Errorf("error %q unexpectedly flagged valid probes[2].timeout", msg)
	}
}
