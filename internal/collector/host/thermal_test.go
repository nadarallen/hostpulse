package host

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nadarallen/hostpulse/internal/model"
)

func TestReadThermal(t *testing.T) {
	t.Parallel()

	got := readThermal(filepath.Join("testdata", "sys"))
	want := []model.Temperature{
		{Zone: "thermal_zone0", Type: "acpitz", Celsius: 45.25},
		{Zone: "thermal_zone1", Type: "x86_pkg_temp", Celsius: 52},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("readThermal(testdata/sys) = %+v, want %+v", got, want)
	}

	// Edge cases: zone without type gets ""; unreadable or malformed temp skipped; non-zone dir ignored.
	tmp := t.TempDir()
	thermalDir := filepath.Join(tmp, "class", "thermal")
	for _, dir := range []string{"thermal_zone0", "thermal_zone1", "thermal_zone2", "cooling_device0"} {
		if err := os.MkdirAll(filepath.Join(thermalDir, dir), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(thermalDir, "thermal_zone0", "temp"), []byte("38500\n"), 0o600); err != nil {
		t.Fatalf("write temp: %v", err)
	}
	if err := os.WriteFile(filepath.Join(thermalDir, "thermal_zone1", "temp"), []byte("not-a-number\n"), 0o600); err != nil {
		t.Fatalf("write bad temp: %v", err)
	}
	// thermal_zone2 has no temp file (unreadable/missing).

	gotTmp := readThermal(tmp)
	wantTmp := []model.Temperature{
		{Zone: "thermal_zone0", Type: "", Celsius: 38.5},
	}
	if !reflect.DeepEqual(gotTmp, wantTmp) {
		t.Errorf("readThermal(tmp) = %+v, want %+v", gotTmp, wantTmp)
	}
}

func TestReadThermalMissingDir(t *testing.T) {
	t.Parallel()

	if got := readThermal(filepath.Join(t.TempDir(), "missing")); got != nil {
		t.Errorf("readThermal(missing) = %+v, want nil", got)
	}
}
