// Package collector defines the interface implemented by all metric collectors.
package collector

import (
	"context"

	"github.com/nadarallen/hostpulse/internal/model"
)

// Collector fills exactly one section of the Snapshot it is given.
// s is private to this call; implementations must not retain it.
// Implementations must return promptly when ctx is done.
// A returned error marks the collector failed; it never aborts other collectors.
type Collector interface {
	Name() string
	Collect(ctx context.Context, s *model.Snapshot) error
}
