//go:build integration && linux

package component

import (
	"encoding/json"
	"fmt"
	"testing"
)

// TestDontFragment: with --dont-fragment, a size that the interface of the
// sender takes and the link does not is lost, one that the interface does not
// take is lost and not sent, and smaller ones pass. With
// reflector.dont_fragment a reply that would need fragments is dropped. The
// same over IPv4 and IPv6, in Light and Full.
func TestDontFragment(t *testing.T) {
	for _, family := range []struct {
		name  string
		flag  string
		whole int // the largest padding at an MTU of 1500
	}{{"ipv4", "-4", 1458}, {"ipv6", "-6", 1438}} {
		t.Run(family.name, func(t *testing.T) {
			if family.flag == "-6" {
				requireIPv6(t)
			}
			tp := newTopology(t)
			target, listen := tp.addrB4.String(), "0.0.0.0:862"
			if family.flag == "-6" {
				target, listen = tp.addrB6.String(), "[::]:862"
			}
			d := startDaemon(t, tp.b, fmt.Sprintf("reflector:\n  dont_fragment: true\n  control: {listen: [%q]}\n  light: {listeners: [{listen: %q}]}\n", listen, listen))
			for _, mode := range []string{"--light", "--full"} {
				ping := func(want int, v any, args ...string) {
					t.Helper()
					out, code := runProcess(t, tp.a, "gotwamp", append([]string{
						"ping", "--direct", "--json", "-q", family.flag, mode, "-i", "0.01", "-L", "0.5", target,
					}, args...)...)
					if code != want {
						t.Fatalf("%s %v: exit status %d, want %d\n%s", mode, args, code, want, out)
					}
					if i := indexJSON(out); i < 0 {
						t.Fatalf("%s %v: no JSON in %s", mode, args, out)
					} else if err := json.Unmarshal([]byte(out[i:]), v); err != nil {
						t.Fatalf("%s %v: %v\n%s", mode, args, err, out)
					}
				}

				// The test packets arrive as fragments, and the replies are
				// not sent.
				before := tooLarge(t, d)
				var one struct{ Events []json.RawMessage }
				ping(1, &one, "-c", "3", "-s", fmt.Sprint(family.whole+1))
				if n := tooLarge(t, d) - before; n != 3 {
					t.Errorf("%s: %d replies dropped as too large, want 3", mode, n)
				}

				// The veth of the reflector takes no packet above its MTU, and
				// the sender's interface keeps the 1500: a link in between that
				// tells nobody.
				tp.exec(tp.b, "ip", "link", "set", "vb", "mtu", "1400")
				var out struct {
					Events []struct {
						Comparison struct {
							Rows []struct {
								Value   int
								Summary struct {
									Sent, Lost      int
									NotSentTooLarge int `json:"not_sent_too_large"`
									NotSentMTU      int `json:"not_sent_mtu"`
								}
							}
						}
					}
				}
				passes := family.whole - 100
				ping(0, &out, "-c", "12", "--dont-fragment", "--compare", fmt.Sprintf("padding=0,%d,%d,%d", passes, family.whole, family.whole+1))
				got := fmt.Sprintf("%+v", out.Events[len(out.Events)-1].Comparison.Rows)
				want := fmt.Sprintf("[{Value:0 Summary:{Sent:3 Lost:0 NotSentTooLarge:0 NotSentMTU:0}} {Value:%d Summary:{Sent:3 Lost:0 NotSentTooLarge:0 NotSentMTU:0}} "+
					"{Value:%d Summary:{Sent:3 Lost:3 NotSentTooLarge:0 NotSentMTU:0}} {Value:%d Summary:{Sent:3 Lost:3 NotSentTooLarge:3 NotSentMTU:1500}}]",
					passes, family.whole, family.whole+1)
				if got != want {
					t.Errorf("%s:\n%s\nwant\n%s", mode, got, want)
				}
				tp.exec(tp.b, "ip", "link", "set", "vb", "mtu", "1500")
			}
		})
	}
}

// indexJSON returns where the document in the output out begins, after what
// was written to the standard error, or -1.
func indexJSON(out string) int {
	for i, c := range out {
		if c == '{' && (i == 0 || out[i-1] == '\n') {
			return i
		}
	}
	return -1
}

// tooLarge returns how many replies the reflector dropped for their size.
func tooLarge(t *testing.T, d *daemonProcess) int {
	t.Helper()
	var st struct {
		Counters []struct {
			Dropped []struct {
				Reason string
				Count  int `json:",string"`
			}
		}
	}
	d.json(t, &st, "reflector", "status")
	n := 0
	for _, k := range st.Counters {
		for _, r := range k.Dropped {
			if r.Reason == "DROP_REASON_REPLY_TOO_LARGE" {
				n += r.Count
			}
		}
	}
	return n
}
