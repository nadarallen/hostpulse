package host

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

// ErrStuck is returned when statfs does not return within the configured timeout.
var ErrStuck = errors.New("statfs did not return in time")

// FSStats holds filesystem block capacities in bytes.
type FSStats struct {
	Size  uint64
	Free  uint64
	Avail uint64
}

// StatfsFunc queries filesystem capacity for a path.
type StatfsFunc func(path string) (FSStats, error)

type stuckSet struct {
	mu sync.Mutex
	m  map[string]struct{}
}

func (s *stuckSet) has(path string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.m[path]
	return ok
}

func (s *stuckSet) add(path string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = make(map[string]struct{})
	}
	s.m[path] = struct{}{}
}

func (s *stuckSet) remove(path string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, path)
}

type statfsResult struct {
	stats FSStats
	err   error
}

// statfsTimeout runs fn in a goroutine. If it does not return within timeout or ctx ends,
// the mountpoint is added to stuck and ErrStuck is returned; the goroutine removes it when fn returns.
func statfsTimeout(ctx context.Context, fn StatfsFunc, path string, timeout time.Duration, stuck *stuckSet) (FSStats, error) {
	if stuck.has(path) {
		return FSStats{}, ErrStuck
	}
	if err := ctx.Err(); err != nil {
		return FSStats{}, err
	}

	var mu sync.Mutex
	finished := false
	ch := make(chan statfsResult, 1)

	go func() {
		stats, err := fn(path)
		mu.Lock()
		finished = true
		stuck.remove(path)
		mu.Unlock()
		ch <- statfsResult{stats: stats, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res := <-ch:
		return res.stats, res.err
	case <-timer.C:
	case <-ctx.Done():
	}

	mu.Lock()
	if !finished {
		stuck.add(path)
		mu.Unlock()
		return FSStats{}, ErrStuck
	}
	mu.Unlock()

	res := <-ch
	return res.stats, res.err
}

func usedPercent(st FSStats) float64 {
	var used uint64
	if st.Size > st.Free {
		used = st.Size - st.Free
	}
	denom := used + st.Avail
	if denom == 0 {
		return 0
	}
	return math.Round((float64(used)/float64(denom))*10000) / 100
}
