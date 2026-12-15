package config

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestDurationUnmarshal(t *testing.T) {
	t.Parallel()

	type wrapper struct {
		D Duration `yaml:"d"`
	}

	tests := []struct {
		name    string
		yaml    string
		initial Duration
		want    Duration
		wantErr string
	}{
		{
			name: "seconds",
			yaml: `d: "5s"`,
			want: Duration(5 * time.Second),
		},
		{
			name: "minutes and seconds",
			yaml: `d: "1m30s"`,
			want: Duration(90 * time.Second),
		},
		{
			name:    "zero string",
			yaml:    `d: "0s"`,
			initial: Duration(5 * time.Second),
			want:    0,
		},
		{
			name:    "bare zero",
			yaml:    `d: 0`,
			initial: Duration(5 * time.Second),
			want:    0,
		},
		{
			name:    "quoted zero",
			yaml:    `d: "0"`,
			initial: Duration(5 * time.Second),
			want:    0,
		},
		{
			name: "milliseconds",
			yaml: `d: "250ms"`,
			want: Duration(250 * time.Millisecond),
		},
		{
			name: "negative duration accepted here",
			yaml: `d: -1s`,
			want: Duration(-time.Second),
		},
		{
			name:    "null keeps default",
			yaml:    `d: null`,
			initial: Duration(5 * time.Second),
			want:    Duration(5 * time.Second),
		},
		{
			name:    "bare non-zero integer",
			yaml:    `d: 5`,
			wantErr: "add a unit",
		},
		{
			name:    "invalid string",
			yaml:    `d: "abc"`,
			wantErr: "parse duration",
		},
		{
			name:    "sequence rejected",
			yaml:    `d: []`,
			wantErr: "duration must be a string or 0",
		},
		{
			name:    "boolean rejected",
			yaml:    `d: true`,
			wantErr: "duration must be a string or 0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := wrapper{D: tc.initial}
			err := yaml.Unmarshal([]byte(tc.yaml), &cfg)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.D != tc.want {
				t.Errorf("D = %v, want %v", cfg.D, tc.want)
			}
		})
	}
}

func TestDurationRoundTrip(t *testing.T) {
	t.Parallel()

	type wrapper struct {
		D Duration `yaml:"d"`
	}

	values := []Duration{
		0,
		Duration(250 * time.Millisecond),
		Duration(5 * time.Second),
		Duration(90 * time.Second),
		Duration(-time.Second),
	}

	for _, want := range values {
		t.Run(want.String(), func(t *testing.T) {
			t.Parallel()

			data, err := yaml.Marshal(wrapper{D: want})
			if err != nil {
				t.Fatalf("Marshal failed: %v", err)
			}

			var got wrapper
			if err := yaml.Unmarshal(data, &got); err != nil {
				t.Fatalf("Unmarshal(%q) failed: %v", string(data), err)
			}

			if got.D != want {
				t.Errorf("round-trip = %v, want %v (yaml=%q)", got.D, want, string(data))
			}
			if got.D.Std() != time.Duration(want) {
				t.Errorf("Std() = %v, want %v", got.D.Std(), time.Duration(want))
			}
			if got.D.String() != time.Duration(want).String() {
				t.Errorf("String() = %q, want %q", got.D.String(), time.Duration(want).String())
			}
		})
	}
}
