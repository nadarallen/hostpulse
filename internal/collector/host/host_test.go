package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

func testHostConfig(t *testing.T) config.Host {
	t.Helper()
	return config.Host{
		Enabled:           true,
		ProcPath:          filepath.Join("testdata", "proc"),
		SysPath:           filepath.Join("testdata", "sys"),
		ExcludeInterfaces: []string{"lo", "veth*"},
		FSTypes:           []string{"ext4", "xfs", "btrfs"},
		StatfsTimeout:     config.Duration(100 * time.Millisecond),
	}
}

func TestFilesystemsStatfsHangReturnsWithinTimeout(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	defer close(release)

	c := New(testHostConfig(t))
	c.sampleDelay = 0
	c.statfs = func(path string) (FSStats, error) {
		if path == "/mnt/data" {
			<-release
		}
		return FSStats{Size: 1000, Free: 400, Avail: 300}, nil
	}

	start := time.Now()
	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 600*time.Millisecond {
		t.Fatalf("Collect took %v, want <= 600ms", elapsed)
	}

	var foundStuck bool
	for _, fs := range snap.Host.Filesystems {
		if fs.Mountpoint == "/mnt/data" {
			foundStuck = fs.Stuck
		}
	}
	if !foundStuck {
		t.Fatalf("expected /mnt/data to have Stuck:true, got %+v", snap.Host.Filesystems)
	}
}

func TestFilesystemsSkipsMountStillStuck(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	defer close(release)

	var calls atomic.Int32
	c := New(testHostConfig(t))
	c.sampleDelay = 0
	c.statfs = func(path string) (FSStats, error) {
		if path == "/mnt/data" {
			calls.Add(1)
			<-release
		}
		return FSStats{Size: 1000, Free: 400, Avail: 300}, nil
	}

	var snap1, snap2 model.Snapshot
	if err := c.Collect(context.Background(), &snap1); err != nil {
		t.Fatalf("first Collect failed: %v", err)
	}
	if err := c.Collect(context.Background(), &snap2); err != nil {
		t.Fatalf("second Collect failed: %v", err)
	}

	if got := calls.Load(); got != 1 {
		t.Fatalf("statfs call count for stuck mount = %d, want 1", got)
	}
	for _, fs := range snap2.Host.Filesystems {
		if fs.Mountpoint == "/mnt/data" && !fs.Stuck {
			t.Errorf("second Collect did not mark /mnt/data Stuck:true")
		}
	}
}

func TestFilesystemsRecoverAfterUnstuck(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	var unblocked atomic.Bool

	c := New(testHostConfig(t))
	c.sampleDelay = 0
	c.statfs = func(path string) (FSStats, error) {
		if path == "/mnt/data" && !unblocked.Load() {
			<-release
		}
		return FSStats{Size: 1000, Free: 400, Avail: 300}, nil
	}

	var snap1 model.Snapshot
	if err := c.Collect(context.Background(), &snap1); err != nil {
		t.Fatalf("first Collect failed: %v", err)
	}

	unblocked.Store(true)
	close(release)

	deadline := time.Now().Add(time.Second)
	for c.stuck.has("/mnt/data") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	var snap2 model.Snapshot
	if err := c.Collect(context.Background(), &snap2); err != nil {
		t.Fatalf("recovery Collect failed: %v", err)
	}

	var recovered bool
	for _, fs := range snap2.Host.Filesystems {
		if fs.Mountpoint == "/mnt/data" {
			if fs.Stuck {
				t.Fatalf("/mnt/data still marked Stuck after recovery")
			}
			if fs.SizeBytes != 1000 || fs.FreeBytes != 400 || fs.AvailBytes != 300 {
				t.Fatalf("unexpected sizes after recovery: %+v", fs)
			}
			recovered = true
		}
	}
	if !recovered {
		t.Fatalf("/mnt/data missing from recovered filesystems: %+v", snap2.Host.Filesystems)
	}
}

func TestCollectFixture(t *testing.T) {
	t.Parallel()

	cfg := testHostConfig(t)
	cfg.RootfsPath = "/host/root/"

	var seenPaths []string
	c := New(cfg)
	c.sampleDelay = 0
	c.statfs = func(path string) (FSStats, error) {
		seenPaths = append(seenPaths, path)
		if path == "/host/root/mnt/my disk" {
			return FSStats{Size: 0, Free: 0, Avail: 0}, nil
		}
		if path == "/host/root/mnt/data" {
			return FSStats{}, errors.New("permission denied")
		}
		return FSStats{Size: 100, Free: 30, Avail: 20}, nil
	}

	if c.Name() != "host" {
		t.Errorf("Name() = %q, want %q", c.Name(), "host")
	}

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if snap.Host == nil {
		t.Fatal("snap.Host is nil")
	}

	h := snap.Host
	if h.UptimeSeconds != 123456.78 {
		t.Errorf("UptimeSeconds = %v, want 123456.78", h.UptimeSeconds)
	}
	if h.CPU.Count != 4 || len(h.CPU.TimesSeconds) != 8 {
		t.Errorf("CPU = %+v", h.CPU)
	}
	if h.Load.Load1 != 0.42 {
		t.Errorf("Load = %+v", h.Load)
	}
	if h.Memory.TotalBytes == 0 {
		t.Errorf("Memory = %+v", h.Memory)
	}
	if len(h.Network) != 2 {
		t.Errorf("len(Network) = %d, want 2", len(h.Network))
	}
	if len(h.Temperatures) != 2 {
		t.Errorf("len(Temperatures) = %d, want 2", len(h.Temperatures))
	}

	// Size 0 filesystem (/mnt/my disk) skipped; "/" and errored "/mnt/data" retained.
	if len(h.Filesystems) != 2 {
		t.Fatalf("len(Filesystems) = %d, want 2 (%+v)", len(h.Filesystems), h.Filesystems)
	}
	if h.Filesystems[0].Mountpoint != "/" || h.Filesystems[0].UsedPercent != 77.78 {
		t.Errorf("Filesystems[0] = %+v", h.Filesystems[0])
	}
	if h.Filesystems[1].Mountpoint != "/mnt/data" || h.Filesystems[1].Error == "" {
		t.Errorf("Filesystems[1] = %+v", h.Filesystems[1])
	}
	if len(seenPaths) != 3 || seenPaths[0] != "/host/root" || seenPaths[1] != "/host/root/mnt/my disk" {
		t.Errorf("seenPaths = %v", seenPaths)
	}
}

func TestCollectHonoursCancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := New(testHostConfig(t))
	start := time.Now()
	var snap model.Snapshot
	err := c.Collect(ctx, &snap)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Collect(cancelled) = %v, want context.Canceled", err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("Collect(cancelled) took too long: %v", time.Since(start))
	}
}

func TestCollectRealProc(t *testing.T) {
	t.Parallel()

	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("/proc/stat not available")
	}

	cfg := config.Default().Host
	c := New(cfg)
	c.sampleDelay = 20 * time.Millisecond

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect real /proc failed: %v", err)
	}
	if snap.Host == nil {
		t.Fatal("snap.Host is nil")
	}
	if snap.Host.CPU.Count < 1 {
		t.Errorf("CPU.Count = %d, want >= 1", snap.Host.CPU.Count)
	}
	if snap.Host.Memory.TotalBytes == 0 {
		t.Error("Memory.TotalBytes = 0, want > 0")
	}
}

func TestCollectMissingRequiredProcFails(t *testing.T) {
	t.Parallel()

	cfg := testHostConfig(t)
	cfg.ProcPath = t.TempDir()

	c := New(cfg)
	c.sampleDelay = 0
	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err == nil {
		t.Fatal("expected error when /proc/stat is missing")
	}
}
