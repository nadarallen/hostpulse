package host

import "strings"

type mount struct {
	device     string
	mountpoint string
	fstype     string
}

func parseMounts(data []byte, allowed []string) []mount {
	allowSet := make(map[string]struct{}, len(allowed))
	for _, fs := range allowed {
		allowSet[fs] = struct{}{}
	}

	var mounts []mount
	seen := make(map[string]int)

	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}

		fstype := fields[2]
		if _, ok := allowSet[fstype]; !ok {
			continue
		}

		m := mount{
			device:     unescapeMount(fields[0]),
			mountpoint: unescapeMount(fields[1]),
			fstype:     fstype,
		}
		if idx, dup := seen[m.mountpoint]; dup {
			mounts[idx] = m
			continue
		}
		seen[m.mountpoint] = len(mounts)
		mounts = append(mounts, m)
	}

	return mounts
}

// unescapeMount decodes 3-digit octal escapes (such as \040, \011, \012, \134)
// byte-by-byte so raw non-UTF-8 bytes in mount paths are preserved untouched.
func unescapeMount(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if val, ok := parseOctalByte(s[i+1], s[i+2], s[i+3]); ok {
				b.WriteByte(val)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseOctalByte(d0, d1, d2 byte) (byte, bool) {
	if d0 < '0' || d0 > '3' || d1 < '0' || d1 > '7' || d2 < '0' || d2 > '7' {
		return 0, false
	}
	return (d0-'0')*64 + (d1-'0')*8 + (d2 - '0'), true
}
