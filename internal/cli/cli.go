//declscope:ignore overexported // API for cmd/gotwamp, which shrink does not judge (package main)

// Package cli implements the gotwamp command (SPEC §10): a thin gRPC client
// of gotwampd over its Unix domain socket, or over TCP with mutual TLS
// (--server, ADR 0010). Only "ping --direct", "selftest" and "doctor" measure
// without gotwampd, in their own process and with package testrun (ADR 0019).
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"github.com/Akkanbe/gotwamp/internal/buildinfo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Exit statuses (SPEC §10.4).
const (
	ExitOK          = 0
	ExitFailure     = 1 // all packets lost, or a general error
	ExitUsage       = 2 // bad arguments or configuration
	ExitUnavailable = 3 // gotwampd cannot be reached, or has stopped during a watch
	ExitProtocol    = 4 // protocol or control error
	// ExitBreached and ExitNotEvaluated end a ping whose results do not meet
	// its thresholds (--fail-on, SPEC §7.7).
	ExitBreached     = 5
	ExitNotEvaluated = 6
	ExitInterrupted  = 130 // SIGINT or SIGTERM
)

// exitStatuses explains the exit statuses for "gotwamp capabilities".
//
//declscope:shared // capabilities lists them
var exitStatuses = []struct {
	Code    int    `json:"code"`
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}{
	{ExitOK, "ok", "success; for ping, at least one reply arrived"},
	{ExitFailure, "failure", "every packet of a ping was lost, or a general error"},
	{ExitUsage, "usage", "invalid arguments or configuration"},
	{ExitUnavailable, "unavailable", "gotwampd cannot be reached, or has stopped during a watch"},
	{ExitProtocol, "protocol", "protocol or control error: refused, timed out, no common mode, a required extension not offered, no SSID returned with --stamp-zero-ssid stop"},
	{ExitBreached, "threshold_breached", "a threshold of a ping (--fail-on) was breached"},
	{ExitNotEvaluated, "threshold_not_evaluated", "no threshold of a ping (--fail-on) was breached, and at least one could not be evaluated"},
	{ExitInterrupted, "interrupted", "interrupted (SIGINT or SIGTERM)"},
}

// outputFormats are the values of --output.
//
//declscope:shared // capabilities lists them
var outputFormats = []string{"table", "json", "jsonl"}

// DefaultSocket is the gotwampd API socket used without --socket or
// GOTWAMP_SOCKET.
const DefaultSocket = "/run/gotwamp/gotwampd.sock"

// BuildInfo identifies the gotwamp binary.
type BuildInfo = buildinfo.Info

// Env is the outside world of the command.
type Env struct {
	// Stdin is what mcp reads its requests from; nil is empty.
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// Getenv reads the environment; nil means os.Getenv.
	Getenv func(string) string
	// Dial connects to gotwampd at socket; nil dials the Unix socket.
	Dial func(socket string) (*grpc.ClientConn, error)
	// Interrupt delivers SIGINT and SIGTERM. The first one stops a running
	// ping gracefully (its summary is shown) and cancels other commands;
	// the second cancels everything. Nil means no signals.
	Interrupt <-chan struct{}
}

// exitError carries the exit status of a failed command.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func (e *exitError) Unwrap() error { return e.err }

// isUsageError reports whether err makes gotwamp exit with ExitUsage.
//
//declscope:shared // capabilities tells a wrong flag from an unreachable gotwampd
func isUsageError(err error) bool {
	ee, ok := errors.AsType[*exitError](err)
	return ok && ee.code == ExitUsage
}

// exitf returns an error that makes gotwamp exit with code.
//
//declscope:shared // every subcommand reports its failures through it
func exitf(code int, format string, args ...any) error {
	return &exitError{code: code, err: fmt.Errorf(format, args...)}
}

// exitCode returns the exit status that err makes gotwamp exit with.
//
//declscope:shared // the outcome of a probe is one of several of its command
func exitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	if ee, ok := errors.AsType[*exitError](err); ok {
		return ee.code
	}
	return ExitFailure
}

// globals are the global flags and the environment of one invocation.
//
//declscope:shared // every subcommand reads them
type globals struct {
	info    BuildInfo
	output  string // table | json | jsonl
	timeout time.Duration
	// env is the outside world; subcommands use it through conn and the
	// cobra command's writers.
	//
	//declscope:private
	env Env
	//declscope:private
	socket string
	// remote replaces the socket with the API over TCP when set.
	//
	//declscope:private
	remote remoteFlags
	// connErr is why remote names no gotwampd to connect to.
	//
	//declscope:private
	connErr error
	//declscope:private
	json bool
	//declscope:private
	noColor bool
	// softStop handles the first interrupt instead of a cancel.
	//
	//declscope:private
	softStop atomic.Pointer[func()]
	// started tells that the command itself runs: cobra has accepted the
	// arguments and flags.
	//
	//declscope:private
	started bool
}

// getenv reads the environment.
//
//declscope:shared // ping takes defaults of its flags from it
func (g *globals) getenv(key string) string { return g.env.Getenv(key) }

// onInterrupt makes f handle the first interrupt; nil restores canceling.
//
//declscope:shared // ping stops its run gracefully through it
func (g *globals) onInterrupt(f func()) {
	if f == nil {
		g.softStop.Store(nil)
		return
	}
	g.softStop.Store(&f)
}

// watchInterrupts calls the soft stop or cancel on each interrupt until ctx
// is done, and reports whether one arrived.
func (g *globals) watchInterrupts(ctx context.Context, cancel context.CancelFunc, interrupted *atomic.Bool) {
	for n := 1; ; n++ {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-g.env.Interrupt:
			if !ok {
				return
			}
			interrupted.Store(true)
			if f := g.softStop.Load(); n == 1 && f != nil {
				(*f)()
			} else {
				cancel()
			}
		}
	}
}

// cobraOutput remembers the first write error of Cobra's built-in help
// and version commands. Help can swallow it and version can return it as
// an argument error. The commands of gotwamp use the writer directly.
type cobraOutput struct {
	io.Writer
	err error
}

func (w *cobraOutput) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if w.err == nil {
		w.err = err
	}
	return n, err
}

// Main runs gotwamp with args and returns the exit status. ctx ends on
// SIGINT; a command it interrupts exits with ExitInterrupted.
func Main(ctx context.Context, args []string, info BuildInfo, env Env) int {
	if env.Getenv == nil {
		env.Getenv = os.Getenv
	}
	if env.Stdin == nil {
		env.Stdin = strings.NewReader("")
	}
	if env.Stdout == nil {
		env.Stdout = io.Discard
	}
	if env.Stderr == nil {
		env.Stderr = io.Discard
	}
	g := &globals{env: env, info: info}
	root := newRootCommand(g)
	root.SetArgs(args)
	root.SetIn(env.Stdin)
	out := &cobraOutput{Writer: env.Stdout}
	root.SetOut(out)
	root.SetErr(env.Stderr)
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var interrupted atomic.Bool
	if env.Interrupt != nil {
		go g.watchInterrupts(cmdCtx, cancel, &interrupted)
	}
	cmd, err := root.ExecuteContextC(cmdCtx)
	if out.err != nil {
		err = exitf(ExitFailure, "%w", out.err)
	} else if err == nil {
		err = unknownSubcommand(cmd)
	}
	if err == nil {
		return ExitOK
	}
	if ctx.Err() != nil || (interrupted.Load() && cmdCtx.Err() != nil) {
		return ExitInterrupted
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.err != nil && ee.err.Error() != "" {
			_, _ = fmt.Fprintln(env.Stderr, "gotwamp:", printableLines(ee.err.Error()))
		}
		return ee.code
	}
	_, _ = fmt.Fprintln(env.Stderr, "gotwamp:", printableLines(err.Error()))
	if g.started {
		return ExitFailure // such as an output that cannot be written
	}
	// Anything else comes from cobra: an unknown command, flag or argument.
	return ExitUsage
}

// noteStart makes every command below cmd set started when it runs.
func (g *globals) noteStart(cmd *cobra.Command) {
	for _, c := range cmd.Commands() {
		if run := c.RunE; run != nil {
			c.RunE = func(cmd *cobra.Command, args []string) error {
				g.started = true
				cmd.SetOut(g.env.Stdout)
				return run(cmd, args)
			}
		}
		g.noteStart(c)
	}
}

// unknownSubcommand returns an error when cmd only groups others and got a
// name that is none of them: cobra asks for the help then, as without a name.
func unknownSubcommand(cmd *cobra.Command) error {
	if help, _ := cmd.Flags().GetBool("help"); help || cmd.Runnable() || cmd.Flags().NArg() == 0 {
		return nil
	}
	return fmt.Errorf("unknown command %q for %q (its commands: %[2]s --help)", cmd.Flags().Arg(0), cmd.CommandPath())
}

// maxRPCTimeout, a year, keeps the times that are several of --rpc-timeout and
// the length of a test far from the end of what a Duration holds.
const maxRPCTimeout = 365 * 24 * time.Hour

func newRootCommand(g *globals) *cobra.Command {
	socket := g.env.Getenv("GOTWAMP_SOCKET")
	if socket == "" {
		socket = DefaultSocket
	}
	root := &cobra.Command{
		Use:           "gotwamp",
		Short:         "Command line client of gotwampd, the TWAMP daemon",
		Version:       g.info.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			changed := cmd.Flags().Changed
			if err := g.remote.choose(changed); err != nil {
				return err
			}
			// Many commands need no gotwampd: only connecting reports that the
			// flags or their environment lead to none.
			g.connErr = g.remote.check(changed)
			if !slices.Contains(outputFormats, g.output) {
				return exitf(ExitUsage, "--output %q is not table, json or jsonl", g.output)
			}
			if g.json {
				if changed("output") && g.output != "json" {
					return exitf(ExitUsage, "--json is short for --output json and excludes --output %s: give one of them", g.output)
				}
				g.output = "json"
			}
			name := "timeout"
			if changed("rpc-timeout") { // which ping needs for it
				name = "rpc-timeout"
			}
			switch {
			case g.timeout <= 0:
				return exitf(ExitUsage, "--%s %v leaves gotwampd no time to answer: give a positive duration, such as 30s", name, g.timeout)
			case g.timeout > maxRPCTimeout:
				return exitf(ExitUsage, "--%s %v is too long: give at most %.0fh", name, g.timeout, maxRPCTimeout.Hours())
			}
			return nil
		},
	}
	root.SetVersionTemplate("gotwamp {{.Version}}\n")
	f := root.PersistentFlags()
	f.StringVar(&g.socket, "socket", socket, "gotwampd API socket (env GOTWAMP_SOCKET)")
	g.remote.register(f, g.env.Getenv)
	f.StringVar(&g.output, "output", "table", "output format: table, json or jsonl")
	f.BoolVar(&g.json, "json", false, "shorthand for --output json")
	f.DurationVar(&g.timeout, "timeout", 30*time.Second, "RPC timeout")
	// ping's own -L/--timeout (the loss timeout, SPEC §10.3) hides --timeout
	// there; --rpc-timeout reaches the same setting from every command.
	f.DurationVar(&g.timeout, "rpc-timeout", 30*time.Second, "RPC timeout (the same as --timeout, which ping uses for the loss timeout)")
	f.BoolVar(&g.noColor, "no-color", false, "disable colors (output is never colored yet)")
	root.AddCommand(newVersionCommand(g), newStatusCommand(g), newCapabilitiesCommand(g), newConfigCommand(g), newProfileCommand(g), newPingCommand(g),
		newSessionCommand(g), newStatsCommand(g), newWatchCommand(g), newMCPCommand(g), newReflectorCommand(g))
	root.AddCommand(newSelftestCommand(g), newDoctorCommand(g))
	g.noteStart(root)
	help := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if unknownSubcommand(cmd) == nil { // Main reports it, and stdout stays empty
			help(cmd, args)
		}
	})
	return root
}

// conn connects to gotwampd. The connection is lazy: an unreachable daemon
// shows in the first RPC, which rpcError turns into ExitUnavailable.
//
//declscope:shared // every subcommand that talks to gotwampd connects through it
func (g *globals) conn() (*grpc.ClientConn, error) {
	if g.connErr != nil {
		return nil, g.connErr
	}
	if g.remote.server != "" {
		return g.remote.dial(g.warn)
	}
	if g.env.Dial != nil {
		return g.env.Dial(g.socket)
	}
	// The socket is a literal file name. Parsing it as a gRPC target
	// would split it at '?' or '#' and unescape percent sequences.
	socket := g.socket
	opts := dialOptions(insecure.NewCredentials())
	opts = append(opts, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}))
	c, err := grpc.NewClient("passthrough:///localhost", opts...)
	if err != nil {
		return nil, exitf(ExitUnavailable, "cannot connect to gotwampd at %s: %w", g.socket, err)
	}
	return c, nil
}

// dialOptions are those of every connection to gotwampd. It is the operator's
// own, and a gotwampd that knows no pages answers with the results of a long
// time (stats --since) in one message, beyond the 4 MiB that gRPC takes by
// default.
//
//declscope:shared // --server connects with them too
func dialOptions(creds credentials.TransportCredentials) []grpc.DialOption {
	return []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(math.MaxInt32)),
	}
}

// withConn calls f with a connection to gotwampd, and with a context that ends
// after --rpc-timeout.
//
//declscope:shared // the commands that make one request to gotwampd run in it
func (g *globals) withConn(ctx context.Context, f func(context.Context, *grpc.ClientConn) error) error {
	conn, err := g.conn()
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	return f(ctx, conn)
}

// withPages is withConn for a command that follows the pages of an answer: how
// many there are depends on what gotwampd holds, so the context of f has no
// time limit of its own, and f gives each request the one of page.
//
//declscope:shared // the commands that list sessions, flows and summaries run in it
func (g *globals) withPages(ctx context.Context, f func(context.Context, *grpc.ClientConn) error) error {
	conn, err := g.conn()
	if err != nil {
		return err
	}
	defer conn.Close()
	return f(ctx, conn)
}

// pageTokens detects cycles even when each request meets its deadline.
//
//declscope:shared // the three commands that collect pages track the tokens of one answer
type pageTokens map[string]bool

// check rejects a token that already led to a page in this answer.
//
//declscope:shared // listSessions, listReflectorSessions and sessionStats
func (seen pageTokens) check(token string) error {
	if token != "" {
		if seen[token] {
			return status.Error(codes.FailedPrecondition, "gotwampd returned a repeated page token")
		}
		seen[token] = true
	}
	return nil
}

// page returns a context for one request of withPages, which ends after
// --rpc-timeout.
//
//declscope:shared // the commands that list sessions, flows and summaries ask it for each page
func (g *globals) page(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, g.timeout)
}

// localAPI returns the socket of gotwampd, or false when --server names an
// API over TCP instead, whose settings are then not looked at.
//
//declscope:shared // the doctor checks the socket, and does not connect to other hosts
func (g *globals) localAPI() (socket string, ok bool, err error) {
	if g.remote.server != "" {
		return "", false, nil
	}
	return g.socket, true, g.connErr
}

// warn prints a warning on the standard error.
//
//declscope:shared // ping warns of oversized packets
func (g *globals) warn(msg string) {
	_, _ = fmt.Fprintln(g.env.Stderr, "gotwamp: warning:", printable(msg))
}

// rpcError maps a failed RPC to an exit status.
//
//declscope:shared // every subcommand that talks to gotwampd reports through it
func (g *globals) rpcError(err error) error {
	st, _ := status.FromError(err)
	switch st.Code() {
	case codes.Unavailable:
		at := g.socket
		if g.remote.server != "" {
			at = g.remote.server
		}
		return exitf(ExitUnavailable, "cannot connect to gotwampd at %s: %s", at, st.Message())
	case codes.InvalidArgument:
		return exitf(ExitUsage, "%s", st.Message())
	case codes.Unimplemented:
		return exitf(ExitProtocol, "%s", st.Message())
	case codes.DeadlineExceeded:
		return exitf(ExitFailure, "gotwampd did not answer within --rpc-timeout %v: %s", g.timeout, st.Message())
	case codes.NotFound, codes.AlreadyExists, codes.FailedPrecondition, codes.ResourceExhausted, codes.Aborted:
		// gotwampd's message says it all; the code's name means nothing to
		// an operator.
		return exitf(ExitFailure, "%s", st.Message())
	default:
		return exitf(ExitFailure, "%s: %s", st.Code(), st.Message())
	}
}

// printProto writes m as indented JSON (--output json) or one line
// (--output jsonl).
//
//declscope:shared // the JSON outputs of every subcommand
func (g *globals) printProto(m proto.Message) error {
	opts := protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}
	if g.output == "json" {
		opts.Multiline, opts.Indent = true, "  "
	}
	b, err := opts.Marshal(m)
	if err != nil {
		return exitf(ExitFailure, "encode %T: %w", m, err)
	}
	return printJSON(g.env.Stdout, b)
}
