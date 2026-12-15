package systemd

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

func TestParseFailed(t *testing.T) {
	t.Parallel()

	raw := `
● foo.service loaded failed failed Foo Service

  bar.service loaded failed failed Bar Service
`
	got := parseFailed([]byte(raw))
	want := []string{"foo.service", "bar.service"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseFailed = %v, want %v", got, want)
	}
}

func TestParseFailedEmpty(t *testing.T) {
	t.Parallel()

	got := parseFailed([]byte("  \n\n"))
	if got == nil {
		t.Fatal("parseFailed returned nil, want non-nil empty slice")
	}
	if len(got) != 0 {
		t.Fatalf("parseFailed = %v, want empty", got)
	}

	data, err := json.Marshal(model.Systemd{Available: true, FailedUnits: got})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if !strings.Contains(string(data), `"failed_units":[]`) {
		t.Errorf("JSON = %s, want \"failed_units\":[]", string(data))
	}
}

func TestCollectRunnerError(t *testing.T) {
	t.Parallel()

	c := New(config.Systemd{
		Enabled:       true,
		SystemctlPath: "systemctl",
		Timeout:       config.Duration(time.Second),
	})
	if c.Name() != "systemd" {
		t.Errorf("Name() = %q, want systemd", c.Name())
	}

	c.runner = func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return nil, errors.New("exit status 1")
	}

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect returned %v, want nil", err)
	}
	if snap.Systemd == nil {
		t.Fatal("snap.Systemd is nil")
	}
	if snap.Systemd.Available {
		t.Error("Available = true, want false")
	}
	if snap.Systemd.Error == "" {
		t.Error("Error is empty, want error message")
	}
}

func TestCollectTimeout(t *testing.T) {
	t.Parallel()

	const timeout = 50 * time.Millisecond
	c := New(config.Systemd{
		Enabled:       true,
		SystemctlPath: "systemctl",
		Timeout:       config.Duration(timeout),
	})
	c.runner = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	start := time.Now()
	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect returned %v, want nil", err)
	}
	elapsed := time.Since(start)
	if elapsed > timeout+200*time.Millisecond {
		t.Fatalf("Collect took %v, want <= %v", elapsed, timeout+200*time.Millisecond)
	}
	if snap.Systemd == nil || snap.Systemd.Available {
		t.Fatalf("snap.Systemd = %+v, want Available=false", snap.Systemd)
	}
}

func TestCollectSuccessAndArgs(t *testing.T) {
	t.Parallel()

	c := New(config.Systemd{
		Enabled:       true,
		SystemctlPath: "/usr/bin/systemctl",
		Timeout:       config.Duration(time.Second),
	})

	var gotBin string
	var gotArgs []string
	c.runner = func(_ context.Context, name string, args ...string) ([]byte, error) {
		gotBin = name
		gotArgs = args
		return []byte("● nginx.service loaded failed failed A high performance web server\n"), nil
	}

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if gotBin != "/usr/bin/systemctl" {
		t.Errorf("bin = %q, want /usr/bin/systemctl", gotBin)
	}
	wantArgs := []string{"list-units", "--state=failed", "--plain", "--no-legend", "--no-pager"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("args = %v, want %v", gotArgs, wantArgs)
	}
	if snap.Systemd == nil || !snap.Systemd.Available || !reflect.DeepEqual(snap.Systemd.FailedUnits, []string{"nginx.service"}) {
		t.Errorf("snap.Systemd = %+v", snap.Systemd)
	}
}
