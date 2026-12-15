package config

import (
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultValid(t *testing.T) {
	t.Parallel()

	if err := Default().Validate(); err != nil {
		t.Fatalf("Default().Validate() = %v, want nil", err)
	}
}

func TestDefaultListenIsLoopback(t *testing.T) {
	t.Parallel()

	if got := Default().Listen; got != "127.0.0.1:9877" {
		t.Fatalf("Default().Listen = %q, want %q", got, "127.0.0.1:9877")
	}
}

func TestDefaultsExcludeNetworkFilesystems(t *testing.T) {
	t.Parallel()

	fsTypes := Default().Host.FSTypes
	for _, netFS := range []string{"nfs", "nfs4", "cifs", "smb3"} {
		if slices.Contains(fsTypes, netFS) {
			t.Errorf("default Host.FSTypes unexpectedly contains %q", netFS)
		}
	}
}

func TestParseEmptyUsesDefaults(t *testing.T) {
	t.Parallel()

	got, err := Parse([]byte(""))
	if err != nil {
		t.Fatalf("Parse empty failed: %v", err)
	}
	want := Default()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse(\"\") = %+v, want %+v", got, want)
	}
}

func TestParseExampleConfig(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "configs", "hostpulse.example.yaml")
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) failed: %v", path, err)
	}

	want := Default()
	want.Probes = []Probe{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("example config = %+v, want %+v", got, want)
	}
}

func TestParseRejectsUnknownKey(t *testing.T) {
	t.Parallel()

	_, err := Parse([]byte("listn: 127.0.0.1:9877\n"))
	if err == nil {
		t.Fatal("expected error for unknown key, got nil")
	}
	if !strings.Contains(err.Error(), "listn") {
		t.Errorf("error = %q, want substring %q", err.Error(), "listn")
	}
}

func TestParsePartialOverride(t *testing.T) {
	t.Parallel()

	got, err := Parse([]byte("docker:\n  enabled: false\n"))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	want := Default()
	want.Docker.Enabled = false
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got = %+v, want %+v", got, want)
	}
}

func TestLoadMissingFile(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	_, err := Load(missing)
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error %v does not wrap fs.ErrNotExist", err)
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error = %q, want path %q", err.Error(), missing)
	}
}

func TestParseUTF8BOM(t *testing.T) {
	t.Parallel()

	input := append([]byte{0xEF, 0xBB, 0xBF}, []byte("listen: \":9999\"\n")...)
	got, err := Parse(input)
	if err != nil {
		t.Fatalf("Parse with BOM failed: %v", err)
	}
	if got.Listen != ":9999" {
		t.Errorf("Listen = %q, want %q", got.Listen, ":9999")
	}
}

func TestParseTabsRejected(t *testing.T) {
	t.Parallel()

	_, err := Parse([]byte("log:\n\tlevel: debug\n"))
	if err == nil {
		t.Fatal("expected error for YAML tabs, got nil")
	}
}

func TestParseProbeTimeoutDefault(t *testing.T) {
	t.Parallel()

	cfg, err := Parse([]byte(`
probes:
  - name: web
    type: http
    target: https://example.com/
`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(cfg.Probes) != 1 || cfg.Probes[0].Timeout != Duration(5*time.Second) {
		t.Fatalf("probe timeout = %v, want 5s", cfg.Probes[0].Timeout)
	}

	_, err = Parse([]byte(`
probes:
  - name: web
    type: http
    target: https://example.com/
    timeout: 0s
`))
	if err == nil || !strings.Contains(err.Error(), "probes[0].timeout") {
		t.Fatalf("expected probes[0].timeout error for explicit 0s, got %v", err)
	}
}

func TestLogSlogLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		level string
		want  slog.Level
	}{
		{level: "debug", want: slog.LevelDebug},
		{level: "info", want: slog.LevelInfo},
		{level: "warn", want: slog.LevelWarn},
		{level: "error", want: slog.LevelError},
		{level: "WARN", want: slog.LevelWarn},
		{level: "", want: slog.LevelInfo},
	}

	for _, tc := range tests {
		if got := (Log{Level: tc.level}).SlogLevel(); got != tc.want {
			t.Errorf("SlogLevel(%q) = %v, want %v", tc.level, got, tc.want)
		}
	}
}
