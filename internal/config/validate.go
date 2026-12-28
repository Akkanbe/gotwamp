package config

import (
	"fmt"
	"maps"
	"math"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/profile"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/twamp/deviate"
)

// Problem is one finding of Validate.
type Problem struct {
	// Path is the dotted path of the offending key, such as
	// "sender.sessions[2].interval". Empty for problems of the whole file.
	Path string
	// Message says what is wrong.
	Message string
}

// String formats p as "path: message".
func (p Problem) String() string {
	if p.Path == "" {
		return p.Message
	}
	return p.Path + ": " + p.Message
}

// maxProblems is how many problems an Error lists. Nobody reads more, and the
// request of a client can have any number.
const maxProblems = 1000

// Error is a configuration that failed validation. It lists every problem, up
// to maxProblems.
type Error struct {
	Problems []Problem
}

// Error lists the problems, one per line.
func (e *Error) Error() string {
	lines := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		lines[i] = "  " + p.String()
	}
	noun := "problems"
	if len(e.Problems) == 1 {
		noun = "problem"
	}
	return fmt.Sprintf("invalid configuration (%d %s):\n%s", len(e.Problems), noun, strings.Join(lines, "\n"))
}

// MaxInterval is the longest interval of a test, and of a row of a comparison.
const MaxInterval = maxTestDuration

// Validation limits (SPEC §9.2).
const (
	maxCount = 1_000_000
	// maxPBKDF2Count bounds max_pbkdf2_count: a server can make the client
	// compute that many iterations, about a second that nothing interrupts.
	maxPBKDF2Count    = 1 << 22
	maxRateLimit      = 100_000_000
	maxPadding        = 9000
	unfragmentedLimit = 1472 // largest Sender payload in one IPv4 packet on a 1500 MTU
	maxLabels         = 8
	minWindowPackets  = 10
	maxUDPPayload     = 65507
	maxSocketPath     = 107 // sun_path holds 108 bytes, NUL included
	// maxTestDuration bounds the interval and the timeouts of a test, so
	// that one request cannot hold a socket or a run for days.
	maxTestDuration = time.Hour
	// maxScheduleDuration bounds the frequency, jitter and window of a session.
	maxScheduleDuration = 24 * time.Hour
	maxTxTimestampWait  = time.Second
	minSetupTimeout     = time.Second
	maxSetupTimeout     = time.Hour
	maxHostName         = 253
	maxLabelValue       = 256
	maxConcurrency      = 1024
	maxSessions         = 100_000
	maxDelegatedRate    = 1000    // the shortest interval is 1 ms
	maxDelegatedPackets = 100_000 // that of an ad hoc test
	maxPacketBudget     = 1_000_000_000
	maxKeyID            = 80 // RFC 4656 §3.1
	maxOTLPQueue        = 1_000_000
	maxOTLPBatch        = 1000
	maxOTLPWait         = 5 * time.Minute
	// A receive buffer of 4 KiB still holds a test packet. The kernel
	// doubles the size it is asked for in a 32-bit integer, which 1 GiB
	// overflows.
	minReadBuffer = 4 << 10
	maxReadBuffer = 512 << 20
)

var (
	sessionNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	labelKeyRE    = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	// reservedLabel are the label names the Prometheus exporter uses itself
	// on session metrics (export/prom's reserved).
	reservedLabel = []string{"session", "target", "mode", "direction", "stat", "kind", "result", "stage", "reason", "le"}
	jsonlRecords  = []string{"run_summary", "window_summary", "run_error", "packet"}
)

// checker collects problems and warnings.
type checker struct {
	problems, warnings []Problem
}

func (k *checker) errorf(path, format string, args ...any) {
	if len(k.problems) > maxProblems {
		return
	}
	k.problems = append(k.problems, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

func (k *checker) warnf(path, format string, args ...any) {
	k.warnings = append(k.warnings, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

func (k *checker) oneOf(path, value string, allowed ...string) {
	if !slices.Contains(allowed, value) {
		k.errorf(path, "%q is not one of %s", value, strings.Join(allowed, ", "))
	}
}

// profile checks the parameters of a test against its peer profile.
func (k *checker) profile(path string, p *TestParams) {
	if p.Profile == "" {
		return
	}
	k.oneOf(path+".profile", p.Profile, profile.Names()...)
	for _, c := range profileConflicts(p) {
		k.errorf(path+"."+c.Path, "%s", c.Message)
	}
}

func (k *checker) between(path string, v, lo, hi int) {
	if v < lo || v > hi {
		k.errorf(path, "%d is out of range %d-%d", v, lo, hi)
	}
}

// readBuffer checks a socket receive buffer; 0 is the default.
func (k *checker) readBuffer(path string, v Size) {
	if v != 0 && (v < minReadBuffer || v > maxReadBuffer) {
		k.errorf(path, "%d is neither 0 (the default, 1MiB) nor 4KiB-512MiB", v)
	}
}

// notText names what r is if free text may not have it, and is empty for every
// other character. Free text ends up in logs, on terminals and in the tools
// that read the results: a control character (U+0000 to U+001F and U+007F to
// U+009F) can make a terminal act, a bidirectional control (U+061C, U+200E,
// U+200F, U+202A to U+202E and U+2066 to U+2069) shows the text around it in
// another order, and U+2028 and U+2029 end a line for some readers.
func notText(r rune) string {
	switch {
	case unicode.IsControl(r):
		return "control character"
	case unicode.Is(unicode.Bidi_Control, r):
		return "bidirectional control"
	case r == '\u2028':
		return "line separator"
	case r == '\u2029':
		return "paragraph separator"
	}
	return ""
}

// hasNotText reports whether s has a character that free text may not have.
//
//declscope:shared // ParseAddrPort (values.go) checks the zone of an address with it
func hasNotText(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return notText(r) != "" })
}

// text refuses what free text may not have.
func (k *checker) text(path, value string) {
	for _, r := range value {
		if what := notText(r); what != "" {
			k.errorf(path, "holds the %s %U; remove it", what, r)
			return
		}
	}
}

// freeText checks the paths and names that have no other form.
func (k *checker) freeText(c *Config) {
	type entry struct{ key, value string }
	api := &c.Daemon.API
	list := []entry{
		{"daemon.api.socket", api.Socket},
		{"daemon.api.socket_group", api.SocketGroup},
		{"daemon.metrics.listen", c.Daemon.Metrics.Listen},
		{"sender.keys_file", c.Sender.KeysFile},
	}
	if api.TCP.Listen != "" {
		list = append(list, entry{"daemon.api.tcp.ca", api.TCP.CA}, entry{"daemon.api.tcp.cert", api.TCP.Cert}, entry{"daemon.api.tcp.key", api.TCP.Key})
	}
	if c.Reflector.Enabled {
		list = append(list, entry{"reflector.control.keys_file", c.Reflector.Control.KeysFile}, entry{"reflector.light.stamp_keys_file", c.Reflector.Light.STAMPKeysFile})
	}
	if c.Store.Backend == "sqlite" {
		list = append(list, entry{"store.sqlite.path", c.Store.SQLite.Path})
	}
	if j := &c.Export.JSONL; j.Enabled {
		list = append(list, entry{"export.jsonl.path", j.Path})
	}
	if o := &c.Export.OTLP; o.Enabled {
		list = append(list, entry{"export.otlp.url_path", o.URLPath}, entry{"export.otlp.headers_file", o.HeadersFile},
			entry{"export.otlp.tls.ca", o.TLS.CA}, entry{"export.otlp.tls.cert", o.TLS.Cert},
			entry{"export.otlp.tls.key", o.TLS.Key}, entry{"export.otlp.tls.server_name", o.TLS.ServerName})
	}
	for _, e := range list {
		k.text(e.key, e.value)
	}
}

// entryPath is the path of the entry key of the map at path. A key that is
// not text is quoted: the path is printed.
//
//declscope:shared // the warnings of a session (noeffect.go) name its labels
func entryPath(path, key string) string {
	if hasNotText(key) {
		key = strconv.Quote(key)
	}
	return path + "." + key
}

func (k *checker) positive(path string, d time.Duration) {
	if d <= 0 {
		k.errorf(path, "must be positive, got %v", d)
	}
}

func (k *checker) nonNegative(path string, d time.Duration) {
	if d < 0 {
		k.errorf(path, "must not be negative, got %v", d)
	}
}

func (k *checker) addrPorts(path string, list []string) {
	seen := map[string]bool{}
	for i, s := range list {
		p := fmt.Sprintf("%s[%d]", path, i)
		ap, err := ParseAddrPort(s)
		if err != nil {
			k.errorf(p, "%v", err)
			continue
		}
		if seen[ap.String()] {
			k.errorf(p, "%v is listed twice", ap)
		}
		seen[ap.String()] = true
	}
}

// lightListeners checks the Light listeners. Two may share an address when
// they are bound to different interfaces; the kernel refuses to bind it both
// with and without one.
func (k *checker) lightListeners(path string, list []LightListener) {
	seen := map[netip.AddrPort][]string{}
	for i, l := range list {
		p := fmt.Sprintf("%s[%d]", path, i)
		k.interfaceName(p+".interface", l.Interface)
		ap, err := ParseAddrPort(l.Listen)
		if err != nil {
			k.errorf(p, "%v", err)
			continue
		}
		others := seen[ap]
		switch {
		case slices.Contains(others, l.Interface):
			k.errorf(p, "%v is listed twice", ap)
		case len(others) > 0 && (l.Interface == "" || slices.Contains(others, "")):
			k.errorf(p, "%v is listed with and without an interface; the kernel binds only one of them", ap)
		}
		seen[ap] = append(others, l.Interface)
	}
}

func (k *checker) prefixes(path string, list []string) {
	for i, s := range list {
		if _, err := ParsePrefix(s); err != nil {
			k.errorf(fmt.Sprintf("%s[%d]", path, i), "%v", err)
		}
	}
}

func (k *checker) portRange(path, s string) {
	if _, err := ParsePortRange(s); err != nil {
		k.errorf(path, "%v", err)
	}
}

// portRanges checks a list of ports and ranges.
func (k *checker) portRanges(path string, list []string) {
	for i, s := range list {
		k.portRange(fmt.Sprintf("%s[%d]", path, i), s)
	}
}

// Validate checks c, records its warnings (see Warnings) and returns an
// *Error when anything is wrong.
func (c *Config) Validate() error {
	var k checker
	if c.Version != 1 {
		k.errorf("version", "%d is not supported (want 1)", c.Version)
	}
	if !c.Sender.Enabled && !c.Reflector.Enabled {
		k.errorf("", "neither sender.enabled nor reflector.enabled is true")
	}
	k.daemon(&c.Daemon)
	k.sender(&c.Sender)
	k.delegatedDefaults(c)
	if n, limit := len(c.Sender.Sessions), c.Daemon.Limits.MaxSessions; limit > 0 && n > limit {
		k.errorf("sender.sessions", "%d sessions exceed daemon.limits.max_sessions (%d)", n, limit)
	}
	if c.Reflector.Enabled {
		k.reflector(&c.Reflector)
	}
	k.store(&c.Store)
	k.freeText(c)
	if j := c.Export.JSONL; j.Enabled {
		if j.Path == "" {
			k.errorf("export.jsonl.path", "is required when export.jsonl.enabled is true")
		}
		for i, r := range j.Records {
			k.oneOf(fmt.Sprintf("export.jsonl.records[%d]", i), r, jsonlRecords...)
		}
		if len(j.Records) == 0 {
			k.warnf("export.jsonl.records", "is empty, which means the default, %s: remove the key for that, or set export.jsonl.enabled to false to write nothing",
				strings.Join(Default().Export.JSONL.Records, ", "))
		}
		k.between("export.jsonl.rotate.max_files", j.Rotate.MaxFiles, 0, 1_000_000)
	}
	if c.Export.OTLP.Enabled {
		k.otlp(&c.Export.OTLP)
	}
	c.warnings = k.warnings
	return k.err()
}

func (k *checker) daemon(d *Daemon) {
	if !filepath.IsAbs(d.API.Socket) {
		k.errorf("daemon.api.socket", "%q is not an absolute path", d.API.Socket)
	} else if len(d.API.Socket) > maxSocketPath {
		k.errorf("daemon.api.socket", "path is %d bytes long; Unix domain sockets allow at most %d", len(d.API.Socket), maxSocketPath)
	}
	if _, err := d.API.FileMode(); err != nil {
		k.errorf("daemon.api.socket_mode", "%v", err)
	}
	k.apiTCP(&d.API.TCP)
	if d.Metrics.Listen != "" {
		if _, port, err := net.SplitHostPort(d.Metrics.Listen); err != nil {
			k.errorf("daemon.metrics.listen", "%q is not host:port", d.Metrics.Listen)
		} else if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 {
			k.errorf("daemon.metrics.listen", "port %q is not 1-65535", port)
		}
	}
	for i, b := range d.Metrics.RTTBuckets {
		if b <= 0 || (i > 0 && b <= d.Metrics.RTTBuckets[i-1]) {
			k.errorf(fmt.Sprintf("daemon.metrics.rtt_buckets[%d]", i), "buckets must be positive and increasing, got %v", b)
		}
	}
	k.oneOf("daemon.log.level", d.Log.Level, "debug", "info", "warn", "error")
	k.oneOf("daemon.log.format", d.Log.Format, "json", "text")
	k.oneOf("daemon.timestamping", d.Timestamping, "auto", "hardware", "kernel", "userspace")
	k.interfaceName("daemon.hardware_interface", d.HardwareInterface)
	if d.HardwareInterface != "" && d.Timestamping != "hardware" {
		k.warnf("daemon.hardware_interface", "is ignored unless daemon.timestamping is hardware")
	}
	k.oneOf("daemon.clock.sync", d.Clock.Sync, "auto", "synced", "unsynced")
	k.nonNegative("daemon.clock.max_error", d.Clock.MaxError)
	k.nonNegative("daemon.clock.userspace_error", d.Clock.UserspaceError)
	k.nonNegative("daemon.clock.kernel_error", d.Clock.KernelError)
	k.nonNegative("daemon.clock.hardware_error", d.Clock.HardwareError)
	if _, err := clock.ParseTAI(d.Clock.TAIOffset); err != nil || d.Clock.TAIOffset == "" {
		k.errorf("daemon.clock.tai_offset", "%q is neither auto nor a number of whole seconds in 0s-100s", d.Clock.TAIOffset)
	}
	k.between("daemon.limits.max_samples_per_run", d.Limits.MaxSamplesPerRun, 1, 10_000_000)
	k.between("daemon.limits.result_history", d.Limits.ResultHistory, 1, 1_000_000)
	k.between("daemon.limits.max_concurrent_tests", d.Limits.MaxConcurrentTests, 1, maxConcurrency)
	k.between("daemon.limits.max_watchers", d.Limits.MaxWatchers, 1, maxConcurrency)
	k.between("daemon.limits.max_sessions", d.Limits.MaxSessions, 1, maxSessions)
	k.delegation(d)
}

// interfaceName checks the name of a network interface; empty means none.
func (k *checker) interfaceName(path, name string) {
	// IFNAMSIZ is 16 with the NUL; a name has no slash or white space.
	if len(name) > 15 || strings.ContainsAny(name, "/ ") || hasNotText(name) {
		k.errorf(path, "%q is not an interface name", name)
	}
}

// apiTCP checks the API over TCP, which is never served without mutual TLS
// (ADR 0010).
func (k *checker) apiTCP(t *APITCP) {
	const path = "daemon.api.tcp"
	if t.Listen == "" {
		if t.CA != "" || t.Cert != "" || t.Key != "" || len(t.AllowedNames) > 0 || len(t.DelegatedNames) > 0 || len(t.ReadOnlyNames) > 0 {
			k.warnf(path, "TLS settings are ignored while daemon.api.tcp.listen is empty")
		}
		return
	}
	if _, err := ParseAddrPort(t.Listen); err != nil {
		k.errorf(path+".listen", "%v", err)
	}
	for _, f := range []struct{ key, value string }{{"ca", t.CA}, {"cert", t.Cert}, {"key", t.Key}} {
		if f.value == "" {
			k.errorf(path+"."+f.key, "is required: the API is served over TCP with mutual TLS only")
		} else if !filepath.IsAbs(f.value) {
			k.errorf(path+"."+f.key, "%q is not an absolute path", f.value)
		}
	}
	// A name has one level of access.
	type list struct {
		key   string
		names []string
	}
	lists := []list{{"allowed_names", t.AllowedNames}, {"delegated_names", t.DelegatedNames}, {"read_only_names", t.ReadOnlyNames}}
	for l, own := range lists {
		for i, n := range own.names {
			p := fmt.Sprintf("%s.%s[%d]", path, own.key, i)
			if strings.TrimSpace(n) == "" {
				k.errorf(p, "is empty")
				continue
			}
			k.text(p, n)
			for _, other := range lists[:l] {
				if slices.ContainsFunc(other.names, func(o string) bool { return strings.EqualFold(o, n) }) {
					k.errorf(p, "%q is in %s too; list a name once", n, other.key)
				}
			}
		}
	}
	if len(t.AllowedNames)+len(t.DelegatedNames)+len(t.ReadOnlyNames) == 0 {
		k.warnf(path+".allowed_names", "is empty: every client certificate the CA signs may manage gotwampd")
	}
}

// security checks the security mode and key of a test at path.
func (k *checker) security(path string, p *TestParams, keysFile string) {
	if p.Security == "" || p.Security == "unauthenticated" {
		return
	}
	if p.KeyID == "" {
		k.errorf(path+".key_id", "is required with security %s", p.Security)
	}
	if keysFile == "" {
		k.errorf("sender.keys_file", "is required with security %s at %s", p.Security, path)
	}
}

func (k *checker) sender(s *Sender) {
	k.readBuffer("sender.read_buffer", s.ReadBuffer)
	k.params("sender.defaults", &s.Defaults, true)
	// A test starts from the defaults with their profile in them, which can
	// supply what another key needs, such as stamp.
	applied := s.Defaults.Profiled()
	k.combined("sender.defaults", &applied)
	if applied.Mode == s.Defaults.Mode {
		// Otherwise the defaults hold keys for the tests of both modes.
		k.otherMode("sender.defaults", &s.Defaults)
	}
	k.security("sender.defaults", &s.Defaults, s.KeysFile)
	k.stampSessions(s, &applied)
	applied.Resolve(applied)
	k.profile("sender.defaults", &applied)
	if s.Defaults.Mode == "light" && applied.Mode == "light" && s.Defaults.Security != "unauthenticated" {
		k.errorf("sender.defaults.security", "TWAMP Light is unauthenticated only")
	}
	if len(s.Sessions) > 0 && !s.Enabled {
		k.warnf("sender.sessions", "%d sessions are defined but sender.enabled is false", len(s.Sessions))
	}
	k.problems = append(k.problems, controlGroups(s.Sessions)...)
	names := map[string]int{}
	for i := range s.Sessions {
		ss := &s.Sessions[i]
		path := fmt.Sprintf("sender.sessions[%d]", i)
		if j, dup := names[ss.Name]; dup && sessionNameRE.MatchString(ss.Name) {
			k.errorf(path+".name", "%q is also the name of sender.sessions[%d]", ss.Name, j)
		}
		names[ss.Name] = i
		k.session(path, ss)
		explicit := ss.Security != s.Defaults.Security || ss.KeyID != s.Defaults.KeyID
		switch {
		case ss.Mode == "light" && explicit && ss.Security != "unauthenticated":
			// A Light session ignores the mode sender.defaults gives it, but
			// one it asks for itself is a mistake (RFC 5357 Appendix I
			// leaves the keys of Light undefined).
			k.errorf(path+".security", "TWAMP Light is unauthenticated only")
		case explicit && ss.Mode != "light":
			k.security(path, &ss.TestParams, s.KeysFile)
		}
	}
}

// session checks one monitoring session at path.
func (k *checker) session(path string, ss *Session) {
	if !sessionNameRE.MatchString(ss.Name) {
		k.errorf(path+".name", "%q does not match %s", ss.Name, sessionNameRE)
	}
	k.endpoints(path, ss.Target, ss.IPV, ss.Source)
	k.problems = append(k.problems, controlGroup(path, ss)...)
	k.schedule(path, ss)
	k.test(path, &ss.TestParams, ss.Schedule.Type != "continuous")
	k.lightKey(path, &ss.TestParams)
	k.profile(path, &ss.TestParams)
	k.labels(path+".labels", ss.Labels)
}

// endpoints checks the target and the address selection of a test.
func (k *checker) endpoints(path, target, ipv, source string) {
	if target == "" {
		k.errorf(path+".target", "is required")
	} else if !validTarget(target) {
		k.errorf(path+".target", "%q is neither an IP address nor a host name", target)
	}
	if ipv != "" {
		k.oneOf(path+".ipv", ipv, "auto", "4", "6")
	}
	if source != "" && net.ParseIP(source) == nil {
		if a, err := netip.ParseAddr(source); err == nil {
			k.errorf(path+".source", "%q has a zone, which a source address cannot have: write %s, and set interface to its interface", source, a.WithZone(""))
			return
		}
		k.errorf(path+".source", "%q is not an IP address", source)
	}
}

// linkLocalSource is what a link-local source address without an interface
// means, to which the kernel refuses to bind a socket.
const linkLocalSource = "%s is a link-local address, which no run can use without its interface: set interface"

// linkLocalProblems lists the link-local addresses that s has without their
// interface. They are no errors: a file with one has always loaded.
//
//declscope:shared // Session.Warnings has them for the file and for the API
func linkLocalProblems(s *Session) (list []Problem) {
	if s.Interface != "" {
		return nil
	}
	if linkLocal(s.Target) {
		list = append(list, Problem{Path: "target", Message: fmt.Sprintf("%s is a link-local address, which no run can reach without its interface: write that as a zone, as in %s%%eth0, or set interface", s.Target, s.Target)})
	}
	if linkLocal(s.Source) {
		list = append(list, Problem{Path: "source", Message: fmt.Sprintf(linkLocalSource, s.Source)})
	}
	return list
}

// linkLocal reports whether s is an IPv6 link-local address without a zone.
func linkLocal(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Unmap().Is6() && a.IsLinkLocalUnicast() && a.Zone() == ""
}

// ValidName reports whether name is a valid monitoring session name:
// [a-z0-9][a-z0-9_-]{0,62}.
func ValidName(name string) bool { return sessionNameRE.MatchString(name) }

// ValidateSession checks one monitoring session, such as one created
// through the API, as Validate checks each of sender.sessions[]. Problems
// are reported as an *Error with paths relative to the session.
func ValidateSession(s *Session) error {
	var k checker
	k.session("session", s)
	return k.err()
}

// ValidateTest checks the parameters of an ad-hoc test: target, address
// selection and test parameters, with a count of 1 to maxCount.
func ValidateTest(target, ipv, source string, p *TestParams) error {
	var k checker
	k.endpoints("test", target, ipv, source)
	if p.Interface == "" && linkLocal(source) {
		k.errorf("test.source", linkLocalSource, source)
	}
	k.test("test", p, true)
	k.lightKey("test", p)
	k.evaluable("test", p, int64(p.Count))
	k.profile("test", p)
	return k.err()
}

func (k *checker) err() error {
	if len(k.problems) > maxProblems {
		k.problems = append(k.problems[:maxProblems], Problem{Message: fmt.Sprintf("there are more than these %d problems; the others are not listed", maxProblems)})
	}
	if len(k.problems) > 0 {
		return &Error{Problems: k.problems}
	}
	return nil
}

func (k *checker) schedule(path string, s *Session) {
	sc := s.Schedule
	switch sc.Type {
	case "periodic", "":
		k.positive(path+".schedule.frequency", sc.Frequency)
		k.atMost(path+".schedule.frequency", sc.Frequency, maxScheduleDuration)
		k.nonNegative(path+".schedule.jitter", sc.Jitter)
		k.atMost(path+".schedule.jitter", sc.Jitter, maxScheduleDuration)
		need, formula := runLength(s.Count, s.Interval, s.Timeout), "count × interval + timeout + 1s"
		if s.IntervalDistribution == "exponential" {
			// The packets of a run take count × interval on average only.
			need = runLength(1, deviate.Budget(s.Count, s.Interval), s.Timeout)
			formula = "(count + 6√count + 18) × interval + timeout + 1s"
		}
		if sc.Frequency > 0 && sc.Frequency < need {
			k.errorf(path+".schedule.frequency", "%v is shorter than %s = %v", sc.Frequency, formula, need)
		}
		k.evaluable(path, &s.TestParams, int64(s.Count))
	case "continuous":
		k.positive(path+".schedule.window", sc.Window)
		k.atMost(path+".schedule.window", sc.Window, maxScheduleDuration)
		if sc.Window > 0 && s.Interval > 0 && sc.Window/s.Interval < minWindowPackets {
			k.errorf(path+".schedule.window", "%v holds fewer than %d intervals of %v", sc.Window, minWindowPackets, s.Interval)
		}
		if s.Interval > 0 {
			k.evaluable(path, &s.TestParams, int64(sc.Window/s.Interval))
		}
	default:
		k.oneOf(path+".schedule.type", sc.Type, "periodic", "continuous")
	}
}

// test checks the parameters of a test: params, and what they are together.
func (k *checker) test(path string, p *TestParams, checkCount bool) {
	k.params(path, p, checkCount)
	k.combined(path, p)
	k.otherMode(path, p)
}

// params checks each test parameter by itself. checkCount is false for
// continuous sessions, whose count follows from the window.
func (k *checker) params(path string, p *TestParams, checkCount bool) {
	k.oneOf(path+".mode", p.Mode, "full", "light")
	k.between(path+".control_port", p.ControlPort, 1, 65535)
	k.between(path+".receiver_port", p.ReceiverPort, 0, 65535)
	k.between(path+".sender_port", p.SenderPort, 0, 65535)
	k.portRange(path+".sender_port_range", p.SenderPortRange)
	k.interfaceName(path+".interface", p.Interface)
	if checkCount {
		k.between(path+".count", p.Count, 1, maxCount)
	}
	if p.Interval < time.Millisecond {
		k.errorf(path+".interval", "%v is shorter than 1ms", p.Interval)
	}
	k.atMost(path+".interval", p.Interval, maxTestDuration)
	k.oneOf(path+".interval_distribution", p.IntervalDistribution, "fixed", "exponential")
	k.positive(path+".timeout", p.Timeout)
	k.atMost(path+".timeout", p.Timeout, maxTestDuration)
	if p.Padding != paddingUnset {
		k.between(path+".padding", p.Padding, 0, maxPadding)
	}
	k.oneOf(path+".padding_fill", p.PaddingFill, "auto", "random", "zero")
	k.between(path+".ttl", p.TTL, 1, 255)
	k.positive(path+".control_timeout", p.ControlTimeout)
	k.atMost(path+".control_timeout", p.ControlTimeout, maxTestDuration)
	// RFC 4656 §3.1: Count is at least 1024, so a lower limit accepts no server.
	k.between(path+".max_pbkdf2_count", p.MaxPBKDF2Count, 1024, maxPBKDF2Count)
	k.nonNegative(path+".end_delay", p.EndDelay)
	k.atMost(path+".end_delay", p.EndDelay, maxTestDuration)
	k.oneOf(path+".start_time", p.StartTime, "zero", "now")
	k.nonNegative(path+".tx_timestamp_wait", p.TxTimestampWait)
	k.atMost(path+".tx_timestamp_wait", p.TxTimestampWait, maxTxTimestampWait)
	k.oneOf(path+".reflector_sequence", p.ReflectorSequence, "stateful", "copy_sender")
	k.oneOf(path+".security", p.Security, "unauthenticated", "authenticated", "encrypted", "mixed")
	if len(p.KeyID) > maxKeyID || !utf8.ValidString(p.KeyID) {
		k.errorf(path+".key_id", "is not UTF-8 of at most %d octets", maxKeyID)
	}
	k.text(path+".key_id", p.KeyID)
	k.list(path+".extensions", p.Extensions, extensions)
	k.list(path+".require_extensions", p.RequireExtensions, offeredExtensions)
	k.between(path+".octets_to_reflect", p.OctetsToReflect, 0, 65535)
	k.between(path+".padding_to_reflect", p.PaddingToReflect, 0, 65535)
	k.oneOf(path+".timestamp_format", p.TimestampFormat, "ntp", "ptpv2")
	k.criteria(path, p)
	k.stamp(path, p)
}

// combined checks the parameters of a test against each other.
func (k *checker) combined(path string, p *TestParams) {
	// Symmetrical Size is left out: it applies only where the server offers
	// it.
	header := p.header()
	size, sent := header+p.Padding, header+p.Padding
	// With DSCP and ECN Monitoring the reply holds every octet to reflect
	// after its 44-octet header, and can be longer than the test packet.
	if p.Mode == "full" && p.DSCPECNMonitoring && !p.STAMP && header == 14 && !slices.Contains(p.Extensions, "symmetrical_size") {
		size = max(size, 44+p.PaddingToReflect)
	}
	switch {
	case p.DontFragment && sent > unfragmentedLimit:
		k.warnf(path+".padding", "%d makes the packet larger than %d octets, which with dont_fragment is lost on a 1500-octet IPv4 path, or not sent", p.Padding, unfragmentedLimit)
	case size > unfragmentedLimit:
		k.warnf(path+".padding", "%d makes the packet larger than %d octets, which fragments on a 1500-octet IPv4 path", p.Padding, unfragmentedLimit)
	}
	k.combinedSTAMP(path, p)
}

// otherMode refuses the keys that p sets and that apply to the other mode only.
func (k *checker) otherMode(path string, p *TestParams) {
	for _, key := range p.otherModeKeys() {
		k.errorf(path+"."+key, "does not apply to %s mode", p.Mode)
	}
}

// criteria checks the keys of Criteria.
func (k *checker) criteria(path string, p *TestParams) {
	if _, err := stats.ParseThresholds(p.Thresholds); err != nil {
		k.errorf(path+".thresholds", "%v", err)
	}
	k.between(path+".min_samples", p.MinSamples, 1, maxCount)
	k.nonNegative(path+".accuracy_budget", p.AccuracyBudget)
	k.atMost(path+".accuracy_budget", p.AccuracyBudget, maxTestDuration)
}

// evaluable refuses thresholds that no result of a test with that many
// packets could be measured against. sender.defaults are not checked: a
// session can have a count of its own.
func (k *checker) evaluable(path string, p *TestParams, packets int64) {
	if p.Thresholds != "" && packets > 0 && int64(p.MinSamples) > packets {
		k.errorf(path+".min_samples", "%d is more than the %d packets of the test: no threshold could be evaluated", p.MinSamples, packets)
	}
}

// otherModeKeys lists the keys p sets that apply to the other mode only:
// the Full extensions and security in a Light test, STAMP in a Full one.
func (p *TestParams) otherModeKeys() []string {
	var keys []string
	switch p.Mode {
	case "light":
		if len(p.Extensions) > 0 {
			keys = append(keys, "extensions")
		}
		if len(p.RequireExtensions) > 0 {
			keys = append(keys, "require_extensions")
		}
		if p.OctetsToReflect != 0 {
			keys = append(keys, "octets_to_reflect")
		}
		if p.PaddingToReflect != 0 {
			keys = append(keys, "padding_to_reflect")
		}
	case "full":
		if p.STAMP {
			keys = append(keys, "stamp")
		}
	}
	return keys
}

// list checks that every value of a list is one of allowed, once.
func (k *checker) list(path string, values, allowed []string) {
	seen := map[string]bool{}
	for i, v := range values {
		p := fmt.Sprintf("%s[%d]", path, i)
		k.oneOf(p, v, allowed...)
		if seen[v] {
			k.errorf(p, "%q is listed twice", v)
		}
		seen[v] = true
	}
}

// runLength is count × interval + timeout + 1s, saturating instead of
// overflowing for out-of-range inputs.
func runLength(count int, interval, timeout time.Duration) time.Duration {
	const limit = time.Duration(math.MaxInt64)
	if count < 0 || interval < 0 || timeout < 0 {
		return 0
	}
	if interval > 0 && time.Duration(count) > (limit-timeout-time.Second)/interval {
		return limit
	}
	return time.Duration(count)*interval + timeout + time.Second
}

// RunLength is how long a run of p can take: until the last packet is sent,
// the timeout, the end_delay of a Full test, and a second for the rest. A
// control connection that is slower than that adds to it.
func (p *TestParams) RunLength() time.Duration {
	length := runLength(p.Count, p.Interval, p.Timeout)
	if p.IntervalDistribution == "exponential" {
		length = runLength(1, deviate.Budget(p.Count, p.Interval), p.Timeout)
	}
	if p.Mode == "full" && p.EndDelay > 0 {
		length += min(p.EndDelay, math.MaxInt64-length)
	}
	return length
}

// hostChar reports whether c may appear in a host name label.
func hostChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

func (k *checker) atMost(path string, d, limit time.Duration) {
	if d > limit {
		k.errorf(path, "%v exceeds %v", d, limit)
	}
}

// validTarget accepts an IP address (with a zone for link-local ones) or a
// host name of letters, digits, '-' and '_' in dot-separated labels of at
// most 63 octets, 253 octets in all, with an optional trailing dot.
func validTarget(s string) bool {
	if a, err := netip.ParseAddr(s); err == nil {
		return !hasNotText(a.Zone())
	}
	if len(s) > maxHostName {
		return false
	}
	labels := strings.Split(strings.TrimSuffix(s, "."), ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !hostChar(c) {
				return false
			}
		}
	}
	return true
}

func (k *checker) labels(path string, labels map[string]string) {
	if len(labels) > maxLabels {
		k.errorf(path, "%d labels exceed the limit of %d", len(labels), maxLabels)
	}
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		p := entryPath(path, key)
		switch {
		case !labelKeyRE.MatchString(key):
			k.errorf(p, "label name does not match %s", labelKeyRE)
		case slices.Contains(reservedLabel, key):
			k.errorf(p, "label name is reserved")
		case len(labels[key]) > maxLabelValue || !utf8.ValidString(labels[key]):
			k.errorf(p, "label value must be valid UTF-8 of at most %d octets", maxLabelValue)
		}
		k.text(p, labels[key])
	}
}

func (k *checker) reflector(r *Reflector) {
	c := r.Control
	k.addrPorts("reflector.control.listen", c.Listen)
	k.interfaceName("reflector.control.interface", c.Interface)
	k.prefixes("reflector.control.acl", c.ACL)
	k.between("reflector.control.max_connections", c.MaxConnections, 1, 1_000_000)
	k.between("reflector.control.max_connections_per_source", c.MaxConnectionsPerSource, 0, 1_000_000)
	k.between("reflector.control.max_sessions_per_connection", c.MaxSessionsPerConnection, 1, 1_000_000)
	k.between("reflector.control.max_sessions", c.MaxSessions, 1, 1_000_000)
	k.between("reflector.control.max_sessions_per_source", c.MaxSessionsPerSource, 0, 1_000_000)
	k.between("reflector.control.rate_limit_pps", c.RateLimitPPS, 0, maxRateLimit)
	// Not tied to servwait: a configuration that lowered it below the default
	// of setup_timeout stays valid, and the shorter of the two applies.
	if d := c.SetupTimeout; d < minSetupTimeout || d > maxSetupTimeout {
		k.errorf("reflector.control.setup_timeout", "%v is out of range %v-%v", d, minSetupTimeout, maxSetupTimeout)
	}
	k.positive("reflector.control.servwait", c.ServWait)
	k.positive("reflector.control.refwait", c.RefWait)
	k.positive("reflector.control.partial_message_timeout", c.PartialMessageTimeout)
	k.portRange("reflector.control.test_port_range", c.TestPortRange)
	k.oneOf("reflector.control.verify_sender", c.VerifySender, "address", "address_port", "none")
	k.oneOf("reflector.control.sender_address", c.SenderAddress, "any", "peer")
	if c.SenderAddress == "peer" && c.VerifySender == "none" {
		k.warnf("reflector.control.sender_address", "peer gives no protection with verify_sender: none, which pins a session to the first source of test packets")
	}
	// The control server takes 0 for its default, 9000: 0 cannot mean "no
	// padding" there, so it is refused rather than silently replaced.
	k.between("reflector.control.max_padding", c.MaxPadding, 1, maxUDPPayload)
	// RFC 4656 §3.1: Count is at least 1024; clients refuse more than 32768
	// by default.
	// It must be a power of 2, which the control server checks at startup.
	k.between("reflector.control.pbkdf2_count", c.PBKDF2Count, 1024, 32768)
	k.controlModes(c)
	if n := c.PBKDF2Count; n >= 1024 && n <= 32768 && n&(n-1) != 0 {
		k.errorf("reflector.control.pbkdf2_count", "%d is not a power of 2", n)
	}

	k.list("reflector.control.extensions", c.Extensions, offeredExtensions)

	l := r.Light
	k.lightSTAMP(&l)
	k.lightListeners("reflector.light.listeners", l.Listeners)
	k.prefixes("reflector.light.acl", l.ACL)
	k.oneOf("reflector.light.sequence", l.Sequence, "per_flow", "copy_sender")
	k.positive("reflector.light.flow_timeout", l.FlowTimeout)
	k.between("reflector.light.max_flows", l.MaxFlows, 1, 100_000_000)
	k.between("reflector.light.max_flows_per_source", l.MaxFlowsPerSource, 0, 100_000_000)
	k.between("reflector.light.rate_limit_pps", l.RateLimitPPS, 0, maxRateLimit)
	k.oneOf("reflector.light.dscp_policy", l.DSCPPolicy, "copy", "fixed")
	k.oneOf("reflector.light.timestamp_format", l.TimestampFormat, "match_sender", "ntp", "ptpv2")

	k.between("reflector.ttl", r.TTL, 1, 255)
	k.between("reflector.max_packet_size", r.MaxPacketSize, 14, maxUDPPayload)
	k.readBuffer("reflector.read_buffer", r.ReadBuffer)
	k.between("reflector.ipv6_source_prefix", r.IPv6SourcePrefix, 32, 128)
	if len(c.Listen) == 0 && len(l.Listeners) == 0 {
		k.warnf("reflector", "is enabled but lists no address in control.listen or light.listeners: nothing is reflected")
	}
}

// store checks the result store.
func (k *checker) store(s *Store) {
	k.oneOf("store.backend", s.Backend, StoreBackends...)
	if s.Backend != "sqlite" {
		return
	}
	q := s.SQLite
	if !filepath.IsAbs(q.Path) {
		k.errorf("store.sqlite.path", "%q is not an absolute path", q.Path)
	}
	k.nonNegative("store.sqlite.retention", q.Retention)
	if q.MaxSize < 0 {
		k.errorf("store.sqlite.max_size", "must not be negative")
	}
	k.oneOf("store.sqlite.on_corrupt", q.OnCorrupt, "reset", "fail")
}

// otlp checks the OTLP exporter.
func (k *checker) otlp(o *OTLP) {
	const path = "export.otlp"
	k.oneOf(path+".protocol", o.Protocol, "grpc", "http")
	if o.Endpoint == "" {
		k.errorf(path+".endpoint", "is required when export.otlp.enabled is true")
	} else if host, port, err := net.SplitHostPort(o.Endpoint); err != nil || !validTarget(host) {
		k.errorf(path+".endpoint", "%q is not host:port", o.Endpoint)
	} else if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 {
		k.errorf(path+".endpoint", "port %q is not 1-65535", port)
	}
	if !strings.HasPrefix(o.URLPath, "/") {
		k.errorf(path+".url_path", "%q does not begin with /", o.URLPath)
	}
	k.oneOf(path+".compression", o.Compression, "gzip", "none")
	k.oneOf(path+".temporality", o.Temporality, "cumulative", "delta")
	k.otlpTLS(path+".tls", &o.TLS)

	for _, name := range slices.Sorted(maps.Keys(o.Headers)) {
		p := entryPath(path+".headers", name)
		if err := checkOTLPHeader(name, o.Headers[name]); err != nil {
			k.errorf(p, "%v", err)
		}
		if l := strings.ToLower(name); l == "authorization" || strings.Contains(l, "token") || strings.Contains(l, "key") {
			k.warnf(p, "looks like a secret; export.otlp.headers_file keeps it out of the configuration file")
		}
	}
	if o.HeadersFile != "" {
		if !filepath.IsAbs(o.HeadersFile) {
			k.errorf(path+".headers_file", "%q is not an absolute path", o.HeadersFile)
		}
		if o.TLS.Insecure {
			k.warnf(path+".headers_file", "is sent in plaintext with export.otlp.tls.insecure")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(o.ResourceAttributes)) {
		v, p := o.ResourceAttributes[name], entryPath(path+".resource_attributes", name)
		if name == "" || !utf8.ValidString(name) || !utf8.ValidString(v) || len(v) > maxLabelValue {
			k.errorf(p, "name and value must be valid UTF-8, the value at most %d octets", maxLabelValue)
		}
		k.text(p, name)
		k.text(p, v)
	}
	k.positive(path+".timeout", o.Timeout)
	k.atMost(path+".timeout", o.Timeout, maxOTLPWait)
	k.positive(path+".flush_interval", o.FlushInterval)
	k.atMost(path+".flush_interval", o.FlushInterval, maxOTLPWait)
	k.between(path+".queue_size", o.QueueSize, 1, maxOTLPQueue)
	k.between(path+".batch_size", o.BatchSize, 1, maxOTLPBatch)
}

func (k *checker) otlpTLS(path string, t *OTLPTLS) {
	files := []struct{ key, value string }{{"ca", t.CA}, {"cert", t.Cert}, {"key", t.Key}}
	for _, f := range files {
		if f.value != "" && !filepath.IsAbs(f.value) {
			k.errorf(path+"."+f.key, "%q is not an absolute path", f.value)
		}
	}
	if t.Insecure && (t.CA != "" || t.Cert != "" || t.Key != "" || t.ServerName != "") {
		k.errorf(path+".insecure", "sends in plaintext and excludes the other tls settings")
	}
	if (t.Cert == "") != (t.Key == "") {
		k.errorf(path, "cert and key go together")
	}
}

// controlModes checks the security modes the control server offers: the
// modes other than unauthenticated need the keys file.
func (k *checker) controlModes(c ControlServer) {
	seen := map[string]bool{}
	for i, m := range c.Modes {
		p := fmt.Sprintf("reflector.control.modes[%d]", i)
		k.oneOf(p, m, securityModes...)
		if seen[m] {
			k.errorf(p, "%q is listed twice", m)
		}
		seen[m] = true
		if m != "unauthenticated" && slices.Contains(securityModes, m) && c.KeysFile == "" {
			k.errorf(p, "%s needs reflector.control.keys_file", m)
		}
	}
	if c.KeysFile != "" && len(c.Modes) > 0 && !slices.ContainsFunc(c.Modes, func(m string) bool { return m != "unauthenticated" }) {
		k.warnf("reflector.control.keys_file", "is unused: reflector.control.modes offers unauthenticated only")
	}
}

// checkSecretFiles refuses the private keys and shared secrets that cannot be
// used (keystore.CheckSecretFile), and warns of those of another owner.
// Whatever reads such a file checks what it reads again.
//
//declscope:shared // Load checks the files of the configuration it read
func (c *Config) checkSecretFiles() error {
	var k checker
	files := []struct{ key, path string }{
		{"daemon.api.tcp.key", c.Daemon.API.TCP.Key},
		{"sender.keys_file", c.Sender.KeysFile},
		{"reflector.control.keys_file", c.Reflector.Control.KeysFile},
		{"reflector.light.stamp_keys_file", c.Reflector.Light.STAMPKeysFile},
	}
	if o := c.Export.OTLP; o.Enabled {
		files = append(files, []struct{ key, path string }{
			{"export.otlp.tls.key", o.TLS.Key},
			{"export.otlp.headers_file", o.HeadersFile},
		}...)
	}
	for _, f := range files {
		if f.path == "" {
			continue
		}
		switch warning, err := keystore.CheckSecretFile(f.path); {
		case err != nil:
			k.errorf(f.key, "%v", err)
		case warning != "":
			k.warnf(f.key, "%s", warning)
		}
	}
	c.warnings = append(c.warnings, k.warnings...)
	return k.err()
}
