package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

func TestCollectUnavailableDaemon(t *testing.T) {
	t.Parallel()

	cfg := config.Docker{
		Enabled: true,
		Socket:  filepath.Join(t.TempDir(), "missing.sock"),
		Timeout: config.Duration(time.Second),
	}
	c := New(cfg)
	t.Cleanup(c.client.http.CloseIdleConnections)

	if c.Name() != "docker" {
		t.Errorf("Name() = %q, want docker", c.Name())
	}

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v, want nil", err)
	}
	if snap.Docker == nil {
		t.Fatal("snap.Docker is nil")
	}
	if snap.Docker.Available {
		t.Error("Available = true, want false")
	}
	if snap.Docker.Error == "" {
		t.Error("Error is empty, want error message")
	}
}

func TestCollectContainers(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var statsFetched []string

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = w.Write([]byte(`[
				{"Id":"c1","Names":["/web"],"Image":"nginx:1.27","State":"running","Status":"Up 1h"},
				{"Id":"c2","Names":["/job"],"Image":"busybox:latest","State":"exited","Status":"Exited (3) 5m ago"},
				{"Id":"c3","Names":["/flaky"],"Image":"app:v1","State":"restarting","Status":"Restarting"},
				{"Id":"c4","Names":["/api"],"Image":"api:v2","State":"running","Status":"Up 2h (unhealthy)"},
				{"Id":"c5deadbeef1234","Names":[],"Image":"worker:v1","State":"exited","Status":"Exited (137)"}
			]`))
		case "/containers/c1/json":
			_, _ = w.Write([]byte(`{"Name":"/web","RestartCount":0,"State":{"Status":"running","OOMKilled":false,"ExitCode":0,"Health":{"Status":"healthy"}}}`))
		case "/containers/c2/json":
			_, _ = w.Write([]byte(`{"Name":"/job","RestartCount":1,"State":{"Status":"exited","OOMKilled":false,"ExitCode":3}}`))
		case "/containers/c3/json":
			_, _ = w.Write([]byte(`{"Name":"/flaky","RestartCount":4,"State":{"Status":"restarting","OOMKilled":false,"ExitCode":1}}`))
		case "/containers/c4/json":
			_, _ = w.Write([]byte(`{"Name":"/api","RestartCount":2,"State":{"Status":"running","OOMKilled":false,"ExitCode":0,"Health":{"Status":"unhealthy"}}}`))
		case "/containers/c5deadbeef1234/json":
			_, _ = w.Write([]byte(`{"Name":"","RestartCount":0,"State":{"Status":"exited","OOMKilled":true,"ExitCode":137}}`))
		case "/containers/c1/stats", "/containers/c4/stats":
			mu.Lock()
			statsFetched = append(statsFetched, r.URL.Path)
			mu.Unlock()
			_, _ = w.Write([]byte(`{
				"cpu_stats":{"cpu_usage":{"total_usage":5000000000},"system_cpu_usage":2000000000,"online_cpus":2},
				"precpu_stats":{"cpu_usage":{"total_usage":4000000000},"system_cpu_usage":1000000000},
				"memory_stats":{"usage":104857600,"limit":536870912,"stats":{"inactive_file":4857600}}
			}`))
		default:
			if strings.HasSuffix(r.URL.Path, "/stats") {
				t.Errorf("stats unexpectedly requested for non-running container: %s", r.URL.Path)
			}
			http.NotFound(w, r)
		}
	}))

	c := New(config.Docker{Enabled: true, Socket: fd.socket, Timeout: config.Duration(2 * time.Second)})
	t.Cleanup(c.client.http.CloseIdleConnections)

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if snap.Docker == nil || !snap.Docker.Available {
		t.Fatalf("snap.Docker = %+v", snap.Docker)
	}
	if len(snap.Docker.Containers) != 5 {
		t.Fatalf("len(Containers) = %d, want 5", len(snap.Docker.Containers))
	}

	c1 := snap.Docker.Containers[0]
	if c1.Name != "web" || c1.Image != "nginx:1.27" || c1.State != "running" || c1.Health != "healthy" {
		t.Errorf("c1 = %+v", c1)
	}
	if math.Abs(c1.CPUUsageSeconds-5.0) > 1e-9 || math.Abs(c1.CPUPercent-200.0) > 1e-6 {
		t.Errorf("c1 cpu = %v s / %v%%", c1.CPUUsageSeconds, c1.CPUPercent)
	}
	if c1.MemoryWorkingSetBytes != 100000000 || c1.MemoryLimitBytes != 536870912 {
		t.Errorf("c1 mem = %d / %d", c1.MemoryWorkingSetBytes, c1.MemoryLimitBytes)
	}

	c2 := snap.Docker.Containers[1]
	if c2.Name != "job" || c2.State != "exited" || c2.ExitCode != 3 || c2.RestartCount != 1 {
		t.Errorf("c2 = %+v", c2)
	}

	c3 := snap.Docker.Containers[2]
	if c3.Name != "flaky" || c3.State != "restarting" || c3.RestartCount != 4 {
		t.Errorf("c3 = %+v", c3)
	}

	c4 := snap.Docker.Containers[3]
	if c4.Name != "api" || c4.Health != "unhealthy" || c4.RestartCount != 2 {
		t.Errorf("c4 = %+v", c4)
	}

	c5 := snap.Docker.Containers[4]
	if c5.Name != "c5deadbeef12" || !c5.OOMKilled || c5.ExitCode != 137 {
		t.Errorf("c5 = %+v", c5)
	}

	mu.Lock()
	fetchedCount := len(statsFetched)
	mu.Unlock()
	if fetchedCount != 2 {
		t.Errorf("statsFetched = %v, want 2 running containers", statsFetched)
	}
	for _, method := range fd.seenMethods() {
		if method != http.MethodGet {
			t.Errorf("saw non-GET method %q", method)
		}
	}
}

func TestCollectStatsErrorIsPerContainer(t *testing.T) {
	t.Parallel()

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = w.Write([]byte(`[
				{"Id":"c1","Names":["/ok"],"Image":"img","State":"running"},
				{"Id":"c2","Names":["/err"],"Image":"img","State":"running"}
			]`))
		case "/containers/c1/json", "/containers/c2/json":
			_, _ = w.Write([]byte(`{"State":{"Status":"running"}}`))
		case "/containers/c1/stats":
			_, _ = w.Write([]byte(`{"cpu_stats":{"cpu_usage":{"total_usage":2000000000}},"memory_stats":{"usage":4096}}`))
		case "/containers/c2/stats":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"stats unavailable"}`))
		default:
			http.NotFound(w, r)
		}
	}))

	c := New(config.Docker{Enabled: true, Socket: fd.socket, Timeout: config.Duration(2 * time.Second)})
	t.Cleanup(c.client.http.CloseIdleConnections)

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}

	c1 := snap.Docker.Containers[0]
	c2 := snap.Docker.Containers[1]
	if c1.StatsError != "" || c1.MemoryWorkingSetBytes != 4096 || c1.CPUUsageSeconds != 2 {
		t.Errorf("c1 unexpectedly affected: %+v", c1)
	}
	if !strings.Contains(c2.StatsError, "500") || !strings.Contains(c2.StatsError, "stats unavailable") {
		t.Errorf("c2.StatsError = %q, want 500 and message", c2.StatsError)
	}
}

func TestWorkingSetCgroupV1AndV2(t *testing.T) {
	t.Parallel()

	var v2 statsResp
	v2.MemoryStats.Usage = 1000
	v2.MemoryStats.Stats = map[string]uint64{"inactive_file": 250}
	if got := workingSet(v2); got != 750 {
		t.Errorf("cgroup v2 workingSet = %d, want 750", got)
	}

	var v1 statsResp
	v1.MemoryStats.Usage = 1000
	v1.MemoryStats.Stats = map[string]uint64{"total_inactive_file": 400}
	if got := workingSet(v1); got != 600 {
		t.Errorf("cgroup v1 workingSet = %d, want 600", got)
	}
}

func TestWorkingSetFloorsAtZero(t *testing.T) {
	t.Parallel()

	var st statsResp
	st.MemoryStats.Usage = 100
	st.MemoryStats.Stats = map[string]uint64{"inactive_file": 500}
	if got := workingSet(st); got != 0 {
		t.Errorf("workingSet = %d, want 0", got)
	}
}

func TestCPUPercent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		st   statsResp
		want float64
	}{
		{
			name: "50 percent across 2 CPUs equals 100",
			st: func() statsResp {
				var s statsResp
				s.PreCPUStats.CPUUsage.TotalUsage = 100
				s.CPUStats.CPUUsage.TotalUsage = 200
				s.PreCPUStats.SystemCPUUsage = 1000
				s.CPUStats.SystemCPUUsage = 1200
				s.CPUStats.OnlineCPUs = 2
				return s
			}(),
			want: 100,
		},
		{
			name: "zero system delta returns 0",
			st: func() statsResp {
				var s statsResp
				s.PreCPUStats.CPUUsage.TotalUsage = 100
				s.CPUStats.CPUUsage.TotalUsage = 200
				s.PreCPUStats.SystemCPUUsage = 1000
				s.CPUStats.SystemCPUUsage = 1000
				s.CPUStats.OnlineCPUs = 2
				return s
			}(),
			want: 0,
		},
		{
			name: "cpu counter reset returns 0",
			st: func() statsResp {
				var s statsResp
				s.PreCPUStats.CPUUsage.TotalUsage = 300
				s.CPUStats.CPUUsage.TotalUsage = 200
				s.PreCPUStats.SystemCPUUsage = 1000
				s.CPUStats.SystemCPUUsage = 1200
				s.CPUStats.OnlineCPUs = 2
				return s
			}(),
			want: 0,
		},
		{
			name: "falls back to percpu_usage length",
			st: func() statsResp {
				var s statsResp
				s.PreCPUStats.CPUUsage.TotalUsage = 100
				s.CPUStats.CPUUsage.TotalUsage = 150
				s.PreCPUStats.SystemCPUUsage = 1000
				s.CPUStats.SystemCPUUsage = 1200
				s.CPUStats.CPUUsage.PercpuUsage = []uint64{1, 2, 3, 4}
				return s
			}(),
			want: 100,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := cpuPercent(tc.st)
			if math.Abs(got-tc.want) > 1e-6 {
				t.Errorf("cpuPercent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCollectConcurrencyBounded(t *testing.T) {
	t.Parallel()

	const total = 20
	var list []containerSummary
	for i := range total {
		list = append(list, containerSummary{
			ID:    fmt.Sprintf("c%02d", i),
			Names: []string{fmt.Sprintf("/svc-%02d", i)},
			Image: "app:latest",
			State: "running",
		})
	}
	listJSON, err := json.Marshal(list)
	if err != nil {
		t.Fatalf("marshal list: %v", err)
	}

	var cur, maxSeen atomic.Int32
	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/json":
			_, _ = w.Write(listJSON)
		case strings.HasSuffix(r.URL.Path, "/json"):
			_, _ = w.Write([]byte(`{"State":{"Status":"running"}}`))
		case strings.HasSuffix(r.URL.Path, "/stats"):
			n := cur.Add(1)
			for {
				prev := maxSeen.Load()
				if n <= prev || maxSeen.CompareAndSwap(prev, n) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			cur.Add(-1)
			_, _ = w.Write([]byte(`{"memory_stats":{"usage":1024}}`))
		default:
			http.NotFound(w, r)
		}
	}))

	c := New(config.Docker{Enabled: true, Socket: fd.socket, Timeout: config.Duration(5 * time.Second)})
	t.Cleanup(c.client.http.CloseIdleConnections)

	var snap model.Snapshot
	if err := c.Collect(context.Background(), &snap); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if len(snap.Docker.Containers) != total {
		t.Fatalf("len(Containers) = %d, want %d", len(snap.Docker.Containers), total)
	}
	if got := maxSeen.Load(); got > maxConcurrentRequests {
		t.Fatalf("max concurrent stats requests = %d, want <= %d", got, maxConcurrentRequests)
	}
	if maxSeen.Load() < 2 {
		t.Logf("note: observed max concurrent = %d", maxSeen.Load())
	}
}

func TestCollectCancelledMidCollectReturnsCtxError(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fd := newFakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			_, _ = w.Write([]byte(`[{"Id":"c1","Names":["/a"],"State":"running"}]`))
			return
		}
		cancel()
		<-r.Context().Done()
	}))

	c := New(config.Docker{Enabled: true, Socket: fd.socket, Timeout: config.Duration(2 * time.Second)})
	t.Cleanup(c.client.http.CloseIdleConnections)

	var snap model.Snapshot
	err := c.Collect(ctx, &snap)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Collect = %v, want context.Canceled", err)
	}
}
