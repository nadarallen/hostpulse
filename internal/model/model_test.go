package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMergeSectionsCopiesOnlyNonNil(t *testing.T) {
	t.Parallel()

	existingHost := &Host{UptimeSeconds: 42}
	existingProbes := []Probe{{Name: "web", Type: "http", Target: "https://example.com/", Success: true}}
	dst := &Snapshot{
		Host:   existingHost,
		Probes: existingProbes,
	}

	newDocker := &Docker{Available: true}
	src := &Snapshot{
		Docker: newDocker,
	}

	MergeSections(dst, src)

	if dst.Host != existingHost {
		t.Errorf("dst.Host changed: got %v, want %v", dst.Host, existingHost)
	}
	if dst.Docker != newDocker {
		t.Errorf("dst.Docker = %v, want %v", dst.Docker, newDocker)
	}
	if dst.Systemd != nil {
		t.Errorf("dst.Systemd = %v, want nil", dst.Systemd)
	}
	if len(dst.Probes) != 1 || dst.Probes[0].Name != "web" {
		t.Errorf("dst.Probes changed: got %v", dst.Probes)
	}

	// Nil arguments must not panic.
	MergeSections(nil, src)
	MergeSections(dst, nil)
}

func TestSnapshotJSONFieldNames(t *testing.T) {
	t.Parallel()

	snap := Snapshot{
		Timestamp: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		Hostname:  "web-1",
		Host: &Host{
			UptimeSeconds: 120,
			CPU: CPU{
				Count:        4,
				TimesSeconds: map[string]float64{"user": 1.5},
				UsagePercent: 12.5,
			},
			Load:        Load{Load1: 0.5, Load5: 0.4, Load15: 0.3},
			Memory:      Memory{TotalBytes: 1024, AvailableBytes: 512, UsedBytes: 512, UsedPercent: 50},
			Filesystems: []Filesystem{{Device: "/dev/sda1", Mountpoint: "/", FSType: "ext4", SizeBytes: 100}},
			Network:     []NetInterface{{Name: "eth0", RxBytes: 10, TxBytes: 20}},
			Temperatures: []Temperature{
				{Zone: "thermal_zone0", Type: "x86_pkg_temp", Celsius: 45.2},
			},
		},
		Docker: &Docker{
			Available: true,
			Containers: []Container{
				{Name: "db", State: "running", RestartCount: 2},
			},
		},
		Systemd: &Systemd{
			Available:   true,
			FailedUnits: []string{},
		},
		Probes: []Probe{
			{
				Name:        "site",
				Type:        "http",
				Target:      "https://example.com/",
				Success:     true,
				StatusCode:  200,
				TLSNotAfter: 1767225600,
				TLSVerified: true,
			},
		},
		Collectors: []CollectorStatus{
			{Name: "host", Success: true, DurationSeconds: 0.01},
		},
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	for _, topKey := range []string{"timestamp", "hostname", "host", "docker", "systemd", "probes", "collectors"} {
		if _, ok := raw[topKey]; !ok {
			t.Errorf("JSON missing top-level key %q", topKey)
		}
	}

	body := string(data)
	for _, nestedKey := range []string{`"tls_not_after"`, `"tls_verified"`, `"restart_count"`} {
		if !strings.Contains(body, nestedKey) {
			t.Errorf("JSON %s missing key %s", body, nestedKey)
		}
	}
}

func TestSnapshotJSONOmitsDisabledSections(t *testing.T) {
	t.Parallel()

	snap := Snapshot{
		Timestamp:  time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
		Hostname:   "web-1",
		Collectors: []CollectorStatus{},
	}

	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	for _, omitted := range []string{"host", "docker", "systemd", "probes"} {
		if _, ok := raw[omitted]; ok {
			t.Errorf("JSON unexpectedly contains nil section %q", omitted)
		}
	}
	if _, ok := raw["collectors"]; !ok {
		t.Error("JSON missing collectors array")
	}
}
