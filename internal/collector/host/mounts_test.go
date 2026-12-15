package host

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseMountsFiltersTypes(t *testing.T) {
	t.Parallel()

	data := readFixture(t, filepath.Join("proc", "mounts"))
	got := parseMounts(data, []string{"ext4", "xfs", "btrfs"})

	want := []mount{
		{device: "/dev/sda1", mountpoint: "/", fstype: "ext4"},
		{device: "/dev/sdb1", mountpoint: "/mnt/my disk", fstype: "xfs"},
		{device: "/dev/sdd1", mountpoint: "/mnt/data", fstype: "btrfs"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseMounts = %+v, want %+v", got, want)
	}
}

func TestParseMountsDedupesMountpoint(t *testing.T) {
	t.Parallel()

	raw := "/dev/sda1 /mnt/a ext4 rw 0 0\n/dev/sdb1 /mnt/b xfs rw 0 0\n/dev/sdc1 /mnt/a btrfs rw 0 0\n"
	got := parseMounts([]byte(raw), []string{"ext4", "xfs", "btrfs"})

	want := []mount{
		{device: "/dev/sdc1", mountpoint: "/mnt/a", fstype: "btrfs"},
		{device: "/dev/sdb1", mountpoint: "/mnt/b", fstype: "xfs"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseMounts = %+v, want %+v", got, want)
	}
}

func TestUnescapeMount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "space", in: `/mnt/my\040disk`, want: "/mnt/my disk"},
		{name: "tab newline backslash", in: `/mnt/a\011b\012c\134d`, want: "/mnt/a\tb\nc\\d"},
		{name: "invalid digits left as-is", in: `/mnt/a\999b`, want: `/mnt/a\999b`},
		{name: "out of byte range left as-is", in: `/mnt/a\400b`, want: `/mnt/a\400b`},
		{name: "short escape left as-is", in: `/mnt/a\04`, want: `/mnt/a\04`},
		{name: "trailing backslash left as-is", in: `/mnt/a\`, want: `/mnt/a\`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := unescapeMount(tc.in); got != tc.want {
				t.Errorf("unescapeMount(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseMountsKeepsInvalidUTF8(t *testing.T) {
	t.Parallel()

	raw := []byte("/dev/sda1 /mnt/\377 ext4 rw 0 0\n")
	got := parseMounts(raw, []string{"ext4"})
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1", len(got))
	}
	want := "/mnt/\377"
	if got[0].mountpoint != want {
		t.Errorf("mountpoint = %x, want %x", got[0].mountpoint, want)
	}
}
