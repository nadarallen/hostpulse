// Package probe executes HTTP(S) and TCP availability checks.
package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nadarallen/hostpulse/internal/buildinfo"
	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/model"
)

const maxRedirects = 5

// Collector runs configured HTTP(S) and TCP probes concurrently.
type Collector struct {
	probes []config.Probe
	getenv func(string) (string, bool)
}

// New constructs a probe Collector using os.LookupEnv for credential lookups.
func New(probes []config.Probe) *Collector {
	copied := make([]config.Probe, len(probes))
	copy(copied, probes)
	return &Collector{
		probes: copied,
		getenv: os.LookupEnv,
	}
}

// Name returns "probes".
func (c *Collector) Name() string {
	return "probes"
}

// Collect runs all configured probes concurrently and populates s.Probes.
// Individual probe failures are recorded on each Probe item and do not fail Collect.
// When ctx ends before all probes finish, completed probe results are preserved and
// unfinished probes are marked failed with "timed out".
func (c *Collector) Collect(ctx context.Context, s *model.Snapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(c.probes) == 0 {
		s.Probes = []model.Probe{}
		return nil
	}

	type probeOutcome struct {
		idx     int
		res     model.Probe
		ctxDone bool
	}

	start := time.Now()
	results := make([]model.Probe, len(c.probes))
	done := make([]bool, len(c.probes))
	ch := make(chan probeOutcome, len(c.probes))

	for i, p := range c.probes {
		go func(idx int, cfg config.Probe) {
			res := Run(ctx, cfg, c.getenv)
			ch <- probeOutcome{idx: idx, res: res, ctxDone: ctx.Err() != nil}
		}(i, p)
	}

	remaining := len(c.probes)
waitLoop:
	for remaining > 0 {
		select {
		case out := <-ch:
			if out.ctxDone && !out.res.Success {
				out.res.Error = "timed out"
			}
			results[out.idx] = out.res
			done[out.idx] = true
			remaining--
		case <-ctx.Done():
			break waitLoop
		}
	}

drainLoop:
	for {
		select {
		case out := <-ch:
			if out.ctxDone && !out.res.Success {
				out.res.Error = "timed out"
			}
			results[out.idx] = out.res
			done[out.idx] = true
		default:
			break drainLoop
		}
	}

	elapsed := time.Since(start).Seconds()
	for i, p := range c.probes {
		if !done[i] {
			results[i] = model.Probe{
				Name:            p.Name,
				Type:            p.Type,
				Target:          p.DisplayTarget(),
				DurationSeconds: elapsed,
				Success:         false,
				Error:           "timed out",
			}
		}
	}

	s.Probes = results
	return nil
}

// Run executes a single HTTP(S) or TCP probe and returns its redacted result.
func Run(ctx context.Context, p config.Probe, getenv func(string) (string, bool)) model.Probe {
	return runProbe(ctx, p, getenv, nil)
}

func runProbe(ctx context.Context, p config.Probe, getenv func(string) (string, bool), rootCAs *x509.CertPool) model.Probe {
	start := time.Now()
	res := model.Probe{
		Name:   p.Name,
		Type:   p.Type,
		Target: p.DisplayTarget(),
	}
	defer func() {
		res.DurationSeconds = time.Since(start).Seconds()
	}()

	if getenv == nil {
		getenv = os.LookupEnv
	}

	probeCtx := ctx
	if timeout := p.Timeout.Std(); timeout > 0 {
		var cancel context.CancelFunc
		probeCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	switch p.Type {
	case "tcp":
		runTCP(probeCtx, p, &res)
	case "http":
		runHTTP(probeCtx, p, getenv, rootCAs, &res)
	default:
		res.Error = fmt.Sprintf("unsupported probe type %q", p.Type)
	}
	return res
}

func runTCP(ctx context.Context, p config.Probe, res *model.Probe) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", p.Target)
	if err != nil {
		res.Error = err.Error()
		return
	}
	_ = conn.Close()
	res.Success = true
}

func runHTTP(ctx context.Context, p config.Probe, getenv func(string) (string, bool), rootCAs *x509.CertPool, res *model.Probe) {
	var (
		basicUser string
		basicPass string
		bearer    string
		secrets   []string
	)

	if p.BasicAuth != nil {
		pass, ok := getenv(p.BasicAuth.PasswordEnv)
		if !ok {
			res.Error = fmt.Sprintf("environment variable %s is not set", p.BasicAuth.PasswordEnv)
			return
		}
		basicUser = p.BasicAuth.Username
		basicPass = pass
		if pass != "" {
			secrets = append(secrets, pass)
			encoded := base64.StdEncoding.EncodeToString([]byte(basicUser + ":" + pass))
			secrets = append(secrets, encoded)
		}
	}

	if p.BearerTokenEnv != "" {
		tok, ok := getenv(p.BearerTokenEnv)
		if !ok {
			res.Error = fmt.Sprintf("environment variable %s is not set", p.BearerTokenEnv)
			return
		}
		bearer = tok
		if tok != "" {
			secrets = append(secrets, tok)
		}
	}

	tr := &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: p.InsecureSkipVerify, // #nosec G402 -- operator-configured per-probe insecure_skip_verify.
			RootCAs:            rootCAs,
		},
	}
	defer tr.CloseIdleConnections()

	hasAuth := p.BasicAuth != nil || p.BearerTokenEnv != ""
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			if len(via) > 0 {
				orig := via[0].URL
				prev := via[len(via)-1].URL
				if strings.EqualFold(prev.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
					req.Header.Del("Authorization")
					return errors.New("refused redirect from https to http")
				}
				if hasAuth && !strings.EqualFold(req.URL.Host, orig.Host) {
					req.Header.Del("Authorization")
					return errors.New("refused cross-host redirect with credentials")
				}
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Target, nil)
	if err != nil {
		res.Error = redactError(err.Error(), p, secrets)
		return
	}
	req.Header.Set("User-Agent", "hostpulse/"+buildinfo.Version)
	if p.BasicAuth != nil {
		req.SetBasicAuth(basicUser, basicPass)
	}
	if p.BearerTokenEnv != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	resp, err := client.Do(req)
	if err != nil {
		res.Error = formatRedactedError(err, p, secrets)
		if isTLSVerificationError(err) {
			targetURL := p.Target
			var ue *url.Error
			if errors.As(err, &ue) && ue.URL != "" {
				targetURL = ue.URL
			}
			if addr, serverName, ok := tlsDialAddr(targetURL); ok {
				if certs, tlsErr := fetchCertsInsecure(ctx, addr, serverName); tlsErr == nil {
					if expiry := earliestExpiry(nil, certs); !expiry.IsZero() {
						res.TLSNotAfter = expiry.Unix()
					}
				}
			}
			res.TLSVerified = false
		}
		return
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))

	if resp.TLS != nil {
		if expiry := earliestExpiry(resp.TLS.VerifiedChains, resp.TLS.PeerCertificates); !expiry.IsZero() {
			res.TLSNotAfter = expiry.Unix()
		}
		res.TLSVerified = !p.InsecureSkipVerify
	}

	res.StatusCode = resp.StatusCode
	if statusExpected(resp.StatusCode, p.ExpectedStatus) {
		res.Success = true
		return
	}
	res.Error = redactError(fmt.Sprintf("unexpected status %d", resp.StatusCode), p, secrets)
}

func statusExpected(code int, expected []int) bool {
	if len(expected) == 0 {
		return code >= 200 && code < 300
	}
	return slices.Contains(expected, code)
}

func formatRedactedError(err error, p config.Probe, secrets []string) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, parseErr := url.Parse(ue.URL); parseErr == nil {
			if u.RawQuery != "" {
				secrets = append(secrets, u.RawQuery)
			}
			if u.User != nil {
				if pass, ok := u.User.Password(); ok && pass != "" {
					secrets = append(secrets, pass)
				}
				if user := u.User.Username(); user != "" {
					secrets = append(secrets, user+"@")
				}
			}
		}
		redacted := &url.Error{
			Op:  ue.Op,
			URL: redactURLString(ue.URL),
			Err: ue.Err,
		}
		return redactError(redacted.Error(), p, secrets)
	}
	return redactError(err.Error(), p, secrets)
}

func redactURLString(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[REDACTED_URL]"
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func redactError(msg string, p config.Probe, secrets []string) string {
	if p.Target != "" {
		if display := p.DisplayTarget(); display != "" {
			msg = strings.ReplaceAll(msg, p.Target, display)
		}
		if u, err := url.Parse(p.Target); err == nil {
			if u.RawQuery != "" {
				msg = strings.ReplaceAll(msg, "?"+u.RawQuery, "")
				msg = strings.ReplaceAll(msg, u.RawQuery, "[REDACTED]")
			}
			if u.User != nil {
				if pass, ok := u.User.Password(); ok && pass != "" {
					secrets = append(secrets, pass)
				}
				msg = strings.ReplaceAll(msg, u.User.String()+"@", "")
			}
		}
	}

	expanded := make([]string, 0, len(secrets)*2)
	for _, s := range secrets {
		if s == "" {
			continue
		}
		expanded = append(expanded, s)
		if esc := url.QueryEscape(s); esc != s {
			expanded = append(expanded, esc)
		}
	}
	sort.Slice(expanded, func(i, j int) bool {
		return len(expanded[i]) > len(expanded[j])
	})
	for _, s := range expanded {
		msg = strings.ReplaceAll(msg, s, "[REDACTED]")
	}
	return msg
}
