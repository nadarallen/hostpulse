package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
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

func TestNoArgsPrintsUsageExit3(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), nil, &stdout, &stderr, deps{})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	if !strings.Contains(stderr.String(), "Usage: hostpulse") {
		t.Errorf("stderr missing usage: %q", stderr.String())
	}
}

func TestHelpExit0(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"help"}, &stdout, &stderr, deps{})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "Usage: hostpulse") {
		t.Errorf("stdout missing usage: %q", stdout.String())
	}
}

func TestUnknownCommandExit3(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"bogus"}, &stdout, &stderr, deps{})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	if !strings.Contains(stderr.String(), "bogus") || !strings.Contains(stderr.String(), "Usage: hostpulse") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestUsageListsEveryFlag(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	usage(&buf)
	out := buf.String()

	for _, cmd := range subcommands() {
		if !strings.Contains(out, cmd.name) {
			t.Errorf("usage missing subcommand %q", cmd.name)
		}
		fs := cmd.flags()
		fs.VisitAll(func(f *flag.Flag) {
			if !strings.Contains(out, "-"+f.Name) {
				t.Errorf("usage missing flag -%s for subcommand %s", f.Name, cmd.name)
			}
		})
	}
}

func TestUsageFlagSetsAreTheParsingFlagSets(t *testing.T) {
	t.Parallel()

	var usageBuf bytes.Buffer
	usage(&usageBuf)
	usageOut := usageBuf.String()

	for _, cmd := range subcommands() {
		fs := cmd.flags()
		fs.VisitAll(func(f *flag.Flag) {
			if !strings.Contains(cmd.argsSummary, "-"+f.Name) {
				t.Errorf("subcommand %s argsSummary %q missing flag -%s", cmd.name, cmd.argsSummary, f.Name)
			}
		})

		if cmd.name == "help" {
			continue
		}

		// Verify the subcommand's actual parsing FlagSet rejects unknown flags.
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), []string{cmd.name, "-definitely-unknown-flag"}, &stdout, &stderr, deps{}); code != 3 {
			t.Errorf("%s with unknown flag exited %d, want 3", cmd.name, code)
		}

		// Inspect the actual flags registered on the parsing FlagSet via -h.
		stdout.Reset()
		stderr.Reset()
		if code := run(context.Background(), []string{cmd.name, "-h"}, &stdout, &stderr, deps{}); code != 0 {
			t.Errorf("%s -h exited %d, want 0 (stderr=%q)", cmd.name, code, stderr.String())
		}

		definedInSubcommands := make(map[string]bool)
		fs.VisitAll(func(f *flag.Flag) {
			definedInSubcommands[f.Name] = true
			if !strings.Contains(stderr.String(), "-"+f.Name) {
				t.Errorf("%s parsing FlagSet (-h output) missing flag -%s", cmd.name, f.Name)
			}
		})

		for line := range strings.SplitSeq(stderr.String(), "\n") {
			trimmed := strings.TrimSpace(line)
			if !strings.HasPrefix(trimmed, "-") {
				continue
			}
			fields := strings.Fields(trimmed)
			if len(fields) == 0 {
				continue
			}
			flagName := strings.TrimPrefix(fields[0], "-")
			if !definedInSubcommands[flagName] {
				t.Errorf("%s parsing FlagSet defines flag -%s missing from subcommands()", cmd.name, flagName)
			}
			if !strings.Contains(usageOut, "-"+flagName) {
				t.Errorf("usage() missing flag -%s from %s parsing FlagSet", flagName, cmd.name)
			}
		}
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"version"}, &stdout, &stderr, deps{})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	info := buildinfo.Get()
	got := stdout.String()
	for _, want := range []string{info.Version, info.Commit, runtime.Version()} {
		if !strings.Contains(got, want) {
			t.Errorf("version output %q missing %q", got, want)
		}
	}
}

func TestValidateRequiresConfig(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"validate"}, &stdout, &stderr, deps{})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	if !strings.Contains(stderr.String(), "-config") {
		t.Errorf("stderr = %q, want mention of -config", stderr.String())
	}
}

func TestValidateGoodAndBadConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	goodPath := filepath.Join(dir, "good.yaml")
	if err := os.WriteFile(goodPath, []byte("listen: \"127.0.0.1:9877\"\n"), 0o600); err != nil {
		t.Fatalf("write good config: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"validate", "-config", goodPath}, &stdout, &stderr, deps{}); code != 0 {
		t.Fatalf("good config exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte("listen: invalid\nlog:\n  level: bogus\n"), 0o600); err != nil {
		t.Fatalf("write bad config: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"validate", "-config", badPath}, &stdout, &stderr, deps{}); code != 3 {
		t.Fatalf("bad config exit code = %d, want 3", code)
	}
	msg := stderr.String()
	if !strings.Contains(msg, "listen") || !strings.Contains(msg, "log.level") {
		t.Errorf("bad config stderr = %q, want both listen and log.level problems", msg)
	}
}

func TestCheckExitCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		memUsed  float64
		wantCode int
	}{
		{name: "OK", memUsed: 40, wantCode: 0},
		{name: "WARN", memUsed: 88, wantCode: 1},
		{name: "CRIT", memUsed: 97, wantCode: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			d := deps{
				newGatherer: func(_ config.Config, _ *slog.Logger) snapshotter {
					return fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
						return &model.Snapshot{
							Host: &model.Host{
								CPU:    model.CPU{Count: 4},
								Memory: model.Memory{UsedPercent: tc.memUsed},
							},
						}, nil
					}}
				},
			}

			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"check"}, &stdout, &stderr, d)
			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d (stdout=%q stderr=%q)", code, tc.wantCode, stdout.String(), stderr.String())
			}
		})
	}
}

func TestCheckJSON(t *testing.T) {
	t.Parallel()

	d := deps{
		newGatherer: func(_ config.Config, _ *slog.Logger) snapshotter {
			return fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
				return &model.Snapshot{
					Host: &model.Host{
						CPU:    model.CPU{Count: 2},
						Memory: model.Memory{UsedPercent: 30},
					},
				}, nil
			}}
		},
	}

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"check", "-json"}, &stdout, &stderr, d)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}

	var parsed map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON %q: %v", stdout.String(), err)
	}
	if parsed["status"] != "OK" {
		t.Errorf("status = %v, want OK", parsed["status"])
	}
}

func TestCheckTimeoutExitsUnknown(t *testing.T) {
	t.Parallel()

	d := deps{
		newGatherer: func(_ config.Config, _ *slog.Logger) snapshotter {
			return fakeSnapshotter{fn: func(ctx context.Context) (*model.Snapshot, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}}
		},
	}

	start := time.Now()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"check", "-timeout", "200ms"}, &stdout, &stderr, d)
	elapsed := time.Since(start)

	if code != 3 {
		t.Fatalf("exit code = %d, want 3 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if elapsed > time.Second {
		t.Fatalf("check took %v, want <= 1s", elapsed)
	}
	if !strings.Contains(stdout.String(), "UNKNOWN: timed out after 200ms") {
		t.Errorf("stdout = %q, want UNKNOWN timeout message", stdout.String())
	}
}

func TestServeStopsOnContextCancel(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	d := deps{
		newGatherer: func(_ config.Config, _ *slog.Logger) snapshotter {
			return fakeSnapshotter{fn: func(_ context.Context) (*model.Snapshot, error) {
				return &model.Snapshot{}, nil
			}}
		},
	}

	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve ephemeral port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	go func() {
		done <- run(ctx, []string{"serve", "-listen", addr}, &stdout, &stderr, d)
	}()

	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	cancel()

	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serve exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}
		if time.Since(start) > 11*time.Second {
			t.Fatalf("serve took too long to stop: %v", time.Since(start))
		}
	case <-time.After(11 * time.Second):
		t.Fatal("serve did not stop within 11s")
	}
}

func TestServeInvalidListenExits3(t *testing.T) {
	t.Parallel()

	for _, addr := range []string{"127.0.0.1:99999", ":abc", ":http", "127.0.0.1:0", "localhost"} {
		t.Run(addr, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()

			var stdout, stderr bytes.Buffer
			code := run(ctx, []string{"serve", "-listen", addr}, &stdout, &stderr, deps{})
			if code != 3 {
				t.Errorf("serve -listen %q exited %d, want 3 (stderr=%q)", addr, code, stderr.String())
			}
		})
	}
}
