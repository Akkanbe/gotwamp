package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestPrintJSONReadsBack: a string with every character of Unicode reads back
// from the JSON of both encoders as it was, and the output has none that acts on
// a terminal.
func TestPrintJSONReadsBack(t *testing.T) {
	var all strings.Builder
	for r := rune(0); r <= 0x10FFFF; r++ {
		if r < 0xD800 || r > 0xDFFF { // no surrogates
			all.WriteRune(r)
		}
	}
	want := all.String()
	raw := func(r rune) bool { return actsOnTerminal(r) || r == '\u2028' || r == '\u2029' }
	check := func(name string, out *bytes.Buffer, got func([]byte) (string, error)) {
		t.Helper()
		line, ended := bytes.CutSuffix(out.Bytes(), []byte("\n"))
		if i := bytes.IndexFunc(line, raw); i >= 0 || !ended {
			t.Errorf("%s: a character as it is at %d, end of line %t", name, i, ended)
		}
		if s, err := got(line); err != nil || s != want {
			t.Errorf("%s: %d octets of %d read back, %v", name, len(s), len(want), err)
		}
	}

	var out bytes.Buffer
	if err := printJSONLine(&out, &gotwampv1.TestEvent{Session: want}); err != nil {
		t.Fatal(err)
	}
	check("a message", &out, func(b []byte) (string, error) {
		ev := &gotwampv1.TestEvent{}
		err := protojson.Unmarshal(b, ev)
		return ev.GetSession(), err
	})
	out.Reset()
	if err := printReport(&globals{output: "jsonl"}, &out, map[string]string{want: want}); err != nil {
		t.Fatal(err)
	}
	check("a report", &out, func(b []byte) (string, error) {
		var m map[string]string
		err := json.Unmarshal(b, &m)
		return m[want], err
	})
}

// TestEscapeJSON: only the characters that need it are escaped, and a document
// without any is not copied.
func TestEscapeJSON(t *testing.T) {
	for in, want := range map[string]string{
		"":                            "",
		"\u202e":                      `\u202e`,
		`{"a":"b\\` + "\u0085" + `"}`: `{"a":"b\\\u0085"}`,
		"\"\x7f\u061cx\u2028\u2069\"": `"\u007f\u061cx\u2028\u2069"`,
		"[\n  \"東京 é\u00a0🗼\"\n]":     "[\n  \"東京 é\u00a0🗼\"\n]",
	} {
		b := []byte(in)
		got := escapeJSON(b)
		if string(got) != want {
			t.Errorf("escapeJSON(%q) = %q, want %q", in, got, want)
		}
		if in == want && len(in) > 0 && &got[0] != &b[0] {
			t.Errorf("escapeJSON(%q) is a copy", in)
		}
	}
}

// largeStats is the answer of "gotwamp stats" with n summaries, whose text has
// text in it.
//
//declscope:shared // cli_test.go measures how long it takes to print
func largeStats(n int, text string) *gotwampv1.GetSessionStatsResponse {
	resp := &gotwampv1.GetSessionStatsResponse{}
	delay := &gotwampv1.DelayStats{Samples: 100, Min: durationpb.New(time.Millisecond), Median: durationpb.New(1234567), Max: durationpb.New(3 * time.Millisecond)}
	for i := range n {
		resp.Summaries = append(resp.Summaries, &gotwampv1.RunSummary{
			RunId: fmt.Sprint(i), EndedAt: timestamppb.New(time.Unix(1_790_000_000+int64(i), 0)), Sent: 100, Received: 100,
			Rtt: delay, FwdDelay: delay, RevDelay: delay, Spec: &gotwampv1.TestSpec{Target: "reflector.example" + text, Count: proto.Uint32(100)},
		})
	}
	return resp
}

// The texts of the benchmarks: an ordinary document, one with characters beyond
// ASCII that stay, and one with some to escape.
//
//declscope:shared // as largeStats
var benchmarkTexts = map[string]string{"ascii": "", "japanese": " 東京", "escaped": "\u202e"}

func BenchmarkEscapeJSON(b *testing.B) {
	for name, text := range benchmarkTexts {
		doc, err := jsonl.Marshal(largeStats(2000, text))
		if err != nil {
			b.Fatal(err)
		}
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			for b.Loop() {
				escapeJSON(doc)
			}
		})
	}
}
