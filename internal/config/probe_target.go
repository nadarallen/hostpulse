package config

import "net/url"

// DisplayTarget returns a redacted target safe for metric labels, JSON output,
// and log or check messages. HTTP(S) targets keep scheme, host[:port], and path
// (with "/" for an empty path) and drop userinfo, query strings, and fragments.
// TCP targets are returned unchanged.
func (p Probe) DisplayTarget() string {
	if p.Type == "tcp" {
		return p.Target
	}

	u, err := url.Parse(p.Target)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}

	redacted := url.URL{
		Scheme: u.Scheme,
		Host:   u.Host,
		Path:   u.Path,
	}
	if redacted.Path == "" {
		redacted.Path = "/"
	}
	return redacted.String()
}
