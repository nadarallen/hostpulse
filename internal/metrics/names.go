// Package metrics defines Prometheus metric descriptors and renders Snapshots as const metrics.
package metrics

import (
	"slices"

	"github.com/prometheus/client_golang/prometheus"
)

// Namespace is the prefix for all hostpulse Prometheus metrics.
const Namespace = "hostpulse"

type metricDef struct {
	name    string
	desc    *prometheus.Desc
	valType prometheus.ValueType
}

func newMetric(name, help string, valType prometheus.ValueType, labels ...string) metricDef {
	fq := prometheus.BuildFQName(Namespace, "", name)
	return metricDef{
		name:    fq,
		desc:    prometheus.NewDesc(fq, help, labels, nil),
		valType: valType,
	}
}

var (
	mBuildInfo          = newMetric("build_info", "A metric with a constant '1' value labeled with version, commit, and go_version.", prometheus.GaugeValue, "version", "commit", "go_version")
	mSnapshotSuccess    = newMetric("snapshot_success", "1 if a snapshot is available, 0 otherwise.", prometheus.GaugeValue)
	mCollectorSuccess   = newMetric("collector_success", "1 if the collector succeeded, 0 otherwise.", prometheus.GaugeValue, "collector")
	mCollectorDuration  = newMetric("collector_duration_seconds", "Duration of the last collector run in seconds.", prometheus.GaugeValue, "collector")
	mCPUSecondsTotal    = newMetric("cpu_seconds_total", "Seconds the CPU spent in each mode.", prometheus.CounterValue, "mode")
	mCPUs               = newMetric("cpus", "Number of logical CPUs.", prometheus.GaugeValue)
	mLoad1              = newMetric("load1", "1-minute load average.", prometheus.GaugeValue)
	mLoad5              = newMetric("load5", "5-minute load average.", prometheus.GaugeValue)
	mLoad15             = newMetric("load15", "15-minute load average.", prometheus.GaugeValue)
	mMemoryTotalBytes   = newMetric("memory_total_bytes", "Total physical memory in bytes.", prometheus.GaugeValue)
	mMemoryAvailBytes   = newMetric("memory_available_bytes", "Available memory in bytes.", prometheus.GaugeValue)
	mSwapTotalBytes     = newMetric("swap_total_bytes", "Total swap space in bytes.", prometheus.GaugeValue)
	mSwapFreeBytes      = newMetric("swap_free_bytes", "Free swap space in bytes.", prometheus.GaugeValue)
	mUptimeSeconds      = newMetric("uptime_seconds", "Host uptime in seconds.", prometheus.GaugeValue)
	mFSSizeBytes        = newMetric("filesystem_size_bytes", "Filesystem total size in bytes.", prometheus.GaugeValue, "device", "mountpoint", "fstype")
	mFSFreeBytes        = newMetric("filesystem_free_bytes", "Filesystem free space in bytes.", prometheus.GaugeValue, "device", "mountpoint", "fstype")
	mFSAvailBytes       = newMetric("filesystem_avail_bytes", "Filesystem space available to unprivileged users in bytes.", prometheus.GaugeValue, "device", "mountpoint", "fstype")
	mFSStuck            = newMetric("filesystem_stuck", "1 if statfs timed out for the mountpoint, 0 otherwise.", prometheus.GaugeValue, "mountpoint")
	mNetRxBytesTotal    = newMetric("network_receive_bytes_total", "Total bytes received by network interface.", prometheus.CounterValue, "interface")
	mNetRxErrorsTotal   = newMetric("network_receive_errors_total", "Total receive errors by network interface.", prometheus.CounterValue, "interface")
	mNetRxDroppedTotal  = newMetric("network_receive_dropped_total", "Total received packets dropped by network interface.", prometheus.CounterValue, "interface")
	mNetTxBytesTotal    = newMetric("network_transmit_bytes_total", "Total bytes transmitted by network interface.", prometheus.CounterValue, "interface")
	mNetTxErrorsTotal   = newMetric("network_transmit_errors_total", "Total transmit errors by network interface.", prometheus.CounterValue, "interface")
	mNetTxDroppedTotal  = newMetric("network_transmit_dropped_total", "Total transmitted packets dropped by network interface.", prometheus.CounterValue, "interface")
	mTemperatureCelsius = newMetric("temperature_celsius", "Thermal zone temperature in degrees Celsius.", prometheus.GaugeValue, "zone", "type")
	mDockerUp           = newMetric("docker_up", "1 if the Docker daemon is reachable, 0 otherwise.", prometheus.GaugeValue)
	mDockerState        = newMetric("docker_container_state", "1 if the container is currently in the given state, 0 otherwise.", prometheus.GaugeValue, "name", "image", "state")
	mDockerRestarts     = newMetric("docker_container_restarts", "Container restart count reported by Docker.", prometheus.GaugeValue, "name", "image")
	mDockerCPUTotal     = newMetric("docker_container_cpu_usage_seconds_total", "Total container CPU usage in seconds.", prometheus.CounterValue, "name", "image")
	mDockerMemWorking   = newMetric("docker_container_memory_working_set_bytes", "Container memory working set in bytes.", prometheus.GaugeValue, "name", "image")
	mDockerMemLimit     = newMetric("docker_container_memory_limit_bytes", "Container memory limit in bytes.", prometheus.GaugeValue, "name", "image")
	mDockerUnhealthy    = newMetric("docker_container_unhealthy", "1 if the container health status is unhealthy, 0 otherwise.", prometheus.GaugeValue, "name", "image")
	mDockerOOMKilled    = newMetric("docker_container_oom_killed", "1 if the container was OOM-killed, 0 otherwise.", prometheus.GaugeValue, "name", "image")
	mSystemdUp          = newMetric("systemd_up", "1 if systemd could be queried, 0 otherwise.", prometheus.GaugeValue)
	mSystemdFailedUnits = newMetric("systemd_failed_units", "Number of failed systemd units.", prometheus.GaugeValue)
	mSystemdUnitFailed  = newMetric("systemd_unit_failed", "1 for each failed systemd unit.", prometheus.GaugeValue, "unit")
	mProbeSuccess       = newMetric("probe_success", "1 if the probe succeeded, 0 otherwise.", prometheus.GaugeValue, "name", "type", "target")
	mProbeDuration      = newMetric("probe_duration_seconds", "Probe execution duration in seconds.", prometheus.GaugeValue, "name", "type", "target")
	mProbeHTTPStatus    = newMetric("probe_http_status_code", "HTTP status code returned by the probe.", prometheus.GaugeValue, "name", "target")
	mProbeTLSExpiry     = newMetric("probe_tls_cert_expiry_timestamp_seconds", "Earliest TLS certificate expiry in the chain as Unix seconds.", prometheus.GaugeValue, "name", "target")
	mProbeTLSVerified   = newMetric("probe_tls_verified", "1 if the TLS certificate chain was verified, 0 otherwise.", prometheus.GaugeValue, "name", "target")
)

var allMetrics = []metricDef{
	mBuildInfo,
	mSnapshotSuccess,
	mCollectorSuccess,
	mCollectorDuration,
	mCPUSecondsTotal,
	mCPUs,
	mLoad1,
	mLoad5,
	mLoad15,
	mMemoryTotalBytes,
	mMemoryAvailBytes,
	mSwapTotalBytes,
	mSwapFreeBytes,
	mUptimeSeconds,
	mFSSizeBytes,
	mFSFreeBytes,
	mFSAvailBytes,
	mFSStuck,
	mNetRxBytesTotal,
	mNetRxErrorsTotal,
	mNetRxDroppedTotal,
	mNetTxBytesTotal,
	mNetTxErrorsTotal,
	mNetTxDroppedTotal,
	mTemperatureCelsius,
	mDockerUp,
	mDockerState,
	mDockerRestarts,
	mDockerCPUTotal,
	mDockerMemWorking,
	mDockerMemLimit,
	mDockerUnhealthy,
	mDockerOOMKilled,
	mSystemdUp,
	mSystemdFailedUnits,
	mSystemdUnitFailed,
	mProbeSuccess,
	mProbeDuration,
	mProbeHTTPStatus,
	mProbeTLSExpiry,
	mProbeTLSVerified,
}

// Names lists every hostpulse Prometheus metric name, fully qualified and sorted.
var Names = buildSortedNames()

func buildSortedNames() []string {
	names := make([]string, len(allMetrics))
	for i, m := range allMetrics {
		names[i] = m.name
	}
	slices.Sort(names)
	return names
}
