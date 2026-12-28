package daemon

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestLongRequests: a request as long as gRPC takes it gets a short answer, on
// a connection that stays, and leaves a short record in the log.
func TestLongRequests(t *testing.T) {
	const long = 1_000_000
	c := testConfig(t)
	c.Daemon.Delegation.Destinations = []string{"127.0.0.0/8"}
	r := start(t, c, Options{})
	defer r.stop(t)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	list := slices.Repeat([]gotwampv1.Extension{gotwampv1.Extension_EXTENSION_REFLECT_OCTETS}, long)
	full := gotwampv1.Mode_MODE_FULL
	for name, tt := range map[string]struct {
		spec *gotwampv1.TestSpec
		want string
	}{
		"target":             {&gotwampv1.TestSpec{Target: strings.Repeat("!", long)}, "octets in all)"},
		"extensions":         {&gotwampv1.TestSpec{Target: "127.0.0.1", Mode: full, Extensions: list}, "extensions: 1000000 entries"},
		"require_extensions": {&gotwampv1.TestSpec{Target: "127.0.0.1", Mode: full, RequireExtensions: list}, "require_extensions: 1000000 entries"},
		"stamp_tlvs": {&gotwampv1.TestSpec{
			Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_LIGHT, StampTlvs: slices.Repeat([]gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_LOCATION}, long),
		}, "stamp_tlvs: 1000000 entries"},
	} {
		check := func(rpc string, err error) {
			t.Helper()
			if text := status.Convert(err).Message(); status.Code(err) != codes.InvalidArgument || len(text) > maxStatusText || !strings.Contains(text, tt.want) {
				t.Errorf("%s, %s: %v with %d octets, want InvalidArgument with at most %d and %q", name, rpc, status.Code(err), len(text), maxStatusText, tt.want)
			}
		}
		_, err := client.ResolveTest(t.Context(), &gotwampv1.ResolveTestRequest{Spec: tt.spec})
		check("ResolveTest", err)
		_, err = client.CreateSession(t.Context(), &gotwampv1.CreateSessionRequest{Spec: &gotwampv1.SessionSpec{Name: "s", Spec: tt.spec}})
		check("CreateSession", err)

		before := len(r.logs.String())
		stream, err := client.RunTest(metadata.AppendToOutgoingContext(t.Context(), accessHeader, "delegated"), &gotwampv1.RunTestRequest{Spec: tt.spec})
		if err == nil {
			_, err = stream.Recv()
		}
		check("RunTest", err)
		if record := r.logs.String()[before:]; !strings.Contains(record, "component=audit") || len(record) > 2*maxStatusText {
			t.Errorf("%s: the audit record has %d octets", name, len(record))
		}
	}
}

func TestStatusText(t *testing.T) {
	for _, s := range []string{"", "short", strings.Repeat("a", maxStatusText)} {
		if got := statusText(s); got != s {
			t.Errorf("a text of %d octets became %q", len(s), got)
		}
	}
	for s, octets := range map[string]int{
		strings.Repeat("a", maxStatusText+1):          1,
		strings.Repeat("\n", maxStatusText/2):         3,
		strings.Repeat("\u3042", maxStatusText):       3,
		"x" + strings.Repeat("\u3042", maxStatusText): 3,
	} {
		got := statusText(s)
		if n := octets * len(got); n > maxStatusText+2*48 || n < maxStatusText-100 || !utf8.ValidString(got) || !strings.HasSuffix(got, " octets in all)") {
			t.Errorf("a text of %d octets was cut to %d: %q", len(s), len(got), got[max(0, len(got)-60):])
		}
	}
}

// TestInvalidFileReload: a client that has a file reloaded gets as many of its
// problems as a status holds. The log has them all.
func TestInvalidFileReload(t *testing.T) {
	path := t.TempDir() + "/gotwampd.yaml"
	var b strings.Builder
	b.WriteString("sender:\n  enabled: true\n  sessions:\n")
	for range 100 {
		b.WriteString("    - {name: NO, target: 192.0.2.1, schedule: {frequency: 60s}}\n")
	}
	writeFile(t, path, b.String())
	r := start(t, testConfig(t), Options{ConfigPath: path})
	defer r.stop(t)
	_, err := gotwampv1.NewDaemonServiceClient(r.conn).ReloadConfig(t.Context(), &gotwampv1.ReloadConfigRequest{})
	if text := status.Convert(err).Message(); status.Code(err) != codes.InvalidArgument || len(text) > maxStatusText || !strings.Contains(text, "(100 problems)") {
		t.Errorf("ReloadConfig: %d octets, %q", len(text), text[:min(len(text), 200)])
	}
	if !strings.Contains(r.logs.String(), "sender.sessions[99].name") {
		t.Error("the log lacks the last problem")
	}
}
