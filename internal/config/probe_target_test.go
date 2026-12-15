package config

import "testing"

func TestDisplayTargetStripsQueryAndFragment(t *testing.T) {
	t.Parallel()

	creds := "u:p"
	tests := []struct {
		name  string
		probe Probe
		want  string
	}{
		{
			name:  "https with port path query fragment",
			probe: Probe{Type: "http", Target: "https://h:8443/p?token=x#f"},
			want:  "https://h:8443/p",
		},
		{
			name:  "http empty path gets slash",
			probe: Probe{Type: "http", Target: "http://h"},
			want:  "http://h/",
		},
		{
			name:  "http strips userinfo and trailing question mark",
			probe: Probe{Type: "http", Target: "https://" + creds + "@h:8443/api?"},
			want:  "https://h:8443/api",
		},
		{
			name:  "http ipv6 literal",
			probe: Probe{Type: "http", Target: "http://[::1]:8080/health?secret=1"},
			want:  "http://[::1]:8080/health",
		},
		{
			name:  "tcp unchanged",
			probe: Probe{Type: "tcp", Target: "db.internal:5432"},
			want:  "db.internal:5432",
		},
		{
			name:  "invalid http target returns empty without leaking",
			probe: Probe{Type: "http", Target: "not a url ?secret=1"},
			want:  "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := tc.probe.DisplayTarget(); got != tc.want {
				t.Errorf("DisplayTarget() = %q, want %q", got, tc.want)
			}
		})
	}
}
