package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

	var mu sync.Mutex
	var seenPaths []string
	c := New(cfg)
	c.sampleDelay = 0
	c.statfs = func(path string) (FSStats, error) {
		mu.Lock()
		seenPaths = append(seenPaths, path)
		mu.Unlock()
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
	if len(seenPaths) != 3 || !slices.Contains(seenPaths, "/host/root") || !slices.Contains(seenPaths, "/host/root/mnt/my disk") || !slices.Contains(seenPaths, "/host/root/mnt/data") {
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

func setupTempProc(t *testing.T, procMounts, pid1Mounts string) string {
	t.Helper()
	dir := t.TempDir()
	statData := readFixture(t, filepath.Join("proc", "stat"))
	if err := os.WriteFile(filepath.Join(dir, "stat"), statData, 0o600); err != nil {
		t.Fatalf("write stat: %v", err)
	}
	memData := readFixture(t, filepath.Join("proc", "meminfo"))
	if err := os.WriteFile(filepath.Join(dir, "meminfo"), memData, 0o600); err != nil {
		t.Fatalf("write meminfo: %v", err)
	}
	if procMounts != "" {
		if err := os.WriteFile(filepath.Join(dir, "mounts"), []byte(procMounts), 0o600); err != nil {
			t.Fatalf("write mounts: %v", err)
		}
	}
	if pid1Mounts != "" {
		if err := os.MkdirAll(filepath.Join(dir, "1"), 0o750); err != nil {
			t.Fatalf("mkdir 1: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "1", "mounts"), []byte(pid1Mounts), 0o600); err != nil {
			t.Fatalf("write 1/mounts: %v", err)
		}
	}
	return dir
}

func TestCollectReadsPID1Mounts(t *testing.T) {
	t.Parallel()

	procDir := setupTempProc(
		t,
		"/dev/sda1 /container-only ext4 rw,relatime 0 0\n",
		"/dev/nvme0n1p1 / ext4 rw,relatime 0 0\n/dev/nvme0n1p2 /var ext4 rw,relatime 0 0\n",
	)

	cfg := testHostConfig(t)
	cfg.ProcPath = procDir
	c := New(cfg)
	c.sampleDelay = 0
	c.statfs = func(string) (FSStats, error) {
		return FSStats{Size: 1000, Free: 500, Avail: 400}, nil
	}

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if len(snap.Host.Filesystems) != 2 {
		t.Fatalf("len(Filesystems) = %d, want 2 (%+v)", len(snap.Host.Filesystems), snap.Host.Filesystems)
	}
	if snap.Host.Filesystems[0].Mountpoint != "/" || snap.Host.Filesystems[1].Mountpoint != "/var" {
		t.Errorf("unexpected filesystems from 1/mounts: %+v", snap.Host.Filesystems)
	}
}

func TestCollectUsesPID1MountsWhenPresent(t *testing.T) {
	t.Parallel()

	// proc/mounts lists "/host" (container view); proc/1/mounts lists "/" (host view).
	// With RootfsPath "/host", statfs must be called with "/host" (not "/host/host").
	procDir := setupTempProc(
		t,
		"/dev/nvme0n1p2 /host ext4 rw,relatime 0 0\n",
		"/dev/nvme0n1p2 / ext4 rw,relatime 0 0\n/dev/nvme0n1p3 /home ext4 rw,relatime 0 0\n",
	)

	cfg := testHostConfig(t)
	cfg.ProcPath = procDir
	cfg.RootfsPath = "/host"

	var mu sync.Mutex
	var seenPaths []string
	c := New(cfg)
	c.sampleDelay = 0
	c.statfs = func(path string) (FSStats, error) {
		mu.Lock()
		seenPaths = append(seenPaths, path)
		mu.Unlock()
		return FSStats{Size: 1000, Free: 500, Avail: 400}, nil
	}

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	slices.Sort(seenPaths)
	if len(seenPaths) != 2 || seenPaths[0] != "/host" || seenPaths[1] != "/host/home" {
		t.Fatalf("statfs paths = %v, want [/host /host/home]", seenPaths)
	}
	if len(snap.Host.Filesystems) != 2 || snap.Host.Filesystems[0].Mountpoint != "/" || snap.Host.Filesystems[1].Mountpoint != "/home" {
		t.Errorf("filesystems = %+v, want / and /home", snap.Host.Filesystems)
	}
}

func TestCollectFallsBackToProcMountsWhenPID1Unreadable(t *testing.T) {
	t.Parallel()

	procDir := setupTempProc(
		t,
		"/dev/sda1 / ext4 rw,relatime 0 0\n",
		"",
	)
	// Make <proc>/1/mounts a directory so reading it fails regardless of UID.
	if err := os.MkdirAll(filepath.Join(procDir, "1", "mounts"), 0o750); err != nil {
		t.Fatalf("mkdir 1/mounts: %v", err)
	}

	cfg := testHostConfig(t)
	cfg.ProcPath = procDir
	c := New(cfg)
	c.sampleDelay = 0
	c.statfs = func(string) (FSStats, error) {
		return FSStats{Size: 1000, Free: 500, Avail: 400}, nil
	}

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if len(snap.Host.Filesystems) != 1 || snap.Host.Filesystems[0].Mountpoint != "/" {
		t.Errorf("filesystems = %+v, want fallback to mounts [/]", snap.Host.Filesystems)
	}
}

func TestFilesystemsManyHungMountsDoNotExceedCollectorTimeout(t *testing.T) {
	t.Parallel()

	var mountsBuilder strings.Builder
	for i := range 12 {
		fmt.Fprintf(&mountsBuilder, "nfs:/exp%d /mnt/hung%d ext4 rw 0 0\n", i, i)
	}
	procDir := setupTempProc(t, mountsBuilder.String(), "")

	release := make(chan struct{})
	defer close(release)

	cfg := testHostConfig(t)
	cfg.ProcPath = procDir
	cfg.StatfsTimeout = config.Duration(100 * time.Millisecond)

	c := New(cfg)
	c.sampleDelay = 0
	c.statfs = func(string) (FSStats, error) {
		<-release
		return FSStats{}, nil
	}

	// Sequential statfs over 12 hung mounts at 100ms each would take > 1.2s;
	// bounded concurrent statfs keeps total time well under 500ms.
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	start := time.Now()
	var snap model.Snapshot
	if err := c.Collect(ctx, &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("Collect took %v, want < 500ms", elapsed)
	}
	if len(snap.Host.Filesystems) != 12 {
		t.Fatalf("len(Filesystems) = %d, want 12", len(snap.Host.Filesystems))
	}
	for i, fs := range snap.Host.Filesystems {
		if !fs.Stuck {
			t.Errorf("Filesystems[%d] (%s) Stuck=false, want true", i, fs.Mountpoint)
		}
	}
}

func TestCollectRecordsOptionalProcErrors(t *testing.T) {
	t.Parallel()

	procDir := setupTempProc(t, "", "")
	// Write malformed loadavg and leave uptime, net/dev, and mounts absent.
	if err := os.WriteFile(filepath.Join(procDir, "loadavg"), []byte("bad\n"), 0o600); err != nil {
		t.Fatalf("write loadavg: %v", err)
	}

	cfg := testHostConfig(t)
	cfg.ProcPath = procDir
	c := New(cfg)
	c.sampleDelay = 0

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	joined := strings.Join(snap.Host.Errors, "\n")
	for _, want := range []string{"loadavg", "uptime", "net/dev", "mounts"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Host.Errors = %v, want mention of %q", snap.Host.Errors, want)
		}
	}
}
