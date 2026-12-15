// Package config handles hostpulse configuration loading, defaults, and validation.
package config

import (
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration wraps time.Duration for YAML decoding of duration strings (such as "5s"
// or "1m30s") and bare 0, while rejecting non-zero unitless numbers.
type Duration time.Duration

// UnmarshalYAML decodes a YAML duration string or bare 0 into d. YAML null leaves d unchanged.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("duration must be a string or 0")
	}

	switch n.Tag {
	case "!!null":
		return nil
	case "!!int", "!!float":
		if n.Value == "0" {
			*d = 0
			return nil
		}
		return fmt.Errorf("duration %s must include a unit: add a unit (e.g. %ss)", n.Value, n.Value)
	case "!!str":
		if n.Value == "0" {
			*d = 0
			return nil
		}
		parsed, err := time.ParseDuration(n.Value)
		if err != nil {
			return fmt.Errorf("parse duration %q: %w", n.Value, err)
		}
		*d = Duration(parsed)
		return nil
	default:
		return fmt.Errorf("duration must be a string or 0 (got %s)", n.Value)
	}
}

// MarshalYAML encodes d as a Go duration string such as "5s".
func (d Duration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

// Std returns d as a standard library time.Duration.
func (d Duration) Std() time.Duration {
	return time.Duration(d)
}

// String returns the standard duration string representation of d.
func (d Duration) String() string {
	return time.Duration(d).String()
}
