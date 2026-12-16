package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
)

var (
	probeNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	envVarRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Validate checks every configuration field and returns all problems joined via errors.Join.
func (c Config) Validate() error {
	var errs []error

	if err := ValidateListen(c.Listen); err != nil {
		errs = append(errs, err)
	}

	errs = append(errs, c.validateDurations()...)
	errs = append(errs, c.Log.validate()...)
	errs = append(errs, c.Host.validate()...)
	errs = append(errs, validateProbes(c.Probes, c.CollectorTimeout)...)
	errs = append(errs, c.Thresholds.validate()...)

	return errors.Join(errs...)
}

// ValidateListen checks that addr is a valid host:port with a numeric port in 1..65535.
func ValidateListen(addr string) error {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen: must be host:port: %w", err)
	}
	if err := validatePort(portStr); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return nil
}

func validatePort(portStr string) error {
	if portStr == "" {
		return errors.New("port must be between 1 and 65535")
	}
	for i := range len(portStr) {
		if portStr[i] < '0' || portStr[i] > '9' {
			return errors.New("port must be numeric between 1 and 65535")
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	return nil
}

func validateSubTimeout(key string, sub, collectorTimeout Duration) []error {
	if sub <= 0 {
		return []error{fmt.Errorf("%s: must be > 0", key)}
	}
	if collectorTimeout > 0 && sub >= collectorTimeout {
		return []error{fmt.Errorf("%s: %s must be less than collector_timeout (%s)", key, sub, collectorTimeout)}
	}
	return nil
}

func (c Config) validateDurations() []error {
	var errs []error
	if c.CacheTTL < 0 {
		errs = append(errs, errors.New("cache_ttl: must be >= 0"))
	}
	if c.CollectorTimeout <= 0 {
		errs = append(errs, errors.New("collector_timeout: must be > 0"))
	}
	errs = append(errs, validateSubTimeout("host.statfs_timeout", c.Host.StatfsTimeout, c.CollectorTimeout)...)
	errs = append(errs, validateSubTimeout("docker.timeout", c.Docker.Timeout, c.CollectorTimeout)...)
	errs = append(errs, validateSubTimeout("systemd.timeout", c.Systemd.Timeout, c.CollectorTimeout)...)
	return errs
}

func (l Log) validate() []error {
	var errs []error
	switch l.Level {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("log.level: must be one of debug, info, warn, error (got %q)", l.Level))
	}
	switch l.Format {
	case "text", "json":
	default:
		errs = append(errs, fmt.Errorf("log.format: must be one of text, json (got %q)", l.Format))
	}
	return errs
}

func (h Host) validate() []error {
	var errs []error
	for i, pat := range h.ExcludeInterfaces {
		if _, err := path.Match(pat, ""); err != nil {
			errs = append(errs, fmt.Errorf("host.exclude_interfaces[%d]: invalid pattern %q: %w", i, pat, err))
		}
	}
	return errs
}

func validateProbes(probes []Probe, collectorTimeout Duration) []error {
	var errs []error
	seen := make(map[string]struct{}, len(probes))

	for i, p := range probes {
		prefix := fmt.Sprintf("probes[%d]", i)

		if p.Name == "" {
			errs = append(errs, fmt.Errorf("%s.name: must not be empty", prefix))
		} else if !probeNameRe.MatchString(p.Name) {
			errs = append(errs, fmt.Errorf("%s.name: %q must match %s", prefix, p.Name, probeNameRe.String()))
		} else if _, dup := seen[p.Name]; dup {
			errs = append(errs, fmt.Errorf("%s.name: duplicate probe name %q", prefix, p.Name))
		} else {
			seen[p.Name] = struct{}{}
		}

		errs = append(errs, validateSubTimeout(prefix+".timeout", p.Timeout, collectorTimeout)...)

		switch p.Type {
		case "http":
			errs = append(errs, validateHTTPProbe(prefix, p)...)
		case "tcp":
			errs = append(errs, validateTCPProbe(prefix, p)...)
		default:
			errs = append(errs, fmt.Errorf("%s.type: must be http or tcp (got %q)", prefix, p.Type))
		}
	}
	return errs
}

func validateHTTPProbe(prefix string, p Probe) []error {
	var errs []error

	u, err := url.Parse(p.Target)
	if err != nil {
		// Unwrap *url.Error so invalid URLs that include credentials never echo p.Target.
		var ue *url.Error
		if errors.As(err, &ue) {
			errs = append(errs, fmt.Errorf("%s.target: invalid URL: %w", prefix, ue.Err))
		} else {
			errs = append(errs, fmt.Errorf("%s.target: invalid URL", prefix))
		}
	} else {
		if u.User != nil {
			errs = append(errs, fmt.Errorf("%s.target: credentials in the URL are not allowed; use basic_auth.password_env or bearer_token_env", prefix))
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			errs = append(errs, fmt.Errorf("%s.target: scheme must be http or https", prefix))
		}
		if u.Host == "" || u.Hostname() == "" {
			errs = append(errs, fmt.Errorf("%s.target: host must not be empty", prefix))
		}
	}

	for j, code := range p.ExpectedStatus {
		if code < 100 || code > 599 {
			errs = append(errs, fmt.Errorf("%s.expected_status[%d]: %d must be between 100 and 599", prefix, j, code))
		}
	}

	if p.BasicAuth != nil && p.BearerTokenEnv != "" {
		errs = append(errs, fmt.Errorf("%s: basic_auth and bearer_token_env cannot both be set", prefix))
	}
	if p.BasicAuth != nil && !envVarRe.MatchString(p.BasicAuth.PasswordEnv) {
		errs = append(errs, fmt.Errorf("%s.basic_auth.password_env: %q must match %s", prefix, p.BasicAuth.PasswordEnv, envVarRe.String()))
	}
	if p.BearerTokenEnv != "" && !envVarRe.MatchString(p.BearerTokenEnv) {
		errs = append(errs, fmt.Errorf("%s.bearer_token_env: %q must match %s", prefix, p.BearerTokenEnv, envVarRe.String()))
	}

	return errs
}

func validateTCPProbe(prefix string, p Probe) []error {
	var errs []error

	host, portStr, err := net.SplitHostPort(p.Target)
	if err != nil {
		errs = append(errs, fmt.Errorf("%s.target: must be host:port: %w", prefix, err))
	} else {
		if host == "" {
			errs = append(errs, fmt.Errorf("%s.target: host must not be empty", prefix))
		}
		if err := validatePort(portStr); err != nil {
			errs = append(errs, fmt.Errorf("%s.target: %w", prefix, err))
		}
	}

	if len(p.ExpectedStatus) > 0 {
		errs = append(errs, fmt.Errorf("%s.expected_status: not supported for tcp probes", prefix))
	}
	if p.BasicAuth != nil {
		errs = append(errs, fmt.Errorf("%s.basic_auth: not supported for tcp probes", prefix))
	}
	if p.BearerTokenEnv != "" {
		errs = append(errs, fmt.Errorf("%s.bearer_token_env: not supported for tcp probes", prefix))
	}
	if p.InsecureSkipVerify {
		errs = append(errs, fmt.Errorf("%s.insecure_skip_verify: not supported for tcp probes", prefix))
	}

	return errs
}

func (ts Thresholds) validate() []error {
	var errs []error
	errs = append(errs, validateThreshold("thresholds.memory_used_percent", ts.MemoryUsedPercent, true)...)
	errs = append(errs, validateThreshold("thresholds.disk_used_percent", ts.DiskUsedPercent, true)...)
	errs = append(errs, validateThreshold("thresholds.load_per_cpu", ts.LoadPerCPU, true)...)
	errs = append(errs, validateThreshold("thresholds.tls_expiry_days", ts.TLSExpiryDays, false)...)
	return errs
}

func validateThreshold(prefix string, t Threshold, higherIsWorse bool) []error {
	var errs []error
	warnValid := isFiniteNonNegative(t.Warn)
	critValid := isFiniteNonNegative(t.Crit)

	if !warnValid {
		errs = append(errs, fmt.Errorf("%s.warn: must be a finite number >= 0", prefix))
	}
	if !critValid {
		errs = append(errs, fmt.Errorf("%s.crit: must be a finite number >= 0", prefix))
	}
	if warnValid && critValid && t.Warn > 0 && t.Crit > 0 {
		if higherIsWorse && t.Warn > t.Crit {
			errs = append(errs, fmt.Errorf("%s: warn (%g) must be <= crit (%g)", prefix, t.Warn, t.Crit))
		}
		if !higherIsWorse && t.Warn < t.Crit {
			errs = append(errs, fmt.Errorf("%s: warn (%g) must be >= crit (%g)", prefix, t.Warn, t.Crit))
		}
	}
	return errs
}

func isFiniteNonNegative(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}
