package metrics

import (
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func extractFQName(t *testing.T, d *prometheus.Desc) string {
	t.Helper()
	if err := d.Err(); err != nil {
		t.Fatalf("desc %s has error: %v", d.String(), err)
	}
	s := d.String()
	const prefix = `fqName: "`
	_, rest, ok := strings.Cut(s, prefix)
	if !ok {
		t.Fatalf("unexpected Desc.String() format: %q", s)
	}
	fqName, _, ok := strings.Cut(rest, `"`)
	if !ok {
		t.Fatalf("unexpected Desc.String() format: %q", s)
	}
	return fqName
}

func TestNamesMatchDescs(t *testing.T) {
	t.Parallel()

	descSet := make(map[string]struct{}, len(allMetrics))
	for _, m := range allMetrics {
		fq := extractFQName(t, m.desc)
		if fq != m.name {
			t.Errorf("metricDef name %q != desc fqName %q", m.name, fq)
		}
		if _, dup := descSet[fq]; dup {
			t.Errorf("duplicate descriptor fqName %q", fq)
		}
		descSet[fq] = struct{}{}
	}

	nameSet := make(map[string]struct{}, len(Names))
	for _, n := range Names {
		nameSet[n] = struct{}{}
		if _, ok := descSet[n]; !ok {
			t.Errorf("Names contains %q with no matching descriptor", n)
		}
	}

	for fq := range descSet {
		if _, ok := nameSet[fq]; !ok {
			t.Errorf("descriptor %q missing from Names", fq)
		}
	}
}

func TestNoReservedSuffixOnGauges(t *testing.T) {
	t.Parallel()

	reserved := []string{"_count", "_sum", "_bucket", "_total"}
	for _, m := range allMetrics {
		switch m.valType {
		case prometheus.GaugeValue:
			for _, suffix := range reserved {
				if strings.HasSuffix(m.name, suffix) {
					t.Errorf("gauge %q ends with reserved suffix %q", m.name, suffix)
				}
			}
		case prometheus.CounterValue:
			if !strings.HasSuffix(m.name, "_total") {
				t.Errorf("counter %q does not end with _total", m.name)
			}
		default:
			t.Errorf("unexpected value type %v for %q", m.valType, m.name)
		}
	}
}

func TestNamesSorted(t *testing.T) {
	t.Parallel()

	if !slices.IsSorted(Names) {
		t.Fatalf("Names is not sorted: %v", Names)
	}
}
