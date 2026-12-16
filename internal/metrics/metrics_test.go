package metrics

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/nadarallen/hostpulse/internal/buildinfo"
	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

func fullTestSnapshot() *model.Snapshot {
	return &model.Snapshot{
		Timestamp: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		Hostname:  "node-1",
		Host: &model.Host{
			UptimeSeconds: 3600,
			CPU: model.CPU{
				Count:        4,
				TimesSeconds: map[string]float64{"user": 10.5, "idle": 200},
				UsagePercent: 5,
			},
			Load: model.Load{Load1: 0.5, Load5: 0.3, Load15: 0.2},
			Memory: model.Memory{
				TotalBytes:     8192000,
				AvailableBytes: 4096000,
				SwapTotalBytes: 2097152,
				SwapFreeBytes:  1048576,
			},
			Filesystems: []model.Filesystem{
				{Device: "/dev/sda1", Mountpoint: "/", FSType: "ext4", SizeBytes: 10000, FreeBytes: 5000, AvailBytes: 4000},
			},
			Network: []model.NetInterface{
				{Name: "eth0", RxBytes: 1024, RxErrors: 1, RxDropped: 2, TxBytes: 2048, TxErrors: 3, TxDropped: 4},
			},
			Temperatures: []model.Temperature{
				{Zone: "thermal_zone0", Type: "acpitz", Celsius: 45.5},
			},
		},
		Docker: &model.Docker{
			Available: true,
			Containers: []model.Container{
				{
					Name:                  "web",
					Image:                 "nginx:1.27",
					State:                 "running",
					RestartCount:          1,
					CPUUsageSeconds:       12.5,
					MemoryWorkingSetBytes: 10485760,
					MemoryLimitBytes:      536870912,
				},
			},
		},
		Systemd: &model.Systemd{
			Available:   true,
			FailedUnits: []string{"foo.service"},
		},
		Probes: []model.Probe{
			{
				Name:            "site",
				Type:            "http",
				Target:          "https://example.com/",
				Success:         true,
				DurationSeconds: 0.12,
				StatusCode:      200,
				TLSNotAfter:     1800000000,
				TLSVerified:     true,
			},
		},
		Collectors: []model.CollectorStatus{
			{Name: "host", Success: true, DurationSeconds: 0.02},
			{Name: "docker", Success: true, DurationSeconds: 0.05},
			{Name: "systemd", Success: true, DurationSeconds: 0.01},
			{Name: "probes", Success: true, DurationSeconds: 0.03},
		},
	}
}

func testBuildInfo() buildinfo.Info {
	return buildinfo.Info{
		Version:   "0.1.0",
		Commit:    "abc123",
		GoVersion: "go1.27.0",
	}
}

func TestMetricsLintClean(t *testing.T) {
	t.Parallel()

	c := SnapshotCollector{S: fullTestSnapshot(), Build: testBuildInfo()}
	problems, err := testutil.CollectAndLint(c)
	if err != nil {
		t.Fatalf("CollectAndLint failed: %v", err)
	}
	if len(problems) > 0 {
		t.Fatalf("CollectAndLint reported problems: %+v", problems)
	}
}

func TestEmitInvalidUTF8MountpointDoesNotPanic(t *testing.T) {
	t.Parallel()

	snap := &model.Snapshot{
		Host: &model.Host{
			Filesystems: []model.Filesystem{
				{Device: "/dev/sda1", Mountpoint: "/mnt/\xff", FSType: "ext4", SizeBytes: 100, FreeBytes: 50, AvailBytes: 50},
			},
		},
	}

	reg := NewRegistry(snap, testBuildInfo(), nil)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	var found bool
	for _, mf := range mfs {
		if mf.GetName() != "hostpulse_filesystem_size_bytes" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "mountpoint" {
					found = true
					if !utf8.ValidString(lp.GetValue()) {
						t.Errorf("mountpoint label is invalid UTF-8: %x", lp.GetValue())
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("hostpulse_filesystem_size_bytes metric not emitted")
	}
}

func TestMetricsFullSnapshot(t *testing.T) {
	t.Parallel()

	goldenPath := filepath.Join("testdata", "full.prom")
	// #nosec G304 -- constant relative path under testdata.
	f, err := os.Open(goldenPath)
	if err != nil {
		t.Fatalf("open %s: %v", goldenPath, err)
	}
	defer func() { _ = f.Close() }()

	c := SnapshotCollector{S: fullTestSnapshot(), Build: testBuildInfo()}
	if err := testutil.CollectAndCompare(c, f); err != nil {
		t.Fatalf("CollectAndCompare mismatch:\n%v", err)
	}
}

func TestMetricsNilSnapshot(t *testing.T) {
	t.Parallel()

	c := SnapshotCollector{S: nil, Build: testBuildInfo()}
	want := `
# HELP hostpulse_build_info A metric with a constant '1' value labeled with version, commit, and go_version.
# TYPE hostpulse_build_info gauge
hostpulse_build_info{commit="abc123",go_version="go1.27.0",version="0.1.0"} 1
# HELP hostpulse_snapshot_success 1 if a snapshot is available, 0 otherwise.
# TYPE hostpulse_snapshot_success gauge
hostpulse_snapshot_success 0
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want)); err != nil {
		t.Fatalf("CollectAndCompare mismatch:\n%v", err)
	}
}

func TestMetricsDockerUnavailable(t *testing.T) {
	t.Parallel()

	snap := &model.Snapshot{
		Docker: &model.Docker{
			Available: false,
			Error:     "dial unix: no such file",
		},
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(SnapshotCollector{S: snap, Build: testBuildInfo()})
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	var dockerUpFound bool
	for _, mf := range mfs {
		name := mf.GetName()
		if name == "hostpulse_docker_up" {
			dockerUpFound = true
			if got := mf.GetMetric()[0].GetGauge().GetValue(); got != 0 {
				t.Errorf("hostpulse_docker_up = %v, want 0", got)
			}
		}
		if strings.HasPrefix(name, "hostpulse_docker_container_") {
			t.Errorf("unexpected container series %s when Docker unavailable", name)
		}
	}
	if !dockerUpFound {
		t.Fatal("hostpulse_docker_up not emitted")
	}
}

func TestMetricsContainerStateSet(t *testing.T) {
	t.Parallel()

	snap := &model.Snapshot{
		Docker: &model.Docker{
			Available: true,
			Containers: []model.Container{
				{Name: "worker", Image: "img:1", State: "restarting"},
			},
		},
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(SnapshotCollector{S: snap, Build: testBuildInfo()})
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	var ones int
	var total int
	for _, mf := range mfs {
		if mf.GetName() != "hostpulse_docker_container_state" {
			continue
		}
		for _, m := range mf.GetMetric() {
			total++
			if m.GetGauge().GetValue() == 1 {
				ones++
				for _, lp := range m.GetLabel() {
					if lp.GetName() == "state" && lp.GetValue() != "restarting" {
						t.Errorf("active state = %q, want restarting", lp.GetValue())
					}
				}
			}
		}
	}
	if total != len(knownDockerStates) || ones != 1 {
		t.Errorf("total states = %d (want %d), active ones = %d (want 1)", total, len(knownDockerStates), ones)
	}
}

func TestMetricsProbeLabelUsesDisplayTarget(t *testing.T) {
	t.Parallel()

	creds := "user:p"
	pCfg := config.Probe{
		Type:   "http",
		Target: "https://" + creds + "@example.com/health?token=secret#frag",
	}
	snap := &model.Snapshot{
		Probes: []model.Probe{
			{
				Name:    "api",
				Type:    "http",
				Target:  pCfg.DisplayTarget(),
				Success: true,
			},
		},
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(SnapshotCollector{S: snap, Build: testBuildInfo()})
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	for _, mf := range mfs {
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				val := lp.GetValue()
				if strings.Contains(val, "p@") || strings.Contains(val, "token=") {
					t.Errorf("secret leaked in label %s=%q", lp.GetName(), val)
				}
			}
		}
	}
}

func TestMetricsStuckFilesystem(t *testing.T) {
	t.Parallel()

	snap := &model.Snapshot{
		Host: &model.Host{
			Filesystems: []model.Filesystem{
				{Device: "nfs:/export", Mountpoint: "/mnt/nfs", FSType: "nfs4", Stuck: true, Error: "timed out"},
			},
		},
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(SnapshotCollector{S: snap, Build: testBuildInfo()})
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	var stuckVal float64 = -1
	for _, mf := range mfs {
		name := mf.GetName()
		if name == "hostpulse_filesystem_stuck" {
			stuckVal = mf.GetMetric()[0].GetGauge().GetValue()
		}
		if name == "hostpulse_filesystem_size_bytes" || name == "hostpulse_filesystem_free_bytes" || name == "hostpulse_filesystem_avail_bytes" {
			t.Errorf("unexpected size metric %s emitted for stuck filesystem", name)
		}
	}
	if stuckVal != 1 {
		t.Errorf("hostpulse_filesystem_stuck = %v, want 1", stuckVal)
	}
}

func TestMetricsCounterTypes(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	reg.MustRegister(SnapshotCollector{S: fullTestSnapshot(), Build: testBuildInfo()})

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil)
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()

	wantCounters := []string{
		"hostpulse_cpu_seconds_total",
		"hostpulse_network_receive_bytes_total",
		"hostpulse_network_receive_errors_total",
		"hostpulse_network_receive_dropped_total",
		"hostpulse_network_transmit_bytes_total",
		"hostpulse_network_transmit_errors_total",
		"hostpulse_network_transmit_dropped_total",
		"hostpulse_docker_container_cpu_usage_seconds_total",
	}

	for _, name := range wantCounters {
		wantType := "# TYPE " + name + " counter"
		if !strings.Contains(body, wantType) {
			t.Errorf("exposition missing %q", wantType)
		}
	}
}

func TestNoForbiddenConstMetric(t *testing.T) {
	t.Parallel()

	forbidden := "Must" + "NewConstMetric"
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		// #nosec G304 -- reading package source files within current directory.
		data, err := os.ReadFile(entry.Name())
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", entry.Name(), err)
		}
		if strings.Contains(string(data), forbidden) {
			t.Errorf("%s contains forbidden %s", entry.Name(), forbidden)
		}
	}
}

func TestNoMustNewConstMetric(t *testing.T) {
	t.Parallel()

	needle := "Must" + "NewConstMetric"
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("Glob: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		// #nosec G304 -- reading Go source files in internal/metrics.
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", f, err)
		}
		if strings.Contains(string(data), needle) {
			t.Errorf("%s contains %s", f, needle)
		}
	}
}

func TestMetricsSkipsFailedHostSources(t *testing.T) {
	t.Parallel()

	snap := fullTestSnapshot()
	snap.Host.Errors = []string{"loadavg: read failed", "uptime: parse failed"}

	reg := prometheus.NewRegistry()
	reg.MustRegister(SnapshotCollector{S: snap, Build: testBuildInfo()})
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	for _, mf := range mfs {
		switch mf.GetName() {
		case "hostpulse_load1", "hostpulse_load5", "hostpulse_load15", "hostpulse_uptime_seconds":
			t.Errorf("unexpected metric %s emitted when source failed", mf.GetName())
		}
	}
}
