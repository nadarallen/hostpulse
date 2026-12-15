package buildinfo

import (
	"runtime"
	"testing"
)

func TestGetDefaults(t *testing.T) {
	t.Parallel()

	got := Get()
	if got.Version != "dev" {
		t.Errorf("Version = %q, want %q", got.Version, "dev")
	}
	if got.Commit != "none" {
		t.Errorf("Commit = %q, want %q", got.Commit, "none")
	}
	wantGo := runtime.Version()
	if got.GoVersion != wantGo {
		t.Errorf("GoVersion = %q, want %q", got.GoVersion, wantGo)
	}
}

func TestInfoString(t *testing.T) {
	t.Parallel()

	info := Info{
		Version:   "1.2.3",
		Commit:    "abc",
		GoVersion: "go1.27.0",
	}
	want := "hostpulse 1.2.3 (commit abc, go1.27.0)"
	if got := info.String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
