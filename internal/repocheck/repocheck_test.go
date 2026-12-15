package repocheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/metrics"
)

var metricIdentRe = regexp.MustCompile(`hostpulse_[a-z0-9_]+`)

func TestDockerfileDefaultIsLoopback(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "Dockerfile")
	// #nosec G304 -- constant relative path to repository Dockerfile.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var sawCMD, sawNonRootUser bool
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		upper := strings.ToUpper(trimmed)
		if strings.HasPrefix(upper, "CMD ") || strings.HasPrefix(upper, "CMD[") {
			sawCMD = true
			if strings.Contains(trimmed, "0.0.0.0") {
				t.Errorf("Dockerfile CMD must not bind 0.0.0.0: %s", trimmed)
			}
		}
		if strings.HasPrefix(upper, "USER ") {
			user := strings.TrimSpace(trimmed[len("USER "):])
			if user != "" && user != "root" && user != "0" && !strings.HasPrefix(user, "0:") && !strings.HasPrefix(user, "root:") {
				sawNonRootUser = true
			} else {
				t.Errorf("Dockerfile USER must be non-root, got %q", user)
			}
		}
	}

	if !sawCMD {
		t.Error("Dockerfile missing CMD instruction")
	}
	if !sawNonRootUser {
		t.Error("Dockerfile missing non-root USER instruction")
	}
}

func TestDashboardUsesKnownMetrics(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "deploy", "grafana", "dashboards", "hostpulse.json")
	// #nosec G304 -- constant relative path to repository dashboard.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal dashboard JSON: %v", err)
	}

	var exprs []string
	collectExprs(doc, &exprs)
	if len(exprs) == 0 {
		t.Fatal("dashboard has no expr queries")
	}

	seen := make(map[string]struct{})
	for _, expr := range exprs {
		for _, m := range metricIdentRe.FindAllString(expr, -1) {
			seen[m] = struct{}{}
			if !slices.Contains(metrics.Names, m) {
				t.Errorf("dashboard expr %q references unknown metric %q", expr, m)
			}
		}
	}
	if len(seen) < 10 {
		t.Errorf("dashboard only referenced %d distinct metrics, expected >= 10", len(seen))
	}
}

func collectExprs(v any, out *[]string) {
	switch node := v.(type) {
	case map[string]any:
		for k, val := range node {
			if k == "expr" {
				if s, ok := val.(string); ok {
					*out = append(*out, s)
				}
				continue
			}
			collectExprs(val, out)
		}
	case []any:
		for _, item := range node {
			collectExprs(item, out)
		}
	}
}

func TestComposeRequiresGrafanaPassword(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "docker-compose.yml")
	// #nosec G304 -- constant relative path to repository docker-compose.yml.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(data)
	if !strings.Contains(text, "GRAFANA_ADMIN_PASSWORD:?") {
		t.Error("docker-compose.yml must require GRAFANA_ADMIN_PASSWORD using ':?'")
	}
	if strings.Contains(text, ":-admin") {
		t.Error("docker-compose.yml must not default Grafana password to admin")
	}

	composeCfgPath := filepath.Join("..", "..", "deploy", "hostpulse.compose.yaml")
	if _, err := config.Load(composeCfgPath); err != nil {
		t.Errorf("deploy/hostpulse.compose.yaml failed config.Load: %v", err)
	}
}

func TestComposeNoLatestTags(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "docker-compose.yml")
	// #nosec G304 -- constant relative path to repository docker-compose.yml.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var compose struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Fatalf("unmarshal compose yaml: %v", err)
	}
	if len(compose.Services) == 0 {
		t.Fatal("docker-compose.yml defines no services")
	}

	for name, svc := range compose.Services {
		if svc.Image == "" {
			continue
		}
		_, tag, hasTag := strings.Cut(svc.Image, ":")
		if !hasTag || tag == "" || tag == "latest" {
			t.Errorf("service %q image %q must use a pinned non-latest tag", name, svc.Image)
		}
	}
}
