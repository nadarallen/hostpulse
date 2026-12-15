package host

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nadarallen/hostpulse/internal/model"
)

func readThermal(sysPath string) []model.Temperature {
	thermalDir := filepath.Join(sysPath, "class", "thermal")
	entries, err := os.ReadDir(thermalDir)
	if err != nil {
		return nil
	}

	var temps []model.Temperature
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "thermal_zone") {
			continue
		}

		zoneDir := filepath.Join(thermalDir, name)
		rawTemp, err := os.ReadFile(filepath.Join(zoneDir, "temp"))
		if err != nil {
			continue
		}
		milli, err := strconv.ParseInt(strings.TrimSpace(string(rawTemp)), 10, 64)
		if err != nil {
			continue
		}

		var zoneType string
		if rawType, err := os.ReadFile(filepath.Join(zoneDir, "type")); err == nil {
			zoneType = strings.TrimSpace(string(rawType))
		}

		temps = append(temps, model.Temperature{
			Zone:    name,
			Type:    zoneType,
			Celsius: float64(milli) / 1000.0,
		})
	}

	return temps
}
