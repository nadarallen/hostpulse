// Package host collects operating-system metrics from /proc, /sys, and statfs.
package host

import (
	"errors"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"

	"github.com/nadarallen/hostpulse/internal/model"
)

const userHZ = 100.0

var cpuModeNames = []string{
	"user",
	"nice",
	"system",
	"idle",
	"iowait",
	"irq",
	"softirq",
	"steal",
}

type cpuSample struct {
	times map[string]float64
	total float64
	idle  float64
	count int
}

func parseStat(data []byte) (cpuSample, error) {
	var sample cpuSample
	var foundCPU bool

	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}

		label := fields[0]
		if label == "cpu" {
			if len(fields) < 5 {
				return cpuSample{}, fmt.Errorf("parse /proc/stat: expected at least 4 cpu fields, got %d", len(fields)-1)
			}

			times := make(map[string]float64, len(cpuModeNames))
			var total float64
			for i, mode := range cpuModeNames {
				if i+1 >= len(fields) {
					break
				}
				ticks, err := strconv.ParseUint(fields[i+1], 10, 64)
				if err != nil {
					return cpuSample{}, fmt.Errorf("parse /proc/stat field %s: %w", mode, err)
				}
				secs := float64(ticks) / userHZ
				times[mode] = secs
				total += secs
			}

			sample.times = times
			sample.total = total
			sample.idle = times["idle"] + times["iowait"]
			foundCPU = true
			continue
		}

		if isCPUCoresLabel(label) {
			sample.count++
		}
	}

	if !foundCPU {
		return cpuSample{}, errors.New("parse /proc/stat: missing aggregate cpu line")
	}
	return sample, nil
}

func isCPUCoresLabel(label string) bool {
	if len(label) <= 3 || !strings.HasPrefix(label, "cpu") {
		return false
	}
	for i := 3; i < len(label); i++ {
		if label[i] < '0' || label[i] > '9' {
			return false
		}
	}
	return true
}

func cpuUsagePercent(prev, cur cpuSample) float64 {
	if cur.total < prev.total || cur.idle < prev.idle {
		return 0
	}
	totalDelta := cur.total - prev.total
	if totalDelta <= 0 {
		return 0
	}
	idleDelta := cur.idle - prev.idle
	pct := ((totalDelta - idleDelta) / totalDelta) * 100
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func parseLoad(data []byte) (model.Load, error) {
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return model.Load{}, fmt.Errorf("parse /proc/loadavg: expected at least 3 fields, got %d", len(fields))
	}

	vals := make([]float64, 3)
	for i := range 3 {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return model.Load{}, fmt.Errorf("parse /proc/loadavg field %d (%q)", i+1, fields[i])
		}
		vals[i] = v
	}

	return model.Load{
		Load1:  vals[0],
		Load5:  vals[1],
		Load15: vals[2],
	}, nil
}

func parseUptime(data []byte) (float64, error) {
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0, errors.New("parse /proc/uptime: empty input")
	}

	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, fmt.Errorf("parse /proc/uptime value %q", fields[0])
	}
	return v, nil
}

func parseMeminfo(data []byte) (model.Memory, error) {
	var (
		totalKB      uint64
		freeKB       uint64
		availableKB  uint64
		buffersKB    uint64
		cachedKB     uint64
		swapTotalKB  uint64
		swapFreeKB   uint64
		hasTotal     bool
		hasAvailable bool
	)

	for line := range strings.SplitSeq(string(data), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		val, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}

		switch strings.TrimSpace(key) {
		case "MemTotal":
			totalKB = val
			hasTotal = true
		case "MemFree":
			freeKB = val
		case "MemAvailable":
			availableKB = val
			hasAvailable = true
		case "Buffers":
			buffersKB = val
		case "Cached":
			cachedKB = val
		case "SwapTotal":
			swapTotalKB = val
		case "SwapFree":
			swapFreeKB = val
		}
	}

	if !hasTotal {
		return model.Memory{}, errors.New("parse /proc/meminfo: missing MemTotal")
	}

	if !hasAvailable {
		availableKB = freeKB + buffersKB + cachedKB
	}

	totalBytes := totalKB * 1024
	availBytes := min(availableKB*1024, totalBytes)
	usedBytes := totalBytes - availBytes

	var usedPct float64
	if totalBytes > 0 {
		usedPct = math.Round((float64(usedBytes)/float64(totalBytes))*10000) / 100
	}

	return model.Memory{
		TotalBytes:     totalBytes,
		AvailableBytes: availBytes,
		UsedBytes:      usedBytes,
		UsedPercent:    usedPct,
		SwapTotalBytes: swapTotalKB * 1024,
		SwapFreeBytes:  swapFreeKB * 1024,
	}, nil
}

func parseNetDev(data []byte, exclude []string) ([]model.NetInterface, error) {
	lines := strings.Split(string(data), "\n")
	if len(lines) < 2 {
		return nil, errors.New("parse /proc/net/dev: missing header lines")
	}

	ifaces := []model.NetInterface{}
	for _, line := range lines[2:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("parse /proc/net/dev: malformed line %q", line)
		}
		name = strings.TrimSpace(name)

		excluded, err := matchesAny(exclude, name)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev: %w", err)
		}
		if excluded {
			continue
		}

		fields := strings.Fields(rest)
		if len(fields) < 16 {
			return nil, fmt.Errorf("parse /proc/net/dev interface %q: expected at least 16 fields, got %d", name, len(fields))
		}

		rxBytes, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q rx_bytes: %w", name, err)
		}
		rxPackets, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q rx_packets: %w", name, err)
		}
		rxErrors, err := strconv.ParseUint(fields[2], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q rx_errors: %w", name, err)
		}
		rxDropped, err := strconv.ParseUint(fields[3], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q rx_dropped: %w", name, err)
		}
		txBytes, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q tx_bytes: %w", name, err)
		}
		txPackets, err := strconv.ParseUint(fields[9], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q tx_packets: %w", name, err)
		}
		txErrors, err := strconv.ParseUint(fields[10], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q tx_errors: %w", name, err)
		}
		txDropped, err := strconv.ParseUint(fields[11], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse /proc/net/dev %q tx_dropped: %w", name, err)
		}

		ifaces = append(ifaces, model.NetInterface{
			Name:      name,
			RxBytes:   rxBytes,
			RxPackets: rxPackets,
			RxErrors:  rxErrors,
			RxDropped: rxDropped,
			TxBytes:   txBytes,
			TxPackets: txPackets,
			TxErrors:  txErrors,
			TxDropped: txDropped,
		})
	}

	return ifaces, nil
}

func matchesAny(patterns []string, name string) (bool, error) {
	for _, pat := range patterns {
		matched, err := path.Match(pat, name)
		if err != nil {
			return false, fmt.Errorf("invalid exclude pattern %q: %w", pat, err)
		}
		if matched {
			return true, nil
		}
	}
	return false, nil
}
