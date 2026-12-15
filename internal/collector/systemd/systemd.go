// Package systemd collects failed systemd unit names by invoking systemctl.
package systemd

import (
	"context"
	"os/exec"
	"strings"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

// Collector gathers failed systemd units using systemctl.
type Collector struct {
	cfg    config.Systemd
	runner func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// New constructs a systemd Collector from cfg.
func New(cfg config.Systemd) *Collector {
	return &Collector{
		cfg:    cfg,
		runner: defaultRunner,
	}
}

func defaultRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	// #nosec G204 -- systemctl path comes from configuration and arguments are fixed.
	return exec.CommandContext(ctx, name, args...).Output()
}

// Name returns "systemd".
func (c *Collector) Name() string {
	return "systemd"
}

// Collect queries failed systemd units and populates s.Systemd.
// When systemctl is missing or exits non-zero, Available is set to false and nil is returned.
func (c *Collector) Collect(ctx context.Context, s *model.Snapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	bin := c.cfg.SystemctlPath
	if bin == "" {
		bin = "systemctl"
	}

	runCtx := ctx
	if timeout := c.cfg.Timeout.Std(); timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	out, err := c.runner(runCtx, bin, "list-units", "--state=failed", "--plain", "--no-legend", "--no-pager")
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		s.Systemd = &model.Systemd{
			Available:   false,
			FailedUnits: []string{},
			Error:       err.Error(),
		}
		return nil
	}

	s.Systemd = &model.Systemd{
		Available:   true,
		FailedUnits: parseFailed(out),
	}
	return nil
}

func parseFailed(out []byte) []string {
	units := []string{}
	for line := range strings.SplitSeq(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "●"))
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		units = append(units, fields[0])
	}
	return units
}
