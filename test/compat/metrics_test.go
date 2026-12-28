//go:build compat

package compat

import (
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// metricSet has what dashboards and alerts name, written as in PromQL, with
// what else has to stay as it is: the type of the metric gotwamp_x, "" for the
// label gotwamp_x{label} and the value gotwamp_x{label="value"} of a label.
//
//declscope:shared // the cases of the API compare the daemons they used
type metricSet map[string]string

var (
	metricType   = regexp.MustCompile(`(?m)^# TYPE (gotwamp_\w+) (\w+)$`)
	metricSample = regexp.MustCompile(`(?m)^(gotwamp_\w+)(?:\{(.*)\})? \S+$`)
	metricLabel  = regexp.MustCompile(`(\w+)="((?:[^"\\]|\\.)*)"`)
	// metricEnum are the labels whose values gotwamp defines (SPEC §9.6). The
	// values of the others come from the configuration and the host.
	metricEnum = regexp.MustCompile(`^(direction|kind|mode|reason|result|stage|stat)$`)
)

// scrapeMetrics reads /metrics at a port of 127.0.0.1.
//
//declscope:shared // the cases of the API scrape the daemons they used
func scrapeMetrics(t *testing.T, port string) metricSet {
	t.Helper()
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics: %s, %v", resp.Status, err)
	}
	return parseMetrics(string(text))
}

// compareMetrics reports what the base exports and got lacks.
//
//declscope:shared // the cases of the API compare the daemons they used
func compareMetrics(t *testing.T, accepted *acceptedDifferences, base, got metricSet) {
	t.Helper()
	if len(base) == 0 {
		t.Fatal("nothing to compare with: the base alone has no metrics")
	}
	missing := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(base)) {
		metric, label, _ := strings.Cut(name, "{")
		label, _, isValue := strings.Cut(label, "=")
		// The value sorts before its label because '=' precedes '}'.
		_, labelPresent := got[metric+"{"+label+"}"]
		if missing[metric] || isValue && !labelPresent {
			continue // reported as a whole
		}
		switch kind, ok := got[name]; {
		case !ok:
			missing[name] = true
			accepted.differ(t, "metric "+name, "the base exports it, and here it is missing")
		case kind != base[name]:
			accepted.differ(t, "metric "+name, "a %s with the base, and here a %s", base[name], kind)
		}
	}
}

func parseMetrics(text string) metricSet {
	set := metricSet{}
	for _, m := range metricSample.FindAllStringSubmatch(text, -1) {
		set[m[1]] = ""
		for _, l := range metricLabel.FindAllStringSubmatch(m[2], -1) {
			set[m[1]+"{"+l[1]+"}"] = ""
			if metricEnum.MatchString(l[1]) {
				set[m[1]+"{"+l[1]+`="`+l[2]+`"}`] = ""
			}
		}
	}
	for _, m := range metricType.FindAllStringSubmatch(text, -1) {
		// A TYPE comment alone is not a sample. Histograms have
		// only suffixed samples, including the count.
		sample := m[1]
		if m[2] == "histogram" {
			sample += "_count"
		}
		if _, ok := set[sample]; ok {
			set[m[1]] = m[2]
		}
	}
	return set
}

func TestParseMetrics(t *testing.T) {
	got := parseMetrics(`# HELP gotwamp_a A.
# TYPE gotwamp_a gauge
gotwamp_a 1
# TYPE gotwamp_b_total counter
gotwamp_b_total{listener="[::1]:862",reason="auth"} 0
gotwamp_b_total{listener="a \"b\", c",reason="acl"} 1e+06
go_goroutines 7
`)
	want := metricSet{
		"gotwamp_a": "gauge", "gotwamp_b_total": "counter", "gotwamp_b_total{listener}": "", "gotwamp_b_total{reason}": "",
		`gotwamp_b_total{reason="auth"}`: "", `gotwamp_b_total{reason="acl"}`: "",
	}
	if !maps.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestMetricWithoutSample(t *testing.T) {
	got := parseMetrics(`# TYPE gotwamp_empty gauge
# TYPE gotwamp_delay histogram
gotwamp_delay_count 4
gotwamp_delay_sum 1.3
gotwamp_delay_bucket{le="+Inf"} 4
`)
	if _, ok := got["gotwamp_empty"]; ok || got["gotwamp_delay"] != "histogram" {
		t.Errorf("metrics: %v", got)
	}
}
