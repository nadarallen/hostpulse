// Package check evaluates a Snapshot against configured thresholds and rules
// and formats human-readable and JSON health check reports.
package check

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

// Status represents a Nagios-compatible health check status.
type Status int

const (
	// OK indicates all evaluated checks passed (exit code 0).
	OK Status = iota
	// Warning indicates a degraded condition (exit code 1).
	Warning
	// Critical indicates a failing condition (exit code 2).
	Critical
	// Unknown indicates the check could not determine status (exit code 3).
	Unknown
)

// String returns the short uppercase label for s.
func (s Status) String() string {
	switch s {
	case OK:
		return "OK"
	case Warning:
		return "WARN"
	case Critical:
		return "CRIT"
	default:
		return "UNKNOWN"
	}
}

// MarshalText encodes s as its short string label ("OK", "WARN", "CRIT", "UNKNOWN").
func (s Status) MarshalText() ([]byte, error) {
	return []byte(s.String()), nil
}

// Result is a single named evaluation item in a check Report.
type Result struct {
	Name    string `json:"name"`
	Status  Status `json:"status"`
	Message string `json:"message"`
}

// Report aggregates individual check Results and the overall worst Status.
type Report struct {
	Status  Status   `json:"status"`
	Results []Result `json:"results"`
}

// Evaluate checks s against cfg thresholds and rules at time now.
func Evaluate(s *model.Snapshot, cfg config.Config, now time.Time) Report {
	if s == nil {
		return Report{
			Status: Unknown,
			Results: []Result{
				{Name: "snapshot", Status: Unknown, Message: "no snapshot available"},
			},
		}
	}

	results := []Result{}

	for _, cs := range s.Collectors {
		if !cs.Success {
			msg := cs.Error
			if msg == "" {
				msg = "collector failed"
			}
			results = append(results, Result{
				Name:    "collector:" + cs.Name,
				Status:  Warning,
				Message: msg,
			})
		}
	}

	results = append(results, evaluateHost(s.Host, cfg.Thresholds)...)
	results = append(results, evaluateDocker(s.Docker, cfg.Docker.Required)...)
	results = append(results, evaluateSystemd(s.Systemd)...)
	results = append(results, evaluateProbes(s.Probes, cfg.Thresholds.TLSExpiryDays, now)...)

	overall := OK
	for _, r := range results {
		overall = worstStatus(overall, r.Status)
	}

	return Report{
		Status:  overall,
		Results: results,
	}
}

func evaluateHost(h *model.Host, th config.Thresholds) []Result {
	if h == nil {
		return nil
	}

	results := make([]Result, 0, 2+len(h.Filesystems))

	if len(h.Errors) > 0 {
		results = append(results, Result{
			Name:    "host",
			Status:  Warning,
			Message: strings.Join(h.Errors, "; "),
		})
	}

	memStatus := evalHighThreshold(h.Memory.UsedPercent, th.MemoryUsedPercent)
	results = append(results, Result{
		Name:    "memory",
		Status:  memStatus,
		Message: fmt.Sprintf("%.1f%% used", h.Memory.UsedPercent),
	})

	if !hasPrefixError(h.Errors, "loadavg:") {
		loadPerCPU := h.Load.Load1
		if h.CPU.Count > 0 {
			loadPerCPU = h.Load.Load1 / float64(h.CPU.Count)
		}
		loadStatus := evalHighThreshold(loadPerCPU, th.LoadPerCPU)
		results = append(results, Result{
			Name:    "load",
			Status:  loadStatus,
			Message: fmt.Sprintf("load1=%.2f (%.2f per CPU, %d CPUs)", h.Load.Load1, loadPerCPU, h.CPU.Count),
		})
	}

	for _, fs := range h.Filesystems {
		name := "disk:" + fs.Mountpoint
		switch {
		case fs.Stuck:
			results = append(results, Result{
				Name:    name,
				Status:  Critical,
				Message: "filesystem statfs timed out (stuck)",
			})
		case fs.Error != "":
			results = append(results, Result{
				Name:    name,
				Status:  Warning,
				Message: fs.Error,
			})
		default:
			results = append(results, Result{
				Name:    name,
				Status:  evalHighThreshold(fs.UsedPercent, th.DiskUsedPercent),
				Message: fmt.Sprintf("%.1f%% used", fs.UsedPercent),
			})
		}
	}

	return results
}

func evaluateDocker(d *model.Docker, required bool) []Result {
	if d == nil {
		return nil
	}
	if !d.Available {
		st := OK
		if required {
			st = Critical
		}
		msg := "docker daemon unavailable"
		if d.Error != "" {
			msg += ": " + d.Error
		}
		return []Result{{Name: "docker", Status: st, Message: msg}}
	}

	if len(d.Containers) == 0 {
		return []Result{{Name: "docker", Status: OK, Message: "docker available (0 containers)"}}
	}

	results := make([]Result, 0, len(d.Containers))
	for _, ct := range d.Containers {
		st, msg := evaluateContainer(ct)
		results = append(results, Result{
			Name:    "container:" + ct.Name,
			Status:  st,
			Message: msg,
		})
	}
	return results
}

func evaluateContainer(ct model.Container) (Status, string) {
	switch {
	case ct.State == "restarting":
		return Critical, "container is restarting"
	case ct.Health == "unhealthy":
		return Critical, "container is unhealthy"
	case ct.OOMKilled && ct.State != "running":
		return Warning, "container was OOM-killed"
	case ct.State == "exited" && ct.ExitCode != 0:
		return Warning, fmt.Sprintf("container exited with code %d", ct.ExitCode)
	case ct.State == "dead":
		return Warning, "container is dead"
	default:
		if ct.Health != "" {
			return OK, fmt.Sprintf("%s (%s)", ct.State, ct.Health)
		}
		return OK, ct.State
	}
}

func evaluateSystemd(sd *model.Systemd) []Result {
	if sd == nil {
		return nil
	}
	if !sd.Available {
		msg := "systemd unavailable"
		if sd.Error != "" {
			msg += ": " + sd.Error
		}
		return []Result{{Name: "systemd", Status: Warning, Message: msg}}
	}
	if len(sd.FailedUnits) > 0 {
		return []Result{{
			Name:    "systemd",
			Status:  Critical,
			Message: fmt.Sprintf("%d failed unit(s): %s", len(sd.FailedUnits), strings.Join(sd.FailedUnits, ", ")),
		}}
	}
	return []Result{{Name: "systemd", Status: OK, Message: "0 failed units"}}
}

func evaluateProbes(probes []model.Probe, tlsThreshold config.Threshold, now time.Time) []Result {
	results := make([]Result, 0, len(probes)*2)
	for _, p := range probes {
		if p.Success {
			results = append(results, Result{
				Name:    "probe:" + p.Name,
				Status:  OK,
				Message: fmt.Sprintf("%s OK", p.Target),
			})
		} else {
			msg := fmt.Sprintf("%s failed", p.Target)
			if p.Error != "" {
				msg = fmt.Sprintf("%s: %s", p.Target, p.Error)
			}
			results = append(results, Result{
				Name:    "probe:" + p.Name,
				Status:  Critical,
				Message: msg,
			})
		}

		if p.TLSNotAfter != 0 {
			days := time.Unix(p.TLSNotAfter, 0).Sub(now).Hours() / 24.0
			tlsStatus := evalTLSExpiryThreshold(days, tlsThreshold)
			var msg string
			if days <= 0 {
				msg = fmt.Sprintf("%s certificate expired %.1f days ago", p.Target, -days)
			} else {
				msg = fmt.Sprintf("%s certificate expires in %.1f days", p.Target, days)
			}
			results = append(results, Result{
				Name:    "tls:" + p.Name,
				Status:  tlsStatus,
				Message: msg,
			})
		}
	}
	return results
}

func evalHighThreshold(val float64, t config.Threshold) Status {
	if t.Crit > 0 && val >= t.Crit {
		return Critical
	}
	if t.Warn > 0 && val >= t.Warn {
		return Warning
	}
	return OK
}

func evalTLSExpiryThreshold(days float64, t config.Threshold) Status {
	if days <= 0 {
		return Critical
	}
	if t.Crit > 0 && days <= t.Crit {
		return Critical
	}
	if t.Warn > 0 && days <= t.Warn {
		return Warning
	}
	return OK
}

func worstStatus(a, b Status) Status {
	if rank(b) > rank(a) {
		return b
	}
	return a
}

func rank(s Status) int {
	switch s {
	case OK:
		return 0
	case Warning:
		return 1
	case Unknown:
		return 2
	case Critical:
		return 3
	default:
		return 2
	}
}

// WriteText formats r as human-readable lines followed by a summary line.
func (r Report) WriteText(w io.Writer) error {
	var okCount, warnCount, critCount, unkCount int
	for _, res := range r.Results {
		name := sanitizeTextField(res.Name)
		msg := sanitizeTextField(res.Message)
		if _, err := fmt.Fprintf(w, "[%-4s] %s: %s\n", res.Status.String(), name, msg); err != nil {
			return err
		}
		switch res.Status {
		case OK:
			okCount++
		case Warning:
			warnCount++
		case Critical:
			critCount++
		default:
			unkCount++
		}
	}
	if unkCount > 0 {
		_, err := fmt.Fprintf(w, "Overall: %s (%d ok, %d warn, %d crit, %d unknown)\n", r.Status.String(), okCount, warnCount, critCount, unkCount)
		return err
	}
	_, err := fmt.Fprintf(w, "Overall: %s (%d ok, %d warn, %d crit)\n", r.Status.String(), okCount, warnCount, critCount)
	return err
}

func hasPrefixError(errs []string, prefix string) bool {
	for _, e := range errs {
		if strings.HasPrefix(e, prefix) {
			return true
		}
	}
	return false
}

func sanitizeTextField(s string) string {
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return strconv.Quote(s)
		}
	}
	return s
}

// WriteJSON encodes r as indented JSON with string status names.
func (r Report) WriteJSON(w io.Writer) error {
	if r.Results == nil {
		r.Results = []Result{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}
