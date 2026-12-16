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

const (
	defaultCPUSampleInterval = 200 * time.Millisecond
	maxStatfsConcurrent      = 16
)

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

	var hostErrors []string

	var load model.Load
	if loadBytes, err := os.ReadFile(filepath.Join(c.cfg.ProcPath, "loadavg")); err != nil {
		hostErrors = append(hostErrors, fmt.Sprintf("loadavg: %v", err))
	} else if parsed, err := parseLoad(loadBytes); err != nil {
		hostErrors = append(hostErrors, fmt.Sprintf("loadavg: %v", err))
	} else {
		load = parsed
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	var uptime float64
	if uptimeBytes, err := os.ReadFile(filepath.Join(c.cfg.ProcPath, "uptime")); err != nil {
		hostErrors = append(hostErrors, fmt.Sprintf("uptime: %v", err))
	} else if parsed, err := parseUptime(uptimeBytes); err != nil {
		hostErrors = append(hostErrors, fmt.Sprintf("uptime: %v", err))
	} else {
		uptime = parsed
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	network := []model.NetInterface{}
	if netBytes, err := os.ReadFile(filepath.Join(c.cfg.ProcPath, "net", "dev")); err != nil {
		hostErrors = append(hostErrors, fmt.Sprintf("net/dev: %v", err))
	} else if parsed, err := parseNetDev(netBytes, c.cfg.ExcludeInterfaces); err != nil {
		hostErrors = append(hostErrors, fmt.Sprintf("net/dev: %v", err))
	} else {
		network = parsed
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	filesystems, fsErr, err := c.collectFilesystems(ctx)
	if err != nil {
		return err
	}
	if fsErr != nil {
		hostErrors = append(hostErrors, fmt.Sprintf("mounts: %v", fsErr))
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
		Errors:        hostErrors,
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

func (c *Collector) collectFilesystems(ctx context.Context) ([]model.Filesystem, error, error) {
	filesystems := []model.Filesystem{}

	mountBytes, err := readMountsFile(c.cfg.ProcPath)
	if err != nil {
		return filesystems, err, nil
	}

	mounts := parseMounts(mountBytes, c.cfg.FSTypes)
	if len(mounts) == 0 {
		return filesystems, nil, nil
	}

	timeout := c.cfg.StatfsTimeout.Std()
	results := make([]*model.Filesystem, len(mounts))
	sem := make(chan struct{}, maxStatfsConcurrent)
	var wg sync.WaitGroup

	for i, m := range mounts {
		wg.Add(1)
		go func(idx int, mnt mount) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			statfsPath := mnt.mountpoint
			if c.cfg.RootfsPath != "" {
				statfsPath = filepath.Join(c.cfg.RootfsPath, mnt.mountpoint)
			}

			if c.stuck.has(statfsPath) {
				results[idx] = &model.Filesystem{
					Device:     mnt.device,
					Mountpoint: mnt.mountpoint,
					FSType:     mnt.fstype,
					Stuck:      true,
					Error:      ErrStuck.Error(),
				}
				return
			}

			st, err := statfsTimeout(ctx, c.statfs, statfsPath, timeout, c.stuck)
			if errors.Is(err, ErrStuck) {
				results[idx] = &model.Filesystem{
					Device:     mnt.device,
					Mountpoint: mnt.mountpoint,
					FSType:     mnt.fstype,
					Stuck:      true,
					Error:      err.Error(),
				}
				return
			}
			if err != nil {
				results[idx] = &model.Filesystem{
					Device:     mnt.device,
					Mountpoint: mnt.mountpoint,
					FSType:     mnt.fstype,
					Error:      err.Error(),
				}
				return
			}

			if st.Size == 0 {
				return
			}

			var used uint64
			if st.Size > st.Free {
				used = st.Size - st.Free
			}
			results[idx] = &model.Filesystem{
				Device:      mnt.device,
				Mountpoint:  mnt.mountpoint,
				FSType:      mnt.fstype,
				SizeBytes:   st.Size,
				FreeBytes:   st.Free,
				AvailBytes:  st.Avail,
				UsedBytes:   used,
				UsedPercent: usedPercent(st),
			}
		}(i, m)
	}

	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	for _, fs := range results {
		if fs != nil {
			filesystems = append(filesystems, *fs)
		}
	}
	return filesystems, nil, nil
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
