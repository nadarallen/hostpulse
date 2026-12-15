package gather

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/collector"
	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

type fakeCollector struct {
	name string
	fn   func(ctx context.Context, s *model.Snapshot) error
}

func (f *fakeCollector) Name() string { return f.name }
func (f *fakeCollector) Collect(ctx context.Context, s *model.Snapshot) error {
	return f.fn(ctx, s)
}

func TestSnapshotMergesSections(t *testing.T) {
	t.Parallel()

	c1 := &fakeCollector{
		name: "host",
		fn: func(_ context.Context, s *model.Snapshot) error {
			s.Host = &model.Host{UptimeSeconds: 100}
			return nil
		},
	}
	c2 := &fakeCollector{
		name: "docker",
		fn: func(_ context.Context, s *model.Snapshot) error {
			s.Docker = &model.Docker{Available: true}
			return nil
		},
	}

	g := New([]collector.Collector{c1, c2}, Options{
		CollectorTimeout: time.Second,
		Hostname:         "node-1",
	})

	snap, err := g.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Hostname != "node-1" {
		t.Errorf("Hostname = %q, want node-1", snap.Hostname)
	}
	if snap.Host == nil || snap.Host.UptimeSeconds != 100 {
		t.Errorf("snap.Host = %+v", snap.Host)
	}
	if snap.Docker == nil || !snap.Docker.Available {
		t.Errorf("snap.Docker = %+v", snap.Docker)
	}
	if len(snap.Collectors) != 2 {
		t.Fatalf("len(Collectors) = %d, want 2", len(snap.Collectors))
	}
	if snap.Collectors[0].Name != "host" || !snap.Collectors[0].Success {
		t.Errorf("Collectors[0] = %+v", snap.Collectors[0])
	}
	if snap.Collectors[1].Name != "docker" || !snap.Collectors[1].Success {
		t.Errorf("Collectors[1] = %+v", snap.Collectors[1])
	}
}

func TestSnapshotCollectorErrorIsolated(t *testing.T) {
	t.Parallel()

	c1 := &fakeCollector{
		name: "failing",
		fn: func(_ context.Context, _ *model.Snapshot) error {
			return errors.New("boom")
		},
	}
	c2 := &fakeCollector{
		name: "systemd",
		fn: func(_ context.Context, s *model.Snapshot) error {
			s.Systemd = &model.Systemd{Available: true, FailedUnits: []string{}}
			return nil
		},
	}

	g := New([]collector.Collector{c1, c2}, Options{CollectorTimeout: time.Second})
	snap, err := g.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Collectors[0].Success || snap.Collectors[0].Error != "boom" {
		t.Errorf("Collectors[0] = %+v", snap.Collectors[0])
	}
	if !snap.Collectors[1].Success || snap.Systemd == nil || !snap.Systemd.Available {
		t.Errorf("Collectors[1]=%+v Systemd=%+v", snap.Collectors[1], snap.Systemd)
	}
}

func TestSnapshotReturnsWhenCollectorBlocks(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	defer close(release)

	c := &fakeCollector{
		name: "hung",
		fn: func(_ context.Context, s *model.Snapshot) error {
			<-release
			s.Host = &model.Host{UptimeSeconds: 999}
			return nil
		},
	}

	g := New([]collector.Collector{c}, Options{CollectorTimeout: 100 * time.Millisecond})

	start := time.Now()
	snap, err := g.Snapshot(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("Snapshot took %v, want <= 400ms", elapsed)
	}
	if snap.Host != nil {
		t.Errorf("snap.Host = %+v, want nil for timed-out collector", snap.Host)
	}
	if len(snap.Collectors) != 1 || snap.Collectors[0].Success || !strings.Contains(snap.Collectors[0].Error, "timed out") {
		t.Errorf("Collectors = %+v, want timed out error", snap.Collectors)
	}
}

func TestSnapshotSkipsStillRunningCollector(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	defer close(release)

	var calls atomic.Int32
	c := &fakeCollector{
		name: "hung",
		fn: func(_ context.Context, _ *model.Snapshot) error {
			calls.Add(1)
			<-release
			return nil
		},
	}

	g := New([]collector.Collector{c}, Options{
		TTL:              0,
		CollectorTimeout: 50 * time.Millisecond,
	})

	if _, err := g.Snapshot(context.Background()); err != nil {
		t.Fatalf("first Snapshot failed: %v", err)
	}
	snap2, err := g.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}

	if got := calls.Load(); got != 1 {
		t.Errorf("collector call count = %d, want 1", got)
	}
	if snap2.Collectors[0].Success || !strings.Contains(snap2.Collectors[0].Error, "previous run still in progress") {
		t.Errorf("Collectors[0] = %+v, want previous run still in progress", snap2.Collectors[0])
	}
}

func TestSnapshotHonoursCallerContext(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	defer close(release)

	c := &fakeCollector{
		name: "slow",
		fn: func(ctx context.Context, _ *model.Snapshot) error {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return ctx.Err()
		},
	}

	g := New([]collector.Collector{c}, Options{CollectorTimeout: 5 * time.Second})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	snap, err := g.Snapshot(ctx)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if snap != nil {
		t.Errorf("snap = %+v, want nil", snap)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("Snapshot took %v, want <= 300ms", elapsed)
	}
}

func TestSnapshotCached(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	fakeNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	var calls atomic.Int32
	c := &fakeCollector{
		name: "host",
		fn: func(_ context.Context, s *model.Snapshot) error {
			calls.Add(1)
			s.Host = &model.Host{UptimeSeconds: float64(calls.Load())}
			return nil
		},
	}

	g := New([]collector.Collector{c}, Options{
		TTL:              time.Hour,
		CollectorTimeout: time.Second,
		Now:              fakeNow,
	})

	for range 3 {
		if _, err := g.Snapshot(context.Background()); err != nil {
			t.Fatalf("Snapshot failed: %v", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls within TTL = %d, want 1", got)
	}

	mu.Lock()
	now = now.Add(time.Hour + time.Second)
	mu.Unlock()

	snap, err := g.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot after TTL failed: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls after TTL = %d, want 2", got)
	}
	if snap.Host.UptimeSeconds != 2 {
		t.Errorf("UptimeSeconds = %v, want 2", snap.Host.UptimeSeconds)
	}
}

func TestSnapshotTTLZeroDisablesCache(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	c := &fakeCollector{
		name: "host",
		fn: func(_ context.Context, s *model.Snapshot) error {
			calls.Add(1)
			s.Host = &model.Host{}
			return nil
		},
	}

	g := New([]collector.Collector{c}, Options{
		TTL:              0,
		CollectorTimeout: time.Second,
	})

	for range 3 {
		if _, err := g.Snapshot(context.Background()); err != nil {
			t.Fatalf("Snapshot failed: %v", err)
		}
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("calls with TTL=0 = %d, want 3", got)
	}
}

func TestSnapshotSingleFlight(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	c := &fakeCollector{
		name: "host",
		fn: func(_ context.Context, s *model.Snapshot) error {
			if calls.Add(1) == 1 {
				close(started)
			}
			<-release
			s.Host = &model.Host{UptimeSeconds: 7}
			return nil
		},
	}

	g := New([]collector.Collector{c}, Options{
		TTL:              0,
		CollectorTimeout: 2 * time.Second,
	})

	const callers = 10
	var wg sync.WaitGroup
	errs := make([]error, callers)
	snaps := make([]*model.Snapshot, callers)

	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			snaps[idx], errs[idx] = g.Snapshot(context.Background())
		}(i)
	}

	<-started
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("collector invocations = %d, want 1", got)
	}
	for i := range callers {
		if errs[i] != nil {
			t.Errorf("caller %d err = %v", i, errs[i])
		}
		if snaps[i] == nil || snaps[i].Host == nil || snaps[i].Host.UptimeSeconds != 7 {
			t.Errorf("caller %d snap = %+v", i, snaps[i])
		}
	}
}

func TestSnapshotRecoversPanic(t *testing.T) {
	t.Parallel()

	c := &fakeCollector{
		name: "panicky",
		fn: func(_ context.Context, _ *model.Snapshot) error {
			panic("kaboom")
		},
	}

	g := New([]collector.Collector{c}, Options{CollectorTimeout: time.Second})
	snap, err := g.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Collectors[0].Success || !strings.Contains(snap.Collectors[0].Error, "panic: kaboom") {
		t.Errorf("Collectors[0] = %+v, want panic message", snap.Collectors[0])
	}
}

// Not t.Parallel() because runtime.NumGoroutine observes process-wide goroutines.
func TestSnapshotNoGoroutineLeak(t *testing.T) {
	// Wait briefly for any prior parallel tests' background goroutines to settle.
	runtime.GC()
	baseline := runtime.NumGoroutine()

	release := make(chan struct{})
	c := &fakeCollector{
		name: "blocked",
		fn: func(_ context.Context, _ *model.Snapshot) error {
			<-release
			return nil
		},
	}

	g := New([]collector.Collector{c}, Options{
		TTL:              0,
		CollectorTimeout: 100 * time.Millisecond,
	})

	for range 50 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		_, _ = g.Snapshot(ctx)
		cancel()
	}

	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("goroutine count = %d, want <= %d (baseline %d)", runtime.NumGoroutine(), baseline+2, baseline)
}

func TestSnapshotZeroCollectorsAndFromConfig(t *testing.T) {
	t.Parallel()

	g := New(nil, Options{CollectorTimeout: time.Second})
	snap, err := g.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Collectors == nil || len(snap.Collectors) != 0 {
		t.Errorf("Collectors = %#v, want empty non-nil slice", snap.Collectors)
	}

	cfg := config.Default()
	cfg.Systemd.Enabled = true
	cfg.Probes = []config.Probe{{Name: "p", Type: "tcp", Target: "127.0.0.1:1", Timeout: config.Duration(time.Second)}}
	gCfg := FromConfig(cfg, nil)
	if len(gCfg.slots) != 4 {
		t.Errorf("FromConfig slots = %d, want 4", len(gCfg.slots))
	}
}
