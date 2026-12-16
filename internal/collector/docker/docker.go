package docker

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

const maxConcurrentRequests = 8

// Collector gathers Docker daemon availability and per-container metrics via GET requests.
type Collector struct {
	cfg    config.Docker
	client *client
}

// New constructs a Docker Collector from cfg.
func New(cfg config.Docker) *Collector {
	return &Collector{
		cfg:    cfg,
		client: newClient(cfg.Socket, cfg.Timeout.Std()),
	}
}

// Name returns "docker".
func (c *Collector) Name() string {
	return "docker"
}

type containerSummary struct {
	ID     string   `json:"Id"`
	Names  []string `json:"Names"`
	Image  string   `json:"Image"`
	State  string   `json:"State"`
	Status string   `json:"Status"`
}

type inspectResp struct {
	Name         string `json:"Name"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status    string `json:"Status"`
		OOMKilled bool   `json:"OOMKilled"`
		ExitCode  int    `json:"ExitCode"`
		Health    *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
}

type cpuStats struct {
	CPUUsage struct {
		TotalUsage  uint64   `json:"total_usage"`
		PercpuUsage []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	SystemCPUUsage uint64 `json:"system_cpu_usage"`
	OnlineCPUs     uint32 `json:"online_cpus"`
}

type statsResp struct {
	CPUStats    cpuStats `json:"cpu_stats"`
	PreCPUStats cpuStats `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

// Collect queries the Docker Engine API over a unix socket and populates s.Docker.
// When the daemon is unreachable, Available is set to false and nil is returned.
func (c *Collector) Collect(ctx context.Context, s *model.Snapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	var summaries []containerSummary
	if err := c.client.get(ctx, "/containers/json?all=1", &summaries); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		s.Docker = &model.Docker{
			Available:  false,
			Error:      err.Error(),
			Containers: []model.Container{},
		}
		return nil
	}

	containers := make([]model.Container, len(summaries))
	sem := make(chan struct{}, maxConcurrentRequests)
	var wg sync.WaitGroup

	for i, sum := range summaries {
		wg.Add(1)
		go func(idx int, summary containerSummary) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			containers[idx] = c.collectOne(ctx, summary)
		}(i, sum)
	}

	wg.Wait()

	if err := ctx.Err(); err != nil {
		return err
	}

	s.Docker = &model.Docker{
		Available:  true,
		Containers: containers,
	}
	return nil
}

func (c *Collector) collectOne(ctx context.Context, sum containerSummary) model.Container {
	name := containerName(sum.Names, sum.ID)
	ct := model.Container{
		ID:     sum.ID,
		Name:   name,
		Image:  sum.Image,
		State:  sum.State,
		Status: sum.Status,
	}

	escapedID := url.PathEscape(sum.ID)
	var inspect inspectResp
	if err := c.client.get(ctx, fmt.Sprintf("/containers/%s/json", escapedID), &inspect); err != nil {
		ct.StatsError = err.Error()
		return ct
	}

	ct.RestartCount = inspect.RestartCount
	ct.OOMKilled = inspect.State.OOMKilled
	ct.ExitCode = inspect.State.ExitCode
	if inspect.State.Status != "" {
		ct.State = inspect.State.Status
	}
	if inspect.State.Health != nil {
		ct.Health = inspect.State.Health.Status
	}
	if ct.Name == "" && inspect.Name != "" {
		ct.Name = strings.TrimPrefix(inspect.Name, "/")
	}

	if ct.State != "running" {
		return ct
	}

	var st statsResp
	// one-shot=true returns a single stats sample without waiting for a 1s delta;
	// Docker commonly leaves precpu_stats zeroed here, so cpuPercent reflects the
	// lifetime CPU-to-system ratio rather than a current interval percentage.
	if err := c.client.get(ctx, fmt.Sprintf("/containers/%s/stats?stream=false&one-shot=true", escapedID), &st); err != nil {
		ct.StatsError = err.Error()
		return ct
	}

	ct.CPUUsageSeconds = cpuSecondsTotal(st)
	ct.CPUPercent = cpuPercent(st)
	ct.MemoryWorkingSetBytes = workingSet(st)
	ct.MemoryLimitBytes = st.MemoryStats.Limit
	return ct
}

func containerName(names []string, id string) string {
	for _, n := range names {
		trimmed := strings.TrimPrefix(n, "/")
		if trimmed != "" {
			return trimmed
		}
	}
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func cpuSecondsTotal(st statsResp) float64 {
	return float64(st.CPUStats.CPUUsage.TotalUsage) / 1e9
}

// cpuPercent computes the percentage from CPU/system usage deltas; with one-shot=true
// and zeroed precpu_stats, this evaluates to the lifetime CPU-to-system ratio.
func cpuPercent(st statsResp) float64 {
	if st.CPUStats.CPUUsage.TotalUsage <= st.PreCPUStats.CPUUsage.TotalUsage ||
		st.CPUStats.SystemCPUUsage <= st.PreCPUStats.SystemCPUUsage {
		return 0
	}
	cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(st.CPUStats.SystemCPUUsage - st.PreCPUStats.SystemCPUUsage)
	if systemDelta <= 0 {
		return 0
	}

	cpus := int(st.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = len(st.CPUStats.CPUUsage.PercpuUsage)
	}
	if cpus == 0 {
		cpus = 1
	}
	return (cpuDelta / systemDelta) * float64(cpus) * 100.0
}

func workingSet(st statsResp) uint64 {
	var inactive uint64
	if v, ok := st.MemoryStats.Stats["inactive_file"]; ok {
		inactive = v
	} else if v, ok := st.MemoryStats.Stats["total_inactive_file"]; ok {
		inactive = v
	}
	if st.MemoryStats.Usage <= inactive {
		return 0
	}
	return st.MemoryStats.Usage - inactive
}
