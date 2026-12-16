package metrics

import (
	"io"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/nadarallen/hostpulse/internal/buildinfo"
	"github.com/nadarallen/hostpulse/internal/model"
)

var knownDockerStates = []string{
	"created",
	"running",
	"paused",
	"restarting",
	"removing",
	"exited",
	"dead",
}

// SnapshotCollector exposes a model.Snapshot as Prometheus constant metrics.
type SnapshotCollector struct {
	S     *model.Snapshot
	Build buildinfo.Info
	Log   *slog.Logger
}

// Describe delegates descriptor discovery to Collect via DescribeByCollect.
func (c SnapshotCollector) Describe(ch chan<- *prometheus.Desc) {
	prometheus.DescribeByCollect(c, ch)
}

// Collect emits metrics from S, sanitizing all label values and skipping any metric
// that fails construction instead of panicking.
func (c SnapshotCollector) Collect(ch chan<- prometheus.Metric) {
	c.emit(ch, mBuildInfo, 1, c.Build.Version, c.Build.Commit, c.Build.GoVersion)

	if c.S == nil {
		c.emit(ch, mSnapshotSuccess, 0)
		return
	}
	c.emit(ch, mSnapshotSuccess, 1)

	for _, cs := range c.S.Collectors {
		c.emit(ch, mCollectorSuccess, boolFloat(cs.Success), cs.Name)
		c.emit(ch, mCollectorDuration, cs.DurationSeconds, cs.Name)
	}

	c.collectHost(ch)
	c.collectDocker(ch)
	c.collectSystemd(ch)
	c.collectProbes(ch)
}

func (c SnapshotCollector) collectHost(ch chan<- prometheus.Metric) {
	h := c.S.Host
	if h == nil {
		return
	}

	modes := make([]string, 0, len(h.CPU.TimesSeconds))
	for mode := range h.CPU.TimesSeconds {
		modes = append(modes, mode)
	}
	sort.Strings(modes)
	for _, mode := range modes {
		c.emit(ch, mCPUSecondsTotal, h.CPU.TimesSeconds[mode], mode)
	}

	c.emit(ch, mCPUs, float64(h.CPU.Count))
	if !hasHostError(h.Errors, "loadavg:") {
		c.emit(ch, mLoad1, h.Load.Load1)
		c.emit(ch, mLoad5, h.Load.Load5)
		c.emit(ch, mLoad15, h.Load.Load15)
	}
	c.emit(ch, mMemoryTotalBytes, float64(h.Memory.TotalBytes))
	c.emit(ch, mMemoryAvailBytes, float64(h.Memory.AvailableBytes))
	c.emit(ch, mSwapTotalBytes, float64(h.Memory.SwapTotalBytes))
	c.emit(ch, mSwapFreeBytes, float64(h.Memory.SwapFreeBytes))
	if !hasHostError(h.Errors, "uptime:") {
		c.emit(ch, mUptimeSeconds, h.UptimeSeconds)
	}

	for _, fs := range h.Filesystems {
		c.emit(ch, mFSStuck, boolFloat(fs.Stuck), fs.Mountpoint)
		if !fs.Stuck && fs.Error == "" {
			c.emit(ch, mFSSizeBytes, float64(fs.SizeBytes), fs.Device, fs.Mountpoint, fs.FSType)
			c.emit(ch, mFSFreeBytes, float64(fs.FreeBytes), fs.Device, fs.Mountpoint, fs.FSType)
			c.emit(ch, mFSAvailBytes, float64(fs.AvailBytes), fs.Device, fs.Mountpoint, fs.FSType)
		}
	}

	for _, n := range h.Network {
		c.emit(ch, mNetRxBytesTotal, float64(n.RxBytes), n.Name)
		c.emit(ch, mNetRxErrorsTotal, float64(n.RxErrors), n.Name)
		c.emit(ch, mNetRxDroppedTotal, float64(n.RxDropped), n.Name)
		c.emit(ch, mNetTxBytesTotal, float64(n.TxBytes), n.Name)
		c.emit(ch, mNetTxErrorsTotal, float64(n.TxErrors), n.Name)
		c.emit(ch, mNetTxDroppedTotal, float64(n.TxDropped), n.Name)
	}

	for _, temp := range h.Temperatures {
		c.emit(ch, mTemperatureCelsius, temp.Celsius, temp.Zone, temp.Type)
	}
}

func (c SnapshotCollector) collectDocker(ch chan<- prometheus.Metric) {
	d := c.S.Docker
	if d == nil {
		return
	}

	c.emit(ch, mDockerUp, boolFloat(d.Available))
	if !d.Available {
		return
	}

	for _, ct := range d.Containers {
		for _, state := range knownDockerStates {
			c.emit(ch, mDockerState, boolFloat(ct.State == state), ct.Name, ct.Image, state)
		}
		if ct.State != "" && !slices.Contains(knownDockerStates, ct.State) {
			c.emit(ch, mDockerState, 1, ct.Name, ct.Image, ct.State)
		}

		c.emit(ch, mDockerRestarts, float64(ct.RestartCount), ct.Name, ct.Image)
		c.emit(ch, mDockerUnhealthy, boolFloat(ct.Health == "unhealthy"), ct.Name, ct.Image)
		c.emit(ch, mDockerOOMKilled, boolFloat(ct.OOMKilled), ct.Name, ct.Image)

		if ct.State == "running" && ct.StatsError == "" {
			c.emit(ch, mDockerCPUTotal, ct.CPUUsageSeconds, ct.Name, ct.Image)
			c.emit(ch, mDockerMemWorking, float64(ct.MemoryWorkingSetBytes), ct.Name, ct.Image)
			c.emit(ch, mDockerMemLimit, float64(ct.MemoryLimitBytes), ct.Name, ct.Image)
		}
	}
}

func (c SnapshotCollector) collectSystemd(ch chan<- prometheus.Metric) {
	sd := c.S.Systemd
	if sd == nil {
		return
	}

	c.emit(ch, mSystemdUp, boolFloat(sd.Available))
	if !sd.Available {
		return
	}

	c.emit(ch, mSystemdFailedUnits, float64(len(sd.FailedUnits)))
	for _, unit := range sd.FailedUnits {
		c.emit(ch, mSystemdUnitFailed, 1, unit)
	}
}

func (c SnapshotCollector) collectProbes(ch chan<- prometheus.Metric) {
	for _, p := range c.S.Probes {
		c.emit(ch, mProbeSuccess, boolFloat(p.Success), p.Name, p.Type, p.Target)
		c.emit(ch, mProbeDuration, p.DurationSeconds, p.Name, p.Type, p.Target)

		if p.Type == "http" {
			if p.StatusCode > 0 {
				c.emit(ch, mProbeHTTPStatus, float64(p.StatusCode), p.Name, p.Target)
			}
			if p.TLSNotAfter > 0 || p.TLSVerified {
				c.emit(ch, mProbeTLSExpiry, float64(p.TLSNotAfter), p.Name, p.Target)
				c.emit(ch, mProbeTLSVerified, boolFloat(p.TLSVerified), p.Name, p.Target)
			}
		}
	}
}

func (c SnapshotCollector) emit(ch chan<- prometheus.Metric, m metricDef, val float64, labels ...string) {
	clean := make([]string, len(labels))
	for i, l := range labels {
		clean[i] = SanitizeLabel(l)
	}
	metric, err := prometheus.NewConstMetric(m.desc, m.valType, val, clean...)
	if err != nil {
		c.logger().Warn("skipping invalid metric", "metric", m.name, "error", err)
		return
	}
	ch <- metric
}

func (c SnapshotCollector) logger() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func boolFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func hasHostError(errs []string, prefix string) bool {
	for _, e := range errs {
		if strings.HasPrefix(e, prefix) {
			return true
		}
	}
	return false
}

// NewRegistry returns a per-scrape Prometheus registry containing Go, process,
// and SnapshotCollector metrics.
func NewRegistry(s *model.Snapshot, b buildinfo.Info, log *slog.Logger) *prometheus.Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		SnapshotCollector{S: s, Build: b, Log: log},
	)
	return reg
}
