//go:build linux

package host

import (
	"fmt"
	"syscall"
)

func statfsOS(path string) (FSStats, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return FSStats{}, fmt.Errorf("statfs %s: %w", path, err)
	}
	return statfsFromRaw(st), nil
}

func statfsFromRaw(st syscall.Statfs_t) FSStats {
	unit := st.Frsize
	if unit == 0 {
		unit = st.Bsize
	}
	if unit <= 0 {
		return FSStats{}
	}
	u := uint64(unit)
	return FSStats{
		Size:  st.Blocks * u,
		Free:  st.Bfree * u,
		Avail: st.Bavail * u,
	}
}
