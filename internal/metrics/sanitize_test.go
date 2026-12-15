package metrics

import (
	"testing"
	"unicode/utf8"
)

func TestSanitizeLabel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "ascii unchanged", in: "/var/lib/docker", want: "/var/lib/docker"},
		{name: "valid utf8 unchanged", in: "/mnt/café-💾", want: "/mnt/café-💾"},
		{name: "invalid byte replaced", in: "/mnt/\xff", want: "/mnt/\uFFFD"},
		{name: "consecutive invalid bytes collapsed", in: "a\xff\xfeb", want: "a\uFFFDb"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := SanitizeLabel(tc.in)
			if got != tc.want {
				t.Errorf("SanitizeLabel(%x) = %q, want %q", tc.in, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("SanitizeLabel(%x) produced invalid UTF-8", tc.in)
			}
		})
	}
}
