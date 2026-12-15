// Package gather orchestrates collectors concurrently with per-collector timeouts,
// single-flight deduplication, and TTL caching.
package gather

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nadarallen/hostpulse/internal/collector"
	"github.com/nadarallen/hostpulse/internal/collector/docker"
	"github.com/nadarallen/hostpulse/internal/collector/host"
	"github.com/nadarallen/hostpulse/internal/collector/probe"
	"github.com/nadarallen/hostpulse/internal/collector/systemd"
	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

const defaultCollectorTimeout = 15 * time.Second

// Options configures a Gatherer instance.
type Options struct {
	TTL              time.Duration // 0 disables caching.
	CollectorTimeout time.Duration // Per-collector timeout, > 0.
	Log              *slog.Logger
	Now              func() time.Time
	Hostname         string
}

type slot struct {
	c       collector.Collector
	running atomic.Bool
}

type call struct {
	done chan struct{}
	snap *model.Snapshot
	err  error
}

type collectorOutcome struct {
	scratch *model.Snapshot
	status  model.CollectorStatus
}

// Gatherer runs collectors concurrently and caches the resulting Snapshot.
type Gatherer struct {
	slots            []*slot
	ttl              time.Duration
	collectorTimeout time.Duration
	log              *slog.Logger
	now              func() time.Time
	hostname         string

	mu       sync.Mutex
	cached   *model.Snapshot
	cachedAt time.Time
	inflight *call
}

// New constructs a Gatherer managing the given collectors with Options o.
func New(cs []collector.Collector, o Options) *Gatherer {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.CollectorTimeout <= 0 {
		o.CollectorTimeout = defaultCollectorTimeout
	}
	if o.Hostname == "" {
		if h, err := os.Hostname(); err == nil {
			o.Hostname = h
		}
	}

	slots := make([]*slot, 0, len(cs))
	for _, c := range cs {
		if c == nil {
			continue
		}
		slots = append(slots, &slot{c: c})
	}

	return &Gatherer{
		slots:            slots,
		ttl:              o.TTL,
		collectorTimeout: o.CollectorTimeout,
		log:              o.Log,
		now:              o.Now,
		hostname:         o.Hostname,
	}
}

// FromConfig builds a Gatherer with all collectors enabled in cfg.
func FromConfig(cfg config.Config, log *slog.Logger) *Gatherer {
	var cs []collector.Collector
	if cfg.Host.Enabled {
		cs = append(cs, host.New(cfg.Host))
	}
	if cfg.Docker.Enabled {
		cs = append(cs, docker.New(cfg.Docker))
	}
	if cfg.Systemd.Enabled {
		cs = append(cs, systemd.New(cfg.Systemd))
	}
	if len(cfg.Probes) > 0 {
		cs = append(cs, probe.New(cfg.Probes))
	}

	return New(cs, Options{
		TTL:              cfg.CacheTTL.Std(),
		CollectorTimeout: cfg.CollectorTimeout.Std(),
		Log:              log,
	})
}

// Snapshot returns a cached or freshly gathered read-only Snapshot.
// If ctx finishes before an in-flight gather completes, Snapshot returns (nil, ctx.Err())
// immediately while the gather finishes in the background bounded by CollectorTimeout.
func (g *Gatherer) Snapshot(ctx context.Context) (*model.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	g.mu.Lock()
	if g.ttl > 0 && g.cached != nil && g.now().Sub(g.cachedAt) < g.ttl {
		snap := g.cached
		g.mu.Unlock()
		return snap, nil
	}

	c := g.inflight
	if c == nil {
		c = &call{done: make(chan struct{})}
		g.inflight = c
		g.mu.Unlock()
		// #nosec G118 -- gather intentionally outlives an individual caller ctx (bounded by CollectorTimeout) to complete single-flight and cache population.
		go g.runGather(c)
	} else {
		g.mu.Unlock()
	}

	select {
	case <-c.done:
		return c.snap, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *Gatherer) runGather(c *call) {
	snap := g.collectAll(context.Background())
	c.snap = snap
	c.err = nil

	g.mu.Lock()
	if g.ttl > 0 {
		g.cached = snap
		g.cachedAt = g.now()
	}
	g.inflight = nil
	g.mu.Unlock()

	close(c.done)
}

func (g *Gatherer) collectAll(ctx context.Context) *model.Snapshot {
	snap := &model.Snapshot{
		Timestamp:  g.now().UTC(),
		Hostname:   g.hostname,
		Collectors: make([]model.CollectorStatus, len(g.slots)),
	}
	if len(g.slots) == 0 {
		return snap
	}

	outcomes := make([]collectorOutcome, len(g.slots))
	var wg sync.WaitGroup

	for i, s := range g.slots {
		wg.Add(1)
		go func(idx int, sl *slot) {
			defer wg.Done()
			outcomes[idx] = g.runSlot(ctx, sl)
		}(i, s)
	}

	wg.Wait()

	for i, out := range outcomes {
		snap.Collectors[i] = out.status
		if out.scratch != nil {
			model.MergeSections(snap, out.scratch)
		}
	}
	return snap
}

func (g *Gatherer) runSlot(ctx context.Context, s *slot) collectorOutcome {
	name := s.c.Name()
	if !s.running.CompareAndSwap(false, true) {
		g.log.Warn("collector skipped; previous run still in progress", "collector", name)
		return collectorOutcome{
			status: model.CollectorStatus{
				Name:    name,
				Success: false,
				Error:   "previous run still in progress",
			},
		}
	}

	cctx, cancel := context.WithTimeout(ctx, g.collectorTimeout)
	defer cancel()

	scratch := &model.Snapshot{}
	start := g.now()
	ch := make(chan error, 1)

	go func() {
		var err error
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic: %v", r)
			}
			s.running.Store(false)
			ch <- err
		}()
		err = s.c.Collect(cctx, scratch)
	}()

	select {
	case err := <-ch:
		dur := g.now().Sub(start).Seconds()
		if err != nil {
			errMsg := err.Error()
			if errors.Is(err, context.DeadlineExceeded) && cctx.Err() != nil {
				errMsg = fmt.Sprintf("timed out after %s", g.collectorTimeout)
			}
			g.log.Warn("collector failed", "collector", name, "error", errMsg)
			return collectorOutcome{
				status: model.CollectorStatus{
					Name:            name,
					Success:         false,
					DurationSeconds: dur,
					Error:           errMsg,
				},
			}
		}
		return collectorOutcome{
			scratch: scratch,
			status: model.CollectorStatus{
				Name:            name,
				Success:         true,
				DurationSeconds: dur,
			},
		}
	case <-cctx.Done():
		dur := g.now().Sub(start).Seconds()
		errMsg := fmt.Sprintf("timed out after %s", g.collectorTimeout)
		g.log.Warn("collector timed out", "collector", name, "timeout", g.collectorTimeout)
		return collectorOutcome{
			status: model.CollectorStatus{
				Name:            name,
				Success:         false,
				DurationSeconds: dur,
				Error:           errMsg,
			},
		}
	}
}
