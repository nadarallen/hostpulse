package host

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func readFixture(t *testing.T, rel string) []byte {
	t.Helper()
	// #nosec G304 -- test fixture path is constant relative path under testdata.
	data, err := os.ReadFile(filepath.Join("testdata", rel))
	if err != nil {
		t.Fatalf("read fixture %s: %v", rel, err)
	}
	return data
}

func TestParseStat(t *testing.T) {
	t.Parallel()

	sample, err := parseStat(readFixture(t, filepath.Join("proc", "stat")))
	if err != nil {
		t.Fatalf("parseStat failed: %v", err)
	}

	if sample.count != 4 {
		t.Errorf("count = %d, want 4", sample.count)
	}

	wantModes := map[string]float64{
		"user":    101321.53,
		"nice":    2906.96,
		"system":  30847.19,
		"idle":    468284.83,
		"iowait":  166.83,
		"irq":     0,
		"softirq": 251.95,
		"steal":   12.34,
	}
	for mode, want := range wantModes {
		got, ok := sample.times[mode]
		if !ok {
			t.Errorf("missing mode %q", mode)
			continue
		}
		if math.Abs(got-want) > 1e-6 {
			t.Errorf("times[%q] = %v, want %v", mode, got, want)
		}
	}
}

func TestParseStatMissingCPULine(t *testing.T) {
	t.Parallel()

	_, err := parseStat([]byte("cpu0 1 2 3 4\nintr 10\n"))
	if err == nil {
		t.Fatal("expected error when aggregate cpu line is missing")
	}

	_, err = parseStat([]byte("cpu 1 2 3\n"))
	if err == nil {
		t.Fatal("expected error when cpu line has too few fields")
	}
}

func TestParseLoad(t *testing.T) {
	t.Parallel()

	got, err := parseLoad(readFixture(t, filepath.Join("proc", "loadavg")))
	if err != nil {
		t.Fatalf("parseLoad failed: %v", err)
	}
	if got.Load1 != 0.42 || got.Load5 != 0.37 || got.Load15 != 0.25 {
		t.Errorf("got = %+v, want {0.42 0.37 0.25}", got)
	}
}

func TestParseLoadMalformed(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"", "0.1 0.2", "0.1 bad 0.3", "-1 0.2 0.3", "NaN 0.2 0.3"} {
		if _, err := parseLoad([]byte(raw)); err == nil {
			t.Errorf("parseLoad(%q) succeeded, want error", raw)
		}
	}
}

func TestParseUptime(t *testing.T) {
	t.Parallel()

	got, err := parseUptime(readFixture(t, filepath.Join("proc", "uptime")))
	if err != nil {
		t.Fatalf("parseUptime failed: %v", err)
	}
	if got != 123456.78 {
		t.Errorf("uptime = %v, want 123456.78", got)
	}

	for _, bad := range []string{"", "   \n", "abc 123", "-5 0"} {
		if _, err := parseUptime([]byte(bad)); err == nil {
			t.Errorf("parseUptime(%q) succeeded, want error", bad)
		}
	}
}

func TestParseMeminfo(t *testing.T) {
	t.Parallel()

	got, err := parseMeminfo(readFixture(t, filepath.Join("proc", "meminfo")))
	if err != nil {
		t.Fatalf("parseMeminfo failed: %v", err)
	}

	const kib = 1024
	if got.TotalBytes != 16384000*kib {
		t.Errorf("TotalBytes = %d, want %d", got.TotalBytes, uint64(16384000)*kib)
	}
	if got.AvailableBytes != 8192000*kib {
		t.Errorf("AvailableBytes = %d, want %d", got.AvailableBytes, uint64(8192000)*kib)
	}
	if got.UsedBytes != 8192000*kib {
		t.Errorf("UsedBytes = %d, want %d", got.UsedBytes, uint64(8192000)*kib)
	}
	if got.UsedPercent != 50 {
		t.Errorf("UsedPercent = %v, want 50", got.UsedPercent)
	}
	if got.SwapTotalBytes != 2097152*kib {
		t.Errorf("SwapTotalBytes = %d, want %d", got.SwapTotalBytes, uint64(2097152)*kib)
	}
	if got.SwapFreeBytes != 1048576*kib {
		t.Errorf("SwapFreeBytes = %d, want %d", got.SwapFreeBytes, uint64(1048576)*kib)
	}
}

func TestParseMeminfoNoMemAvailable(t *testing.T) {
	t.Parallel()

	raw := `MemTotal:       1000 kB
MemFree:         100 kB
Buffers:          50 kB
Cached:          150 kB
`
	got, err := parseMeminfo([]byte(raw))
	if err != nil {
		t.Fatalf("parseMeminfo failed: %v", err)
	}
	if got.AvailableBytes != 300*1024 {
		t.Errorf("AvailableBytes = %d, want %d", got.AvailableBytes, 300*1024)
	}
	if got.UsedBytes != 700*1024 {
		t.Errorf("UsedBytes = %d, want %d", got.UsedBytes, 700*1024)
	}
	if got.UsedPercent != 70 {
		t.Errorf("UsedPercent = %v, want 70", got.UsedPercent)
	}

	// Verify rounding to 2 decimals.
	raw2 := "MemTotal: 900 kB\nMemAvailable: 200 kB\n"
	got2, err := parseMeminfo([]byte(raw2))
	if err != nil {
		t.Fatalf("parseMeminfo failed: %v", err)
	}
	if got2.UsedPercent != 77.78 {
		t.Errorf("UsedPercent = %v, want 77.78", got2.UsedPercent)
	}

	if _, err := parseMeminfo([]byte("MemFree: 100 kB\n")); err == nil {
		t.Fatal("expected error when MemTotal is missing")
	}
}

func TestParseNetDev(t *testing.T) {
	t.Parallel()

	ifaces, err := parseNetDev(readFixture(t, filepath.Join("proc", "net", "dev")), []string{"lo", "veth*"})
	if err != nil {
		t.Fatalf("parseNetDev failed: %v", err)
	}
	if len(ifaces) != 2 {
		t.Fatalf("len(ifaces) = %d, want 2 (%+v)", len(ifaces), ifaces)
	}

	eth0 := ifaces[0]
	if eth0.Name != "eth0" {
		t.Errorf("ifaces[0].Name = %q, want eth0", eth0.Name)
	}
	if eth0.RxBytes != 18446744073709551000 || eth0.RxPackets != 50000 || eth0.RxErrors != 1 || eth0.RxDropped != 2 {
		t.Errorf("eth0 rx = %+v", eth0)
	}
	if eth0.TxBytes != 9876543210 || eth0.TxPackets != 40000 || eth0.TxErrors != 3 || eth0.TxDropped != 4 {
		t.Errorf("eth0 tx = %+v", eth0)
	}

	if ifaces[1].Name != "enp3s0.10-vlan" {
		t.Errorf("ifaces[1].Name = %q, want enp3s0.10-vlan", ifaces[1].Name)
	}
}

func TestCPUUsagePercent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		prev cpuSample
		cur  cpuSample
		want float64
	}{
		{
			name: "25 percent busy",
			prev: cpuSample{total: 100, idle: 80},
			cur:  cpuSample{total: 200, idle: 155},
			want: 25,
		},
		{
			name: "zero delta",
			prev: cpuSample{total: 100, idle: 80},
			cur:  cpuSample{total: 100, idle: 80},
			want: 0,
		},
		{
			name: "total counter reset",
			prev: cpuSample{total: 200, idle: 150},
			cur:  cpuSample{total: 100, idle: 80},
			want: 0,
		},
		{
			name: "idle counter reset",
			prev: cpuSample{total: 100, idle: 80},
			cur:  cpuSample{total: 200, idle: 70},
			want: 0,
		},
		{
			name: "clamped to 100",
			prev: cpuSample{total: 100, idle: 50},
			cur:  cpuSample{total: 200, idle: 50},
			want: 100,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := cpuUsagePercent(tc.prev, tc.cur)
			if math.Abs(got-tc.want) > 1e-6 {
				t.Errorf("cpuUsagePercent = %v, want %v", got, tc.want)
			}
		})
	}
}
