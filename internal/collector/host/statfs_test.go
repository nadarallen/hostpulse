package host

import (
	"syscall"
	"testing"
)

func TestStatfsUsesFragmentSize(t *testing.T) {
	t.Parallel()

	raw := syscall.Statfs_t{
		Bsize:  4096,
		Frsize: 1024,
		Blocks: 100,
		Bfree:  50,
		Bavail: 40,
	}
	got := statfsFromRaw(raw)
	if got.Size != 102400 || got.Free != 51200 || got.Avail != 40960 {
		t.Errorf("statfsFromRaw = %+v, want {Size:102400 Free:51200 Avail:40960}", got)
	}

	// Fallback to Bsize when Frsize is 0.
	rawFallback := syscall.Statfs_t{
		Bsize:  4096,
		Frsize: 0,
		Blocks: 10,
		Bfree:  5,
		Bavail: 4,
	}
	gotFallback := statfsFromRaw(rawFallback)
	if gotFallback.Size != 40960 || gotFallback.Free != 20480 || gotFallback.Avail != 16384 {
		t.Errorf("fallback statfsFromRaw = %+v, want {Size:40960 Free:20480 Avail:16384}", gotFallback)
	}
}

func TestUsedPercentMatchesDf(t *testing.T) {
	t.Parallel()

	got := usedPercent(FSStats{Size: 100, Free: 30, Avail: 20})
	if got != 77.78 {
		t.Errorf("usedPercent = %v, want 77.78", got)
	}

	if zero := usedPercent(FSStats{}); zero != 0 {
		t.Errorf("usedPercent(zero) = %v, want 0", zero)
	}
}
