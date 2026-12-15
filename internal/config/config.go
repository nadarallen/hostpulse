package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultListen           = "127.0.0.1:9877"
	defaultCacheTTL         = 5 * time.Second
	defaultCollectorTimeout = 15 * time.Second
	defaultStatfsTimeout    = 2 * time.Second
	defaultDockerTimeout    = 10 * time.Second
	defaultSystemdTimeout   = 5 * time.Second
	defaultProbeTimeout     = 5 * time.Second
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Config is the top-level hostpulse configuration.
type Config struct {
	Listen           string     `yaml:"listen"`
	CacheTTL         Duration   `yaml:"cache_ttl"`
	CollectorTimeout Duration   `yaml:"collector_timeout"`
	Log              Log        `yaml:"log"`
	Host             Host       `yaml:"host"`
	Docker           Docker     `yaml:"docker"`
	Systemd          Systemd    `yaml:"systemd"`
	Probes           []Probe    `yaml:"probes"`
	Thresholds       Thresholds `yaml:"thresholds"`
}

// Log configures structured logging via log/slog.
type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// SlogLevel maps Level to the corresponding slog.Level, defaulting to slog.LevelInfo.
func (l Log) SlogLevel() slog.Level {
	switch strings.ToLower(strings.TrimSpace(l.Level)) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// Host configures the host metrics collector.
type Host struct {
	Enabled           bool     `yaml:"enabled"`
	ProcPath          string   `yaml:"proc_path"`
	SysPath           string   `yaml:"sys_path"`
	RootfsPath        string   `yaml:"rootfs_path"`
	ExcludeInterfaces []string `yaml:"exclude_interfaces"`
	FSTypes           []string `yaml:"fs_types"`
	StatfsTimeout     Duration `yaml:"statfs_timeout"`
}

// Docker configures the Docker Engine API collector.
type Docker struct {
	Enabled  bool     `yaml:"enabled"`
	Socket   string   `yaml:"socket"`
	Timeout  Duration `yaml:"timeout"`
	Required bool     `yaml:"required"`
}

// Systemd configures the optional systemd failed-units collector.
type Systemd struct {
	Enabled       bool     `yaml:"enabled"`
	SystemctlPath string   `yaml:"systemctl_path"`
	Timeout       Duration `yaml:"timeout"`
}

// Probe configures an HTTP(S) or TCP endpoint check.
type Probe struct {
	Name               string     `yaml:"name"`
	Type               string     `yaml:"type"`
	Target             string     `yaml:"target"`
	Timeout            Duration   `yaml:"timeout"`
	ExpectedStatus     []int      `yaml:"expected_status"`
	InsecureSkipVerify bool       `yaml:"insecure_skip_verify"`
	BasicAuth          *BasicAuth `yaml:"basic_auth"`
	BearerTokenEnv     string     `yaml:"bearer_token_env"`
}

// BasicAuth configures HTTP basic authentication where the password is read from an environment variable.
type BasicAuth struct {
	Username    string `yaml:"username"`
	PasswordEnv string `yaml:"password_env"`
}

// Threshold defines warning and critical cutoffs; 0 disables a level.
type Threshold struct {
	Warn float64 `yaml:"warn"`
	Crit float64 `yaml:"crit"`
}

// Thresholds configures evaluation thresholds for the check command.
type Thresholds struct {
	MemoryUsedPercent Threshold `yaml:"memory_used_percent"`
	DiskUsedPercent   Threshold `yaml:"disk_used_percent"`
	LoadPerCPU        Threshold `yaml:"load_per_cpu"`
	TLSExpiryDays     Threshold `yaml:"tls_expiry_days"`
}

// Default returns a Config populated with built-in safe defaults.
func Default() Config {
	return Config{
		Listen:           defaultListen,
		CacheTTL:         Duration(defaultCacheTTL),
		CollectorTimeout: Duration(defaultCollectorTimeout),
		Log: Log{
			Level:  "info",
			Format: "text",
		},
		Host: Host{
			Enabled:           true,
			ProcPath:          "/proc",
			SysPath:           "/sys",
			RootfsPath:        "",
			ExcludeInterfaces: []string{"lo", "veth*", "docker*", "br-*"},
			FSTypes: []string{
				"ext2", "ext3", "ext4", "xfs", "btrfs", "vfat",
				"exfat", "ntfs", "ntfs3", "f2fs", "zfs", "fuseblk",
			},
			StatfsTimeout: Duration(defaultStatfsTimeout),
		},
		Docker: Docker{
			Enabled:  true,
			Socket:   "/var/run/docker.sock",
			Timeout:  Duration(defaultDockerTimeout),
			Required: false,
		},
		Systemd: Systemd{
			Enabled:       false,
			SystemctlPath: "systemctl",
			Timeout:       Duration(defaultSystemdTimeout),
		},
		Thresholds: Thresholds{
			MemoryUsedPercent: Threshold{Warn: 85, Crit: 95},
			DiskUsedPercent:   Threshold{Warn: 80, Crit: 90},
			LoadPerCPU:        Threshold{Warn: 1.5, Crit: 3},
			TLSExpiryDays:     Threshold{Warn: 14, Crit: 7},
		},
	}
}

// Parse decodes YAML bytes over Default() with strict unknown-key rejection and validates the result.
func Parse(data []byte) (Config, error) {
	data = bytes.TrimPrefix(data, utf8BOM)

	cfg := Default()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("decode yaml: %w", err)
	}

	if err := applyProbeTimeoutDefaults(data, &cfg); err != nil {
		return Config{}, err
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// applyProbeTimeoutDefaults sets the 5s default timeout on probes that omitted
// timeout (or set it to null) while preserving explicit timeout: 0 for Validate.
func applyProbeTimeoutDefaults(data []byte, cfg *Config) error {
	if len(cfg.Probes) == 0 {
		return nil
	}

	var probeNodes struct {
		Probes []map[string]yaml.Node `yaml:"probes"`
	}
	if err := yaml.Unmarshal(data, &probeNodes); err != nil {
		return fmt.Errorf("inspect probe timeouts: %w", err)
	}

	for i := range cfg.Probes {
		if i >= len(probeNodes.Probes) {
			break
		}
		node, ok := probeNodes.Probes[i]["timeout"]
		if !ok || node.Tag == "!!null" {
			cfg.Probes[i].Timeout = Duration(defaultProbeTimeout)
		}
	}
	return nil
}

// Load reads and parses the YAML configuration file at path.
func Load(path string) (Config, error) {
	// #nosec G304 -- config path is supplied directly by the operator via CLI flag.
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}
