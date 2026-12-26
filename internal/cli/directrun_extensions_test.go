//declscope:namespace directrun

package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/config"
)

// events decodes the events of a ping printed as json or jsonl.
//
//declscope:shared // the test of the discards reads them too
func (o outcome) events(t *testing.T, format string) []map[string]map[string]any {
	t.Helper()
	var evs []map[string]map[string]any
	add := func(b []byte) {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatalf("%v in %s", err, b)
		}
		ev := map[string]map[string]any{}
		for _, k := range []string{"started", "packet", "summary", "error"} {
			if v, ok := raw[k]; ok {
				var m map[string]any
				if err := json.Unmarshal(v, &m); err != nil {
					t.Fatal(err)
				}
				ev[k] = m
			}
		}
		evs = append(evs, ev)
	}
	if format == "jsonl" {
		for line := range strings.Lines(o.stdout) {
			add([]byte(line))
		}
		return evs
	}
	var doc struct {
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal([]byte(o.stdout), &doc); err != nil {
		t.Fatalf("%v in %s", err, o.stdout)
	}
	for _, e := range doc.Events {
		add(e)
	}
	return evs
}

// names lists the values of a JSON array of strings.
func names(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, x := range list {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// packetsAtReflector is how many test packets reached the reflector of p.
func packetsAtReflector(t *testing.T, p *peer) int {
	t.Helper()
	o := gotwamp(t.Context(), nil, nil, "reflector", "status", "--json", "--socket", p.socket)
	var st struct {
		Counters []struct {
			Received string `json:"packets_received"`
		} `json:"counters"`
	}
	if err := json.Unmarshal([]byte(o.stdout), &st); err != nil || o.code != ExitOK {
		t.Fatalf("%v: %+v", err, o)
	}
	total := 0
	for _, c := range st.Counters {
		var n int
		if _, err := fmt.Sscan(c.Received, &n); err != nil {
			t.Fatal(err)
		}
		total += n
	}
	return total
}

// TestExtensionFallback is interoperability case I-17 against a gotwampd
// that offers no extensions, and its counterpart against one that offers
// them all, through gotwampd and with --direct. An extension counts as
// tested only when the output lists it in use: neither the fallback, which
// exits 0 all the same, nor a refused requirement passes for that.
func TestExtensionFallback(t *testing.T) {
	bare := startPeer(t, func(c *config.Config) { c.Reflector.Control.Extensions = nil })
	all := startPeer(t, nil)
	asked := []string{"EXTENSION_INDIVIDUAL_SESSION_CONTROL", "EXTENSION_SYMMETRICAL_SIZE", "EXTENSION_DSCP_ECN_MONITORING", "EXTENSION_PTPV2_TIMESTAMP"}
	const list = "individual_session_control, symmetrical_size, dscp_ecn_monitoring, ptpv2_timestamp"
	for _, path := range []string{"direct", "gotwampd"} {
		ping := func(p *peer, more ...string) outcome {
			args := append([]string{"ping", "-p", fmt.Sprint(p.control.Port()), "-c", "3", "-i", "10ms", "-L", "300ms", "127.0.0.1"}, more...)
			if path == "direct" {
				args = append(args, "--direct")
			} else {
				args = append(args, "--socket", p.socket)
			}
			return gotwamp(t.Context(), nil, nil, args...)
		}
		request := []string{"--isc", "--symmetrical", "--dscp-ecn", "--timestamp-format", "ptpv2"}

		t.Run(path+"/requested", func(t *testing.T) {
			for _, tc := range []struct {
				p             *peer
				used, skipped []string
				line, warning string
				replies       string
			}{
				{bare, []string{}, asked, "features unauthenticated; in use: none; not offered: " + list + "\n", "the server does not offer " + list, ""},
				{all, asked, []string{}, "features unauthenticated; in use: " + list + "\n", "", "dscp/ecn reported by 3 of 3 replies: dscp 0, 0 remarked"},
			} {
				o := ping(tc.p, append(request, "-q")...)
				if o.code != ExitOK || !strings.Contains(o.stdout, tc.line) || !strings.Contains(o.stdout, tc.replies) ||
					(tc.replies == "") != !strings.Contains(o.stdout, "dscp/ecn") {
					t.Errorf("table: exit %d\n%s\nwant %q and %q", o.code, o.stdout, tc.line, tc.replies)
				}
				if (o.stderr == "") != (tc.warning == "") || !strings.Contains(o.stderr, tc.warning) {
					t.Errorf("warning %q, want %q", o.stderr, tc.warning)
				}
				for _, format := range []string{"json", "jsonl"} {
					o := ping(tc.p, append(request, "-q", "--output", format)...)
					evs := o.events(t, format)
					if o.code != ExitOK || len(evs) != 2 {
						t.Fatalf("%s: exit %d, %d events\n%s", format, o.code, len(evs), o.stdout)
					}
					for _, ev := range []map[string]any{evs[0]["started"], evs[1]["summary"]} {
						n, _ := ev["negotiation"].(map[string]any)
						if n["state"] != "NEGOTIATION_STATE_NEGOTIATED" || n["security"] != "SECURITY_MODE_UNAUTHENTICATED" ||
							!slices.Equal(names(n["extensions"]), tc.used) || !slices.Equal(names(n["skipped"]), tc.skipped) {
							t.Errorf("%s: negotiation %v, want %v in use and %v skipped", format, n, tc.used, tc.skipped)
						}
						if spec := ev["spec"].(map[string]any); !slices.Equal(names(spec["extensions"]), asked[:2]) || spec["dscp_ecn_monitoring"] != true {
							t.Errorf("%s: the request changed: %v", format, spec)
						}
					}
					// What the replies showed is a field of its own.
					if _, observed := evs[1]["summary"]["dscp_reflected"]; observed != (len(tc.used) > 0) {
						t.Errorf("%s: dscp_reflected in %v", format, evs[1]["summary"])
					}
				}
			}
		})

		t.Run(path+"/required", func(t *testing.T) {
			before := packetsAtReflector(t, bare)
			for _, name := range []string{"individual_session_control", "reflect_octets", "symmetrical_size", "dscp_ecn_monitoring", "ptpv2_timestamp"} {
				const reason = "[extension_not_offered]"
				more := append(slices.Clone(request), "--require-extension", name)
				if o := ping(bare, more...); o.code != ExitProtocol || !strings.HasPrefix(o.stdout, "error in greeting: ") ||
					!strings.HasSuffix(o.stdout, reason+"\n") || strings.Contains(o.stdout, "statistics") {
					t.Errorf("%s, table: exit %d\n%s%s", name, o.code, o.stdout, o.stderr)
				}
				for _, format := range []string{"json", "jsonl"} {
					o := ping(bare, append(more, "--output", format)...)
					evs := o.events(t, format)
					if o.code != ExitProtocol || !strings.Contains(o.stderr, reason) || len(evs) != 1 ||
						evs[0]["error"]["reason"] != "RUN_ERROR_REASON_EXTENSION_NOT_OFFERED" || evs[0]["error"]["stage"] != "RUN_STAGE_GREETING" {
						t.Errorf("%s, %s: exit %d\n%s%s", name, format, o.code, o.stdout, o.stderr)
					}
				}
				// Offered, the same requirement alone puts it in use.
				o := ping(all, "--require-extension", name, "-q", "--output", "jsonl")
				evs := o.events(t, "jsonl")
				n, _ := evs[len(evs)-1]["summary"]["negotiation"].(map[string]any)
				if o.code != ExitOK || !slices.Equal(names(n["extensions"]), []string{"EXTENSION_" + strings.ToUpper(name)}) || len(names(n["skipped"])) != 0 {
					t.Errorf("%s offered: exit %d, negotiation %v\n%s", name, o.code, n, o.stderr)
				}
			}
			if after := packetsAtReflector(t, bare); after != before {
				t.Errorf("%d test packets were sent", after-before)
			}
		})
	}
}

// TestDirectTimestampFormat: without gotwampd, a PTPv2 sender and an NTP
// sender against one Light reflector, each answered in kind, and the TAI
// offset given.
func TestDirectTimestampFormat(t *testing.T) {
	p := startPeer(t, nil)
	for format, want := range map[string]string{
		"ptpv2": "format: ptpv2 (sender), ptpv2 (reflector); TAI offset 37 s\n",
		"ntp":   "",
	} {
		o := gotwamp(t.Context(), nil, nil, "ping", "--direct", "--light", "-r", fmt.Sprint(p.light.Port()), "-c", "3", "-i", "10ms", "-L", "300ms", "-q",
			"--timestamp-format", format, "--tai-offset", "37s", "127.0.0.1")
		if o.code != ExitOK || !strings.Contains(o.stdout, want) || strings.Contains(o.stdout, "format:") != (want != "") {
			t.Errorf("%s: exit %d\n%s%s", format, o.code, o.stdout, o.stderr)
		}
	}
}
