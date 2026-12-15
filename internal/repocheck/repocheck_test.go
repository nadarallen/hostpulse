package repocheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
