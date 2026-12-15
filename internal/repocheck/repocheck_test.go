package repocheck

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/metrics"
)

var (
	metricIdentRe  = regexp.MustCompile(`hostpulse_[a-z0-9_]+`)
	mdLinkRe       = regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
	homePathTextRe = regexp.MustCompile(`/(home|Users)/[a-z]+/`)
)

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

func TestDocsLinksResolve(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	var mdFiles []string

	rootEntries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", root, err)
	}
	for _, entry := range rootEntries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			mdFiles = append(mdFiles, filepath.Join(root, entry.Name()))
		}
	}

	err = filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
			mdFiles = append(mdFiles, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir(docs): %v", err)
	}

	for _, mdPath := range mdFiles {
		// #nosec G304 -- markdown files enumerated from repository root and docs/.
		data, err := os.ReadFile(mdPath)
		if err != nil {
			t.Fatalf("read %s: %v", mdPath, err)
		}

		dir := filepath.Dir(mdPath)
		inFence := false
		for line := range strings.SplitSeq(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "```") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}

			for _, match := range mdLinkRe.FindAllStringSubmatch(line, -1) {
				target := strings.TrimSpace(match[1])
				if target == "" || strings.HasPrefix(target, "#") ||
					strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") ||
					strings.HasPrefix(target, "mailto:") {
					continue
				}
				filePart, _, _ := strings.Cut(target, "#")
				if filePart == "" {
					continue
				}
				resolved := filepath.Join(dir, filepath.FromSlash(filePart))
				if _, err := os.Stat(resolved); err != nil {
					t.Errorf("%s: broken link %q (resolved %s): %v", mdPath, target, resolved, err)
				}
			}
		}
	}
}

func TestReadmeMetricsMatchNames(t *testing.T) {
	t.Parallel()

	readmePath := filepath.Join("..", "..", "README.md")
	// #nosec G304 -- constant relative path to repository README.md.
	data, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("read %s: %v", readmePath, err)
	}

	seen := make(map[string]struct{})
	for _, name := range metricIdentRe.FindAllString(string(data), -1) {
		seen[name] = struct{}{}
	}

	got := make([]string, 0, len(seen))
	for name := range seen {
		got = append(got, name)
	}
	slices.Sort(got)

	if !slices.Equal(got, metrics.Names) {
		t.Errorf("README metrics mismatch:\ngot:  %v\nwant: %v", got, metrics.Names)
	}
}

func TestNoHomePathsInRepo(t *testing.T) {
	t.Parallel()

	repoRoot, err := os.OpenRoot(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = repoRoot.Close() }()

	rootFS := repoRoot.FS()
	err = fs.WalkDir(rootFS, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "bin", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}

		data, err := fs.ReadFile(rootFS, p)
		if err != nil {
			return err
		}
		if !utf8.Valid(data) {
			return nil
		}
		if loc := homePathTextRe.FindIndex(data); loc != nil {
			t.Errorf("%s contains home-directory path %q", p, string(data[loc[0]:loc[1]]))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}
}
