// Package model defines the unified snapshot data structures shared by
// collectors, the Prometheus exporter, the JSON API, and the check command.
package model

import "time"

// Snapshot represents a point-in-time observation of the host, containers,
// systemd units, and configured endpoint probes.
type Snapshot struct {
	Timestamp  time.Time         `json:"timestamp"`
	Hostname   string            `json:"hostname"`
	Host       *Host             `json:"host,omitempty"`
	Docker     *Docker           `json:"docker,omitempty"`
	Systemd    *Systemd          `json:"systemd,omitempty"`
	Probes     []Probe           `json:"probes,omitempty"`
	Collectors []CollectorStatus `json:"collectors"`
}

// CollectorStatus records the outcome and duration of a single collector run.
type CollectorStatus struct {
	Name            string  `json:"name"`
	Success         bool    `json:"success"`
	DurationSeconds float64 `json:"duration_seconds"`
	Error           string  `json:"error,omitempty"`
}

// Host holds operating-system metrics collected from /proc, /sys, and statfs.
type Host struct {
	UptimeSeconds float64        `json:"uptime_seconds"`
	CPU           CPU            `json:"cpu"`
	Load          Load           `json:"load"`
	Memory        Memory         `json:"memory"`
	Filesystems   []Filesystem   `json:"filesystems"`
	Network       []NetInterface `json:"network"`
	Temperatures  []Temperature  `json:"temperatures"`
	Errors        []string       `json:"errors,omitempty"`
}

// CPU holds aggregate CPU times, logical core count, and computed usage percentage.
type CPU struct {
	Count        int                `json:"count"`
	TimesSeconds map[string]float64 `json:"times_seconds"`
	UsagePercent float64            `json:"usage_percent"`
}

// Load holds system load averages over 1, 5, and 15 minutes.
type Load struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

// Memory holds host RAM and swap statistics in bytes.
type Memory struct {
	TotalBytes     uint64  `json:"total_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	UsedPercent    float64 `json:"used_percent"`
	SwapTotalBytes uint64  `json:"swap_total_bytes"`
	SwapFreeBytes  uint64  `json:"swap_free_bytes"`
}

// Filesystem holds space usage or stuck/error state for a single mounted filesystem.
type Filesystem struct {
	Device      string  `json:"device"`
	Mountpoint  string  `json:"mountpoint"`
	FSType      string  `json:"fstype"`
	SizeBytes   uint64  `json:"size_bytes"`
	FreeBytes   uint64  `json:"free_bytes"`
	AvailBytes  uint64  `json:"avail_bytes"`
	UsedBytes   uint64  `json:"used_bytes"`
	UsedPercent float64 `json:"used_percent"`
	Stuck       bool    `json:"stuck,omitempty"`
	Error       string  `json:"error,omitempty"`
}

// NetInterface holds cumulative receive and transmit counters for a network interface.
type NetInterface struct {
	Name      string `json:"name"`
	RxBytes   uint64 `json:"rx_bytes"`
	RxPackets uint64 `json:"rx_packets"`
	RxErrors  uint64 `json:"rx_errors"`
	RxDropped uint64 `json:"rx_dropped"`
	TxBytes   uint64 `json:"tx_bytes"`
	TxPackets uint64 `json:"tx_packets"`
	TxErrors  uint64 `json:"tx_errors"`
	TxDropped uint64 `json:"tx_dropped"`
}

// Temperature holds a thermal zone reading in degrees Celsius.
type Temperature struct {
	Zone    string  `json:"zone"`
	Type    string  `json:"type"`
	Celsius float64 `json:"celsius"`
}

// Docker holds Docker daemon availability and inspected container metrics.
type Docker struct {
	Available  bool        `json:"available"`
	Error      string      `json:"error,omitempty"`
	Containers []Container `json:"containers"`
}

// Container holds state, health, restart, and resource usage for one Docker container.
type Container struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Image           string  `json:"image"`
	State           string  `json:"state"`
	Status          string  `json:"status,omitempty"`
	Health          string  `json:"health,omitempty"`
	RestartCount    int     `json:"restart_count"`
	OOMKilled       bool    `json:"oom_killed"`
	ExitCode        int     `json:"exit_code"`
	CPUUsageSeconds float64 `json:"cpu_usage_seconds"`
	// CPUPercent is derived from Docker's one-shot stats response; when Docker returns
	// empty precpu_stats, this reflects the lifetime CPU-to-system ratio rather than a recent interval.
	CPUPercent            float64 `json:"cpu_percent"`
	MemoryWorkingSetBytes uint64  `json:"memory_working_set_bytes"`
	MemoryLimitBytes      uint64  `json:"memory_limit_bytes"`
	StatsError            string  `json:"stats_error,omitempty"`
}

// Systemd holds systemd availability and failed unit names.
type Systemd struct {
	Available   bool     `json:"available"`
	FailedUnits []string `json:"failed_units"`
	Error       string   `json:"error,omitempty"`
}

// Probe holds the outcome of a single HTTP(S) or TCP probe.
// Target is always the redacted display target.
// TLSNotAfter is the earliest certificate expiry in the chain as unix seconds (0 if none).
type Probe struct {
	Name            string  `json:"name"`
	Type            string  `json:"type"`
	Target          string  `json:"target"`
	Success         bool    `json:"success"`
	DurationSeconds float64 `json:"duration_seconds"`
	StatusCode      int     `json:"status_code,omitempty"`
	TLSNotAfter     int64   `json:"tls_not_after,omitempty"`
	TLSVerified     bool    `json:"tls_verified"`
	Error           string  `json:"error,omitempty"`
}

// MergeSections copies every non-nil section of src into dst.
func MergeSections(dst, src *Snapshot) {
	if dst == nil || src == nil {
		return
	}
	if src.Host != nil {
		dst.Host = src.Host
	}
	if src.Docker != nil {
		dst.Docker = src.Docker
	}
	if src.Systemd != nil {
		dst.Systemd = src.Systemd
	}
	if src.Probes != nil {
		dst.Probes = src.Probes
	}
}
