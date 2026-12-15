package metrics

import "strings"

// SanitizeLabel replaces invalid UTF-8 byte sequences with the Unicode
// replacement character so a bad label value cannot fail an entire scrape.
func SanitizeLabel(v string) string {
	return strings.ToValidUTF8(v, "\uFFFD")
}
