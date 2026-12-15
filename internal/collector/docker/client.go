// Package docker collects container state, health, and resource metrics from the Docker Engine API.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const maxResponseBytes = 10 << 20 // 10 MiB

type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("docker api error %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("docker api error %d", e.Status)
}

type client struct {
	http *http.Client
	base string
}

func newClient(socket string, timeout time.Duration) *client {
	dialer := &net.Dialer{Timeout: timeout}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		DisableKeepAlives: false,
	}
	return &client{
		http: &http.Client{
			Transport: tr,
			Timeout:   timeout,
		},
		base: "http://docker",
	}
}

func (c *client) get(ctx context.Context, pathAndQuery string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+pathAndQuery, nil)
	if err != nil {
		return fmt.Errorf("build docker request %s: %w", pathAndQuery, err)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("docker GET %s: %w", pathAndQuery, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read docker response %s: %w", pathAndQuery, err)
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("docker response %s exceeded %d bytes", pathAndQuery, maxResponseBytes)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Message string `json:"message"`
		}
		msg := strings.TrimSpace(string(body))
		if err := json.Unmarshal(body, &payload); err == nil && payload.Message != "" {
			msg = payload.Message
		}
		return &apiError{Status: resp.StatusCode, Message: msg}
	}

	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("decode docker response %s: %w", pathAndQuery, err)
		}
	}
	return nil
}
