package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

const defaultCPUSampleInterval = 200 * time.Millisecond

// Collector gathers host CPU, load, memory, filesystem, network, and thermal metrics.
type Collector struct {
	cfg         config.Host
	statfs      StatfsFunc
	stuck       *stuckSet
	mu          sync.Mutex
	hasPrev     bool
	prev        cpuSample
	now         func() time.Time
	sampleDelay time.Duration
}

// New constructs a host Collector from cfg using the OS statfs implementation.
func New(cfg config.Host) *Collector {
	return &Collector{
		cfg:         cfg,
		statfs:      statfsOS,
		stuck:       &stuckSet{},
		now:         time.Now,
		sampleDelay: defaultCPUSampleInterval,
	}
}

// Name returns "host".
func (c *Collector) Name() string {
	return "host"
}

// Collect reads host metrics under ProcPath/SysPath and populates s.Host.
func (c *Collector) Collect(ctx context.Context, s *model.Snapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	cpuInfo, err := c.collectCPU(ctx)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	memBytes, err := os.ReadFile(filepath.Join(c.cfg.ProcPath, "meminfo"))
	if err != nil {
		return fmt.Errorf("read meminfo: %w", err)
	}
	mem, err := parseMeminfo(memBytes)
	if err != nil {
		return fmt.Errorf("parse meminfo: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	var load model.Load
	if loadBytes, err := os.ReadFile(filepath.Join(c.cfg.ProcPath, "loadavg")); err == nil {
		if parsed, err := parseLoad(loadBytes); err == nil {
			load = parsed
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	var uptime float64
	if uptimeBytes, err := os.ReadFile(filepath.Join(c.cfg.ProcPath, "uptime")); err == nil {
		if parsed, err := parseUptime(uptimeBytes); err == nil {
			uptime = parsed
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	network := []model.NetInterface{}
	if netBytes, err := os.ReadFile(filepath.Join(c.cfg.ProcPath, "net", "dev")); err == nil {
		if parsed, err := parseNetDev(netBytes, c.cfg.ExcludeInterfaces); err == nil {
			network = parsed
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	filesystems, err := c.collectFilesystems(ctx)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	temps := readThermal(c.cfg.SysPath)
	if temps == nil {
		temps = []model.Temperature{}
	}

	s.Host = &model.Host{
		UptimeSeconds: uptime,
		CPU:           cpuInfo,
		Load:          load,
		Memory:        mem,
		Filesystems:   filesystems,
		Network:       network,
		Temperatures:  temps,
	}
	return nil
}

func (c *Collector) collectCPU(ctx context.Context) (model.CPU, error) {
	c.mu.Lock()
	prev := c.prev
	hasPrev := c.hasPrev
	c.mu.Unlock()

	statPath := filepath.Join(c.cfg.ProcPath, "stat")
	statBytes, err := os.ReadFile(statPath)
	if err != nil {
		return model.CPU{}, fmt.Errorf("read stat: %w", err)
	}
	sample, err := parseStat(statBytes)
	if err != nil {
		return model.CPU{}, fmt.Errorf("parse stat: %w", err)
	}

	if !hasPrev {
		if err := sleepContext(ctx, c.sampleDelay); err != nil {
			return model.CPU{}, err
		}
		statBytes2, err := os.ReadFile(statPath)
		if err != nil {
			return model.CPU{}, fmt.Errorf("read stat: %w", err)
		}
		sample2, err := parseStat(statBytes2)
		if err != nil {
			return model.CPU{}, fmt.Errorf("parse stat: %w", err)
		}
		prev = sample
		sample = sample2
	}

	usage := cpuUsagePercent(prev, sample)

	c.mu.Lock()
	c.prev = sample
	c.hasPrev = true
	c.mu.Unlock()

	return model.CPU{
		Count:        sample.count,
		TimesSeconds: sample.times,
		UsagePercent: usage,
	}, nil
}

func (c *Collector) collectFilesystems(ctx context.Context) ([]model.Filesystem, error) {
	filesystems := []model.Filesystem{}

	mountBytes, err := readMountsFile(c.cfg.ProcPath)
	if err != nil {
		return filesystems, nil
	}

	mounts := parseMounts(mountBytes, c.cfg.FSTypes)
	timeout := c.cfg.StatfsTimeout.Std()

	for _, m := range mounts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		statfsPath := m.mountpoint
		if c.cfg.RootfsPath != "" {
			statfsPath = filepath.Join(c.cfg.RootfsPath, m.mountpoint)
		}

		if c.stuck.has(statfsPath) {
			filesystems = append(filesystems, model.Filesystem{
				Device:     m.device,
				Mountpoint: m.mountpoint,
				FSType:     m.fstype,
				Stuck:      true,
				Error:      ErrStuck.Error(),
			})
			continue
		}

		st, err := statfsTimeout(ctx, c.statfs, statfsPath, timeout, c.stuck)
		if errors.Is(err, ErrStuck) {
			filesystems = append(filesystems, model.Filesystem{
				Device:     m.device,
				Mountpoint: m.mountpoint,
				FSType:     m.fstype,
				Stuck:      true,
				Error:      err.Error(),
			})
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			continue
		}
		if err != nil {
			filesystems = append(filesystems, model.Filesystem{
				Device:     m.device,
				Mountpoint: m.mountpoint,
				FSType:     m.fstype,
				Error:      err.Error(),
			})
			continue
		}

		if st.Size == 0 {
			continue
		}

		var used uint64
		if st.Size > st.Free {
			used = st.Size - st.Free
		}
		filesystems = append(filesystems, model.Filesystem{
			Device:      m.device,
			Mountpoint:  m.mountpoint,
			FSType:      m.fstype,
			SizeBytes:   st.Size,
			FreeBytes:   st.Free,
			AvailBytes:  st.Avail,
			UsedBytes:   used,
			UsedPercent: usedPercent(st),
		})
	}

	return filesystems, nil
}

// readMountsFile prefers PID 1's mount namespace (<proc>/1/mounts) so containerized runs
// with a host /proc mount see host mounts instead of the container's own /proc/self/mounts.
func readMountsFile(procPath string) ([]byte, error) {
	if data, err := os.ReadFile(filepath.Join(procPath, "1", "mounts")); err == nil {
		return data, nil
	}
	return os.ReadFile(filepath.Join(procPath, "mounts"))
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
