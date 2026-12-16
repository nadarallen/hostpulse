package check

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

func healthySnapshot(now time.Time) *model.Snapshot {
	return &model.Snapshot{
		Timestamp: now,
		Hostname:  "node-1",
		Host: &model.Host{
			CPU:    model.CPU{Count: 4},
			Load:   model.Load{Load1: 1.0},
			Memory: model.Memory{UsedPercent: 40},
			Filesystems: []model.Filesystem{
				{Mountpoint: "/", UsedPercent: 35},
			},
		},
		Docker: &model.Docker{
			Available: true,
			Containers: []model.Container{
				{Name: "web", State: "running", Health: "healthy"},
			},
		},
		Systemd: &model.Systemd{
			Available:   true,
			FailedUnits: []string{},
		},
		Probes: []model.Probe{
			{
				Name:        "site",
				Type:        "http",
				Target:      "https://example.com/",
				Success:     true,
				TLSNotAfter: now.Add(30 * 24 * time.Hour).Unix(),
				TLSVerified: true,
			},
		},
		Collectors: []model.CollectorStatus{
			{Name: "host", Success: true},
		},
	}
}

func TestEvaluateAllOK(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	rep := Evaluate(healthySnapshot(now), config.Default(), now)
	if rep.Status != OK {
		t.Fatalf("Status = %v, want OK (results=%+v)", rep.Status, rep.Results)
	}
	for _, r := range rep.Results {
		if r.Status != OK {
			t.Errorf("result %s status = %v, want OK", r.Name, r.Status)
		}
	}
}

func TestThresholdLevels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		val  float64
		th   config.Threshold
		want Status
	}{
		{name: "below warn", val: 79.9, th: config.Threshold{Warn: 80, Crit: 90}, want: OK},
		{name: "at warn boundary", val: 80, th: config.Threshold{Warn: 80, Crit: 90}, want: Warning},
		{name: "between warn and crit", val: 85, th: config.Threshold{Warn: 80, Crit: 90}, want: Warning},
		{name: "at crit boundary", val: 90, th: config.Threshold{Warn: 80, Crit: 90}, want: Critical},
		{name: "warn disabled by zero", val: 85, th: config.Threshold{Warn: 0, Crit: 90}, want: OK},
		{name: "crit disabled by zero", val: 99, th: config.Threshold{Warn: 80, Crit: 0}, want: Warning},
		{name: "both disabled by zero", val: 99, th: config.Threshold{Warn: 0, Crit: 0}, want: OK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := evalHighThreshold(tc.val, tc.th); got != tc.want {
				t.Errorf("evalHighThreshold(%v, %+v) = %v, want %v", tc.val, tc.th, got, tc.want)
			}
		})
	}
}

func TestCheckTLSExpiryThresholds(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	cfg := config.Default() // tls_expiry_days: warn=14, crit=7

	tests := []struct {
		name       string
		notAfter   int64
		wantTLSRes bool
		wantStatus Status
	}{
		{name: "30 days OK", notAfter: now.Add(30 * 24 * time.Hour).Unix(), wantTLSRes: true, wantStatus: OK},
		{name: "10 days WARN", notAfter: now.Add(10 * 24 * time.Hour).Unix(), wantTLSRes: true, wantStatus: Warning},
		{name: "3 days CRIT", notAfter: now.Add(3 * 24 * time.Hour).Unix(), wantTLSRes: true, wantStatus: Critical},
		{name: "expired CRIT", notAfter: now.Add(-time.Hour).Unix(), wantTLSRes: true, wantStatus: Critical},
		{name: "0 no TLS no result", notAfter: 0, wantTLSRes: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			snap := &model.Snapshot{
				Probes: []model.Probe{
					{
						Name:        "site",
						Type:        "http",
						Target:      "https://example.com/",
						Success:     true,
						TLSNotAfter: tc.notAfter,
					},
				},
			}
			rep := Evaluate(snap, cfg, now)
			var found bool
			for _, r := range rep.Results {
				if r.Name == "tls:site" {
					found = true
					if !tc.wantTLSRes {
						t.Fatalf("unexpected tls result: %+v", r)
					}
					if r.Status != tc.wantStatus {
						t.Errorf("tls status = %v, want %v", r.Status, tc.wantStatus)
					}
				}
			}
			if tc.wantTLSRes && !found {
				t.Fatal("expected tls:site result, got none")
			}
		})
	}
}

func TestContainerRules(t *testing.T) {
	t.Parallel()

	now := time.Now()
	cfg := config.Default()

	tests := []struct {
		name      string
		container model.Container
		want      Status
	}{
		{
			name:      "restarting is critical",
			container: model.Container{Name: "c", State: "restarting"},
			want:      Critical,
		},
		{
			name:      "unhealthy is critical",
			container: model.Container{Name: "c", State: "running", Health: "unhealthy"},
			want:      Critical,
		},
		{
			name:      "oom killed and not running is warning",
			container: model.Container{Name: "c", State: "exited", OOMKilled: true, ExitCode: 0},
			want:      Warning,
		},
		{
			name:      "oom killed while running is ok",
			container: model.Container{Name: "c", State: "running", OOMKilled: true},
			want:      OK,
		},
		{
			name:      "exited non-zero is warning",
			container: model.Container{Name: "c", State: "exited", ExitCode: 2},
			want:      Warning,
		},
		{
			name:      "dead is warning",
			container: model.Container{Name: "c", State: "dead"},
			want:      Warning,
		},
		{
			name:      "exited zero is ok",
			container: model.Container{Name: "c", State: "exited", ExitCode: 0},
			want:      OK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			snap := &model.Snapshot{
				Docker: &model.Docker{
					Available:  true,
					Containers: []model.Container{tc.container},
				},
			}
			rep := Evaluate(snap, cfg, now)
			if len(rep.Results) != 1 || rep.Results[0].Status != tc.want {
				t.Errorf("got %+v, want status %v", rep.Results, tc.want)
			}
		})
	}
}

func TestDockerRequired(t *testing.T) {
	t.Parallel()

	snap := &model.Snapshot{
		Docker: &model.Docker{Available: false, Error: "socket missing"},
	}

	cfgOpt := config.Default()
	cfgOpt.Docker.Required = false
	if got := Evaluate(snap, cfgOpt, time.Now()).Status; got != OK {
		t.Errorf("docker unavailable (required=false) = %v, want OK", got)
	}

	cfgReq := config.Default()
	cfgReq.Docker.Required = true
	if got := Evaluate(snap, cfgReq, time.Now()).Status; got != Critical {
		t.Errorf("docker unavailable (required=true) = %v, want Critical", got)
	}
}

func TestStuckFilesystemCritical(t *testing.T) {
	t.Parallel()

	snap := &model.Snapshot{
		Host: &model.Host{
			CPU: model.CPU{Count: 2},
			Filesystems: []model.Filesystem{
				{Mountpoint: "/mnt/nfs", Stuck: true, Error: "timed out"},
			},
		},
	}

	rep := Evaluate(snap, config.Default(), time.Now())
	if rep.Status != Critical {
		t.Fatalf("Status = %v, want Critical", rep.Status)
	}
	var found bool
	for _, r := range rep.Results {
		if r.Name == "disk:/mnt/nfs" && r.Status == Critical {
			found = true
		}
	}
	if !found {
		t.Errorf("missing critical disk:/mnt/nfs result in %+v", rep.Results)
	}
}

func TestOverallStatusIsWorst(t *testing.T) {
	t.Parallel()

	now := time.Now()
	snap := healthySnapshot(now)
	snap.Collectors = append(snap.Collectors, model.CollectorStatus{Name: "broken", Success: false, Error: "oops"})
	if rep := Evaluate(snap, config.Default(), now); rep.Status != Warning {
		t.Fatalf("with failed collector Status = %v, want Warning", rep.Status)
	}

	snap.Systemd.FailedUnits = []string{"foo.service"}
	if rep := Evaluate(snap, config.Default(), now); rep.Status != Critical {
		t.Fatalf("with failed unit Status = %v, want Critical", rep.Status)
	}
}

func TestCheckProbeMessageHasNoSecret(t *testing.T) {
	t.Parallel()

	creds := "u:p"
	pCfg := config.Probe{
		Name:   "api",
		Type:   "http",
		Target: "https://" + creds + "@example.com/health?token=secret123#frag",
	}
	snap := &model.Snapshot{
		Probes: []model.Probe{
			{
				Name:        "api",
				Type:        "http",
				Target:      pCfg.DisplayTarget(),
				Success:     false,
				Error:       "unexpected status 401",
				TLSNotAfter: time.Now().Add(48 * time.Hour).Unix(),
			},
		},
	}

	rep := Evaluate(snap, config.Default(), time.Now())
	for _, r := range rep.Results {
		if strings.Contains(r.Message, creds) || strings.Contains(r.Message, "token=") {
			t.Errorf("secret leaked in result message: %q", r.Message)
		}
		if !strings.Contains(r.Message, "https://example.com/health") {
			t.Errorf("message %q missing display target", r.Message)
		}
	}
}

func TestWriteTextFormat(t *testing.T) {
	t.Parallel()

	rep := Report{
		Status: Warning,
		Results: []Result{
			{Name: "memory", Status: OK, Message: "40.0% used"},
			{Name: "load", Status: Warning, Message: "load1=6.00 (1.50 per CPU, 4 CPUs)"},
		},
	}

	var buf bytes.Buffer
	if err := rep.WriteText(&buf); err != nil {
		t.Fatalf("WriteText failed: %v", err)
	}

	want := "[OK  ] memory: 40.0% used\n" +
		"[WARN] load: load1=6.00 (1.50 per CPU, 4 CPUs)\n" +
		"Overall: WARN (1 ok, 1 warn, 0 crit)\n"
	if buf.String() != want {
		t.Errorf("WriteText:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestWriteJSON(t *testing.T) {
	t.Parallel()

	rep := Report{
		Status: Critical,
		Results: []Result{
			{Name: "memory", Status: OK, Message: "40.0% used"},
			{Name: "probe:site", Status: Critical, Message: "https://example.com/ failed"},
		},
	}

	var buf bytes.Buffer
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatalf("WriteJSON failed: %v", err)
	}

	var decoded struct {
		Status  string `json:"status"`
		Results []struct {
			Name    string `json:"name"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"results"`
	}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, buf.String())
	}
	if decoded.Status != "CRIT" {
		t.Errorf("decoded.Status = %q, want CRIT", decoded.Status)
	}
	if len(decoded.Results) != 2 || decoded.Results[0].Status != "OK" || decoded.Results[1].Status != "CRIT" {
		t.Errorf("decoded.Results = %+v", decoded.Results)
	}
}

func TestEvaluateNilSnapshotAndSystemdUnavailable(t *testing.T) {
	t.Parallel()

	nilRep := Evaluate(nil, config.Default(), time.Now())
	if nilRep.Status != Unknown {
		t.Errorf("nil snapshot status = %v, want Unknown", nilRep.Status)
	}

	sdRep := Evaluate(&model.Snapshot{
		Systemd: &model.Systemd{Available: false, Error: "missing systemctl"},
	}, config.Default(), time.Now())
	if sdRep.Status != Warning {
		t.Errorf("systemd unavailable status = %v, want Warning", sdRep.Status)
	}
}

func TestWriteTextEscapesControlChars(t *testing.T) {
	t.Parallel()

	rep := Report{
		Status: Warning,
		Results: []Result{
			{Name: "disk:/mnt/evil\n[OK  ] fake", Status: Warning, Message: "bad\r\n\x1b[31mmsg"},
		},
	}

	var buf bytes.Buffer
	if err := rep.WriteText(&buf); err != nil {
		t.Fatalf("WriteText failed: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines (result + summary), got %d:\n%s", len(lines), buf.String())
	}
	if strings.Contains(lines[0], "\x1b") || strings.Contains(lines[0], "\r") {
		t.Errorf("control characters not escaped in line: %q", lines[0])
	}
}
