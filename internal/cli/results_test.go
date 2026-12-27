package cli

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// statsDaemon answers GetSessionStats with n summaries, in pages of at most
// 1000 unless it is an older one, which does not know the fields.
//
//declscope:shared // mcptools_test.go reads pages from it
type statsDaemon struct {
	gotwampv1.UnimplementedSenderServiceServer
	n int
	//declscope:private
	older bool
	// failAt is the request that is refused, 0 for none.
	//
	//declscope:private
	failAt int
	//declscope:private
	calls int
}

func (d *statsDaemon) GetSessionStats(_ context.Context, req *gotwampv1.GetSessionStatsRequest) (*gotwampv1.GetSessionStatsResponse, error) {
	d.calls++
	if d.calls == d.failAt {
		return nil, status.Error(codes.NotFound, `no session "tokyo"`)
	}
	first, end := 0, d.n
	if last := int(req.GetLast()); last > 0 {
		first = max(d.n-last, 0)
	}
	resp := &gotwampv1.GetSessionStatsResponse{}
	if !d.older {
		if token := req.GetPageToken(); token != "" {
			first, _ = strconv.Atoi(token)
		}
		if size := min(int(req.GetPageSize()), 1000); size > 0 && first+size < end {
			end = first + size
			token := strconv.Itoa(end)
			resp.NextPageToken = &token
		}
	}
	for i := first; i < end; i++ {
		resp.Summaries = append(resp.Summaries, &gotwampv1.RunSummary{
			RunId: strconv.Itoa(i), Sent: uint32(i), EndedAt: timestamppb.New(time.Unix(1_790_000_000+int64(i), 0)),
			Rtt: &gotwampv1.DelayStats{Samples: 1, Min: durationpb.New(time.Millisecond)},
		})
	}
	return resp, nil
}

// run runs gotwamp with args against d.
//
//declscope:shared // mcptools_test.go reads pages from it
func (d *statsDaemon) run(t *testing.T, input io.Reader, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	lis, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	gotwampv1.RegisterSenderServiceServer(srv, d)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()
	var out, errb strings.Builder
	code = Main(t.Context(), append([]string{"--socket", sock}, args...), BuildInfo{}, Env{
		Stdin: input, Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" },
	})
	return code, out.String(), errb.String()
}

// TestStatsPages: stats prints the same, octet for octet, whether gotwampd
// answers in pages or, an older one, with everything at once.
func TestStatsPages(t *testing.T) {
	for _, tc := range []struct {
		args    string
		n       int
		calls   int
		printed int
	}{
		{"--since 24h", 2500, 3, 2500},
		{"--since 24h", 1000, 1, 1000},
		{"--since 24h", 0, 1, 0},
		{"--since 24h --last 1500", 2500, 2, 1500},
		{"--last 0", 1001, 2, 1001},
		{"", 2500, 1, 10},
	} {
		for _, output := range []string{"table", "json", "jsonl"} {
			args := append(strings.Fields("stats tokyo "+tc.args), "--output", output)
			paged, whole := &statsDaemon{n: tc.n}, &statsDaemon{n: tc.n, older: true}
			code, got, errs := paged.run(t, nil, args...)
			oldCode, want, oldErrs := whole.run(t, nil, args...)
			if code != ExitOK || oldCode != ExitOK || errs+oldErrs != "" || got != want {
				t.Errorf("%v of %d: exit %d and %d, %q, %q; %d octets, want %d", args, tc.n, code, oldCode, errs, oldErrs, len(got), len(want))
			}
			if paged.calls != tc.calls || whole.calls != 1 {
				t.Errorf("%v of %d: %d requests, want %d; of an older gotwampd %d, want 1", args, tc.n, paged.calls, tc.calls, whole.calls)
			}
			printed := strings.Count(got, `"run_id"`)
			if output == "table" {
				printed = strings.Count(got, "\n") - 1
			}
			if printed != tc.printed || strings.Contains(got, "page_token") {
				t.Errorf("%v of %d: %d summaries, want %d, or the page token is shown", args, tc.n, printed, tc.printed)
			}
		}
	}
}

// TestStatsPagesFail: nothing is printed when a later page fails.
func TestStatsPagesFail(t *testing.T) {
	if code, out, errs := (&statsDaemon{n: 2500, failAt: 2}).run(t, nil, "stats", "tokyo", "--since", "24h"); code != ExitFailure || out != "" || !strings.Contains(errs, "no session") {
		t.Errorf("exit %d, %q, %q", code, out, errs)
	}
}

// TestWatchLineHostileName: the name of a session comes from gotwampd, and an
// older one may not restrict it.
func TestWatchLineHostileName(t *testing.T) {
	line := watchLine(&gotwampv1.TestEvent{
		Session: "s\x1b[31m\nforged \u009b",
		Event:   &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{}},
	})
	if strings.ContainsAny(line, "\x1b\n\u009b") || !strings.Contains(line, `s\x1b[31m\nforged \u009b`) {
		t.Errorf("%q", line)
	}
}
