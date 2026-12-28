package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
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
	// pause is what each request takes, and hangAt the one that gets no
	// answer, 0 for none.
	//
	//declscope:private
	pause time.Duration
	//declscope:private
	hangAt int
	//declscope:private
	calls atomic.Int32 // a request can be in progress when gotwamp has given up
}

func (d *statsDaemon) GetSessionStats(ctx context.Context, req *gotwampv1.GetSessionStatsRequest) (*gotwampv1.GetSessionStatsResponse, error) {
	call := int(d.calls.Add(1))
	if call == d.failAt {
		return nil, status.Error(codes.NotFound, `no session "tokyo"`)
	}
	if call == d.hangAt {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	time.Sleep(d.pause)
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
	t.Parallel()
	for _, tc := range []struct {
		args    string
		n       int
		calls   int32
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
			t.Run(fmt.Sprintf("%s of %d, %s", tc.args, tc.n, output), func(t *testing.T) {
				t.Parallel()
				args := append(strings.Fields("stats tokyo "+tc.args), "--output", output)
				paged, whole := &statsDaemon{n: tc.n}, &statsDaemon{n: tc.n, older: true}
				code, got, errs := paged.run(t, nil, args...)
				oldCode, want, oldErrs := whole.run(t, nil, args...)
				if code != ExitOK || oldCode != ExitOK || errs+oldErrs != "" || got != want {
					t.Errorf("%v of %d: exit %d and %d, %q, %q; %d octets, want %d", args, tc.n, code, oldCode, errs, oldErrs, len(got), len(want))
				}
				if paged.calls.Load() != tc.calls || whole.calls.Load() != 1 {
					t.Errorf("%v of %d: %d requests, want %d; of an older gotwampd %d, want 1", args, tc.n, paged.calls.Load(), tc.calls, whole.calls.Load())
				}
				printed := strings.Count(got, `"run_id"`)
				if output == "table" {
					printed = strings.Count(got, "\n") - 1
				}
				if printed != tc.printed || strings.Contains(got, "page_token") {
					t.Errorf("%v of %d: %d summaries, want %d, or the page token is shown", args, tc.n, printed, tc.printed)
				}
			})
		}
	}
}

// TestStatsPagesFail: nothing is printed when a later page fails.
func TestStatsPagesFail(t *testing.T) {
	if code, out, errs := (&statsDaemon{n: 2500, failAt: 2}).run(t, nil, "stats", "tokyo", "--since", "24h"); code != ExitFailure || out != "" || !strings.Contains(errs, "no session") {
		t.Errorf("exit %d, %q, %q", code, out, errs)
	}
}

// TestStatsPageTimeout: --rpc-timeout is for each page of the statistics and
// not for all of them together.
func TestStatsPageTimeout(t *testing.T) {
	slow(t, "the pages take longer than a time limit of a second")
	const pages, timeout, pause = 6, time.Second, 250 * time.Millisecond
	slow := &statsDaemon{n: pages * 1000, pause: pause}
	begin := time.Now()
	code, out, errs := slow.run(t, nil, "stats", "tokyo", "--since", "24h", "--rpc-timeout", timeout.String())
	if took := time.Since(begin); code != ExitOK || strings.Count(out, "\n") != pages*1000+1 || slow.calls.Load() != pages || took <= timeout {
		t.Errorf("exit %d after %v and %d pages, %d lines: %s", code, took, slow.calls.Load(), strings.Count(out, "\n"), errs)
	}
	for _, at := range []int{1, 3} {
		hangs := &statsDaemon{n: pages * 1000, hangAt: at}
		if code, out, errs := hangs.run(t, nil, "stats", "tokyo", "--since", "24h", "--rpc-timeout", "500ms"); code != ExitFailure || out != "" ||
			!strings.Contains(errs, "gotwampd did not answer within --rpc-timeout 500ms") || int(hangs.calls.Load()) != at {
			t.Errorf("no answer to page %d: exit %d after %d pages, %q, %s", at, code, hangs.calls.Load(), out, errs)
		}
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
