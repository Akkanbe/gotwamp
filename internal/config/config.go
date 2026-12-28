// Package config reads, defaults and validates the gotwampd configuration
// file (SPEC §9.2, appendix A).
//
// Parse starts from Default, overlays the YAML document and then gives every
// monitoring session a copy of sender.defaults overlaid with the session's own
// keys. Unknown keys are errors. Validation reports every problem it finds,
// each with the path of the offending key.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// DefaultPath is where gotwampd looks for its configuration file.
const DefaultPath = "/etc/gotwamp/gotwampd.yaml"

// Config is the whole configuration file.
type Config struct {
	// Version is the schema version; only 1 exists.
	Version   int       `yaml:"version"`
	Daemon    Daemon    `yaml:"daemon"`
	Sender    Sender    `yaml:"sender"`
	Reflector Reflector `yaml:"reflector"`
	Export    Export    `yaml:"export"`
	Store     Store     `yaml:"store"`

	// warnings are problems that do not stop the daemon.
	//
	//declscope:shared // Validate (validate.go) records them
	warnings []Problem
	// fromProfile lists, for each of Sender.Sessions that Parse read, the
	// keys that a peer profile set.
	//
	//declscope:shared // resolve.go tells where the values come from
	fromProfile [][]string
}

// Daemon holds the process-wide settings.
type Daemon struct {
	API          API     `yaml:"api"`
	Metrics      Metrics `yaml:"metrics"`
	Log          Log     `yaml:"log"`
	Timestamping string  `yaml:"timestamping"` // auto | hardware | kernel | userspace
	// HardwareInterface names the network interface whose card timestamps
	// the sockets bound to the wildcard address with timestamping
	// hardware. Empty leaves those sockets on kernel timestamps, except a
	// Light sender's, which takes the interface of the route to its target.
	HardwareInterface string   `yaml:"hardware_interface"`
	Clock             Clock    `yaml:"clock"`
	Realtime          Realtime `yaml:"realtime"`
	Limits            Limits   `yaml:"limits"`
	// Delegation bounds the tests of clients that may measure and do nothing
	// else.
	Delegation Delegation `yaml:"delegation"`
}

// DefaultSocketGroup is the default daemon.api.socket_group, the group the
// packages create. A daemon started where it is missing, or not one of its
// groups, keeps the process's group.
const DefaultSocketGroup = "gotwamp"

// API configures the gRPC Unix domain socket.
type API struct {
	Socket      string `yaml:"socket"`
	SocketMode  string `yaml:"socket_mode"`  // octal, such as "0660"
	SocketGroup string `yaml:"socket_group"` // empty keeps the process's group
	// TCP also serves the API over TCP with mutual TLS, for remote
	// management (ADR 0010). The Unix domain socket stays.
	TCP APITCP `yaml:"tcp"`
}

// APITCP configures the API over TCP. It is off while Listen is empty, and
// never served without mutual TLS.
type APITCP struct {
	// Listen is the IP address and port to listen on.
	Listen string `yaml:"listen"`
	// CA is the PEM bundle of the CAs that sign client certificates.
	CA string `yaml:"ca"`
	// Cert and Key are the PEM certificate chain and private key of
	// gotwampd. Key must be readable by its owner only.
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
	// AllowedNames are the client identities allowed in: the Common Name
	// or a DNS, IP, URI or email Subject Alternative Name of the client
	// certificate. They may call every RPC. Empty, with DelegatedNames and
	// ReadOnlyNames empty too, allows every certificate CA signed.
	AllowedNames []string `yaml:"allowed_names"`
	// DelegatedNames are client identities, matched as AllowedNames are,
	// that may read and run ad hoc tests within daemon.delegation. They win
	// over AllowedNames for a certificate that carries names of both.
	DelegatedNames []string `yaml:"delegated_names"`
	// ReadOnlyNames are client identities, matched as AllowedNames are,
	// that may only call the RPCs that change nothing. They win over the
	// other lists for a certificate that carries names of several.
	ReadOnlyNames []string `yaml:"read_only_names"`
}

// Metrics configures the Prometheus endpoint.
type Metrics struct {
	Listen     string          `yaml:"listen"` // empty disables it
	RTTBuckets []time.Duration `yaml:"rtt_buckets"`
}

// Log configures log/slog output.
type Log struct {
	Level  string `yaml:"level"`  // debug | info | warn | error
	Format string `yaml:"format"` // json | text
}

// Clock overrides the clock state read from the kernel.
type Clock struct {
	Sync           string        `yaml:"sync"`      // auto | synced | unsynced
	MaxError       time.Duration `yaml:"max_error"` // 0 uses adjtimex's maxerror
	UserspaceError time.Duration `yaml:"userspace_error"`
	// KernelError is the method error of kernel timestamps (SPEC §8.4).
	KernelError time.Duration `yaml:"kernel_error"`
	// HardwareError is the method error of a network card's timestamps.
	HardwareError time.Duration `yaml:"hardware_error"`
	// TAIOffset is TAI − UTC for PTPv2 timestamps (SPEC §8.7): auto takes
	// the kernel's, a duration of whole seconds overrides it.
	TAIOffset string `yaml:"tai_offset"`
}

// Realtime holds scheduling knobs of the hot paths.
type Realtime struct {
	LockOSThread bool `yaml:"lock_os_thread"`
}

// Limits bound the memory of the result store and the work the API can ask
// for.
type Limits struct {
	MaxSamplesPerRun int `yaml:"max_samples_per_run"`
	ResultHistory    int `yaml:"result_history"`
	// MaxConcurrentTests caps the ad-hoc tests (RunTest) running at once.
	MaxConcurrentTests int `yaml:"max_concurrent_tests"`
	// MaxWatchers caps the WatchResults subscriptions open at once.
	MaxWatchers int `yaml:"max_watchers"`
	// MaxSessions caps the monitoring sessions, those of Sender.Sessions and
	// those created through the API together.
	MaxSessions int `yaml:"max_sessions"`
}

// Delegation bounds the ad hoc tests of delegated clients: those of
// APITCP.DelegatedNames, and those with more access that ask for no more
// (SPEC §9.5).
type Delegation struct {
	// Destinations are the addresses that may be measured, as CIDR prefixes
	// or single addresses. Without any, nothing is delegated.
	Destinations []string `yaml:"destinations"`
	// ControlPorts and LightPorts are the ports of them that Full tests may
	// connect to, and that Light and STAMP tests may send to: ports, or
	// ranges first-last (ParsePortRanges). An empty list delegates no such
	// test.
	ControlPorts []string `yaml:"control_ports"`
	LightPorts   []string `yaml:"light_ports"`
	// SenderPorts are the ports of this host that tests may send from.
	SenderPorts []string `yaml:"sender_ports"`
	// MaxRatePPS, MaxPackets, MaxDuration and MaxPadding bound one run.
	MaxRatePPS  int           `yaml:"max_rate_pps"`
	MaxPackets  int           `yaml:"max_packets"`
	MaxDuration time.Duration `yaml:"max_duration"`
	MaxPadding  int           `yaml:"max_padding"`
	// MaxConcurrent caps the runs of all clients going on at once, and
	// MaxConcurrentPerClient those of one. 0 leaves a client the total.
	MaxConcurrent          int `yaml:"max_concurrent"`
	MaxConcurrentPerClient int `yaml:"max_concurrent_per_client"`
	// BudgetPackets is the most packets that the runs of all clients
	// together may send within any BudgetPeriod, and BudgetPacketsPerClient
	// that of the runs of one. 0 leaves a client the total.
	BudgetPackets          int           `yaml:"budget_packets"`
	BudgetPacketsPerClient int           `yaml:"budget_packets_per_client"`
	BudgetPeriod           time.Duration `yaml:"budget_period"`
}

// Sender configures the sender role.
type Sender struct {
	Enabled bool `yaml:"enabled"`
	// KeysFile holds the shared secrets of the authenticated, encrypted
	// and mixed modes by KeyID, in the format of perfSONAR's pfs files.
	KeysFile string     `yaml:"keys_file"`
	Defaults TestParams `yaml:"defaults"`
	// ReadBuffer is the receive buffer (SO_RCVBUF) the test sockets of the
	// sender ask for; 0 is the built-in 1 MiB. The kernel grants at most
	// net.core.rmem_max.
	ReadBuffer Size `yaml:"read_buffer"`
	// Sessions inherit every key they leave out from Defaults.
	Sessions []Session `yaml:"sessions"`
}

// TestParams are the per-session test parameters; sender.defaults supplies
// the values a session leaves out.
type TestParams struct {
	// Profile names the peer profile whose defaults a test takes and whose
	// constraints it must meet (internal/profile, SPEC §11.4); empty: none.
	Profile                string        `yaml:"profile"`
	Mode                   string        `yaml:"mode"` // full | light
	ControlPort            int           `yaml:"control_port"`
	ReceiverPort           int           `yaml:"receiver_port"`
	SenderPort             int           `yaml:"sender_port"`
	SenderPortRange        string        `yaml:"sender_port_range"` // "first-last"
	Interface              string        `yaml:"interface"`         // the sockets are bound to it; empty: to none
	Count                  int           `yaml:"count"`
	Interval               time.Duration `yaml:"interval"`
	IntervalDistribution   string        `yaml:"interval_distribution"` // fixed | exponential, with mean Interval
	Timeout                time.Duration `yaml:"timeout"`
	Padding                int           `yaml:"padding"`      // paddingUnset in sender.defaults that set none
	PaddingFill            string        `yaml:"padding_fill"` // auto | random | zero
	DSCP                   DSCP          `yaml:"dscp"`
	TTL                    int           `yaml:"ttl"`
	DontFragment           bool          `yaml:"dont_fragment"` // the test packets leave with DF and are never fragmented (SPEC §6.1.2)
	ControlTimeout         time.Duration `yaml:"control_timeout"`
	MaxPBKDF2Count         int           `yaml:"max_pbkdf2_count"` // the largest Count of a Server Greeting to accept (RFC 5357 §6)
	ControlDSCP            DSCP          `yaml:"control_dscp"`
	EndDelay               time.Duration `yaml:"end_delay"`
	ZeroAddresses          bool          `yaml:"zero_addresses"`
	StartTime              string        `yaml:"start_time"` // zero | now
	AcceptAlternatePort    bool          `yaml:"accept_alternate_port"`
	TolerateZeroMultiplier bool          `yaml:"tolerate_zero_multiplier"`
	TxTimestampWait        time.Duration `yaml:"tx_timestamp_wait"`
	// ReflectorSequence says how the reflector numbers its replies: with
	// its own counter (stateful), or by copying the Sender Sequence Number
	// (copy_sender, RFC 5357 Appendix I), which leaves the loss split and
	// the reverse reordering undefined (SPEC §7.2).
	ReflectorSequence string `yaml:"reflector_sequence"` // stateful | copy_sender
	// DSCPECNMonitoring reads the DSCP and ECN the reflector received from
	// the RFC 7750 field of its replies. A Light reflector must be
	// configured to write it; a Full test uses it where the server offers
	// it.
	DSCPECNMonitoring bool `yaml:"dscp_ecn_monitoring"`
	// Security is the TWAMP-Control mode to ask for; the modes other than
	// unauthenticated need KeyID and sender.keys_file. TWAMP Light is
	// unauthenticated only: Resolve gives a Light session that inherits
	// another mode from sender.defaults unauthenticated, and no KeyID.
	Security string `yaml:"security"` // unauthenticated | authenticated | encrypted | mixed
	// KeyID names the shared secret in sender.keys_file (RFC 4656: up to 80
	// octets of UTF-8), for Security and for the integrity protection of STAMP.
	KeyID string `yaml:"key_id"`
	// Extensions are the TWAMP extensions a Full test uses where the server
	// offers them: individual_session_control (RFC 5938), reflect_octets
	// and symmetrical_size (RFC 6038).
	Extensions []string `yaml:"extensions"`
	// RequireExtensions are the TWAMP extensions a Full test fails without:
	// those of Extensions, dscp_ecn_monitoring (RFC 7750) and
	// ptpv2_timestamp (RFC 8186). Resolve asks for them too.
	RequireExtensions []string `yaml:"require_extensions"`
	// OctetsToReflect and PaddingToReflect are the Reflect Octets fields of
	// a Full test's request (RFC 6038 §4.2): two octets the server echoes
	// in Accept-Session, and the length of padding the reflector returns
	// unchanged. Either non-zero asks for reflect_octets.
	OctetsToReflect  int `yaml:"octets_to_reflect"`
	PaddingToReflect int `yaml:"padding_to_reflect"`
	// STAMP sends STAMP Session-Sender packets (RFC 8762) in a Light test,
	// with the Session-Sender Identifier SSID (RFC 8972; 0 sends none).
	STAMP bool `yaml:"stamp"`
	SSID  int  `yaml:"ssid"`
	// STAMPTLVs are the TLVs that ask the reflector for something (RFC 8972
	// §4): location, timestamp_information, class_of_service,
	// direct_measurement, follow_up_telemetry. STAMPReplyDSCP is the DSCP
	// that class_of_service asks the replies to have; empty is that of the
	// test packets (ReplyDSCP).
	STAMPTLVs      []string `yaml:"stamp_tlvs"`
	STAMPReplyDSCP string   `yaml:"stamp_reply_dscp"`
	// STAMPAuthenticated is the authenticated mode of STAMP (RFC 8762
	// §4.2.2), and STAMPHMACTLV the HMAC TLV of RFC 8972 §4.8, both with the
	// key KeyID. Neither is the Security of TWAMP.
	STAMPAuthenticated bool `yaml:"stamp_authenticated"`
	STAMPHMACTLV       bool `yaml:"stamp_hmac_tlv"`
	// STAMPZeroSSID is what a reply without the SSID of the test leads to
	// (RFC 8972 §3): it is counted, or ends the run.
	STAMPZeroSSID string `yaml:"stamp_zero_ssid"` // continue | stop
	// TimestampFormat is the format of the timestamps of the test packets
	// (RFC 8186). ptpv2 in a Full test asks the server for it, and falls
	// back to ntp both ways where it is not offered.
	TimestampFormat string `yaml:"timestamp_format"` // ntp | ptpv2
	// Thresholds are the conditions that the results must not meet, such as
	// loss>1%,rtt.p95>20ms (SPEC §7.7); empty: none. An ad hoc test does not
	// take those of sender.defaults.
	Thresholds string `yaml:"thresholds"`
	// MinSamples is the fewest samples a metric is usable with, and
	// AccuracyBudget the largest clock error the one-way delays are usable
	// with (0: any that is known).
	MinSamples     int           `yaml:"min_samples"`
	AccuracyBudget time.Duration `yaml:"accuracy_budget"`

	// lightLoses has the inherited or requested values that the mode of a
	// Light profile would silently make void, each as its key and its text.
	// No valid test has any.
	//
	//declscope:shared // Resolve finds them, and profile.go refuses them
	lightLoses [][2]string
}

// Session is a monitoring session (sender.sessions[]).
type Session struct {
	Name   string `yaml:"name"`
	Target string `yaml:"target"`
	IPV    string `yaml:"ipv"` // auto | 4 | 6
	Source string `yaml:"source"`
	// ControlGroup names the sessions that share one TWAMP-Control
	// connection (SPEC §5.6.1). It is no TestParams: neither
	// sender.defaults nor an ad hoc test has it.
	ControlGroup string            `yaml:"control_group"`
	Schedule     Schedule          `yaml:"schedule"`
	Labels       map[string]string `yaml:"labels"`
	TestParams   `yaml:",inline"`
}

// ResolveGroup makes a Full session with a control group ask for Individual
// Session Control, which sharing needs. It follows Resolve.
func (s *Session) ResolveGroup() {
	if s.ControlGroup != "" && s.Mode == "full" && !slices.Contains(s.Extensions, "individual_session_control") {
		// Extensions may share its array with the defaults.
		s.Extensions = append(slices.Clone(s.Extensions), "individual_session_control")
	}
}

// Schedule says when a monitoring session runs.
type Schedule struct {
	Type      string        `yaml:"type"` // periodic | continuous
	Frequency time.Duration `yaml:"frequency"`
	Jitter    time.Duration `yaml:"jitter"`
	Window    time.Duration `yaml:"window"`
}

// Reflector configures the reflector role.
type Reflector struct {
	Enabled       bool           `yaml:"enabled"`
	Control       ControlServer  `yaml:"control"`
	Light         LightReflector `yaml:"light"`
	TTL           int            `yaml:"ttl"`
	MaxPacketSize int            `yaml:"max_packet_size"`
	// DontFragment sends the replies of Full and Light with DF and never
	// fragments them; one above the MTU is dropped (SPEC §6.1.2).
	DontFragment bool `yaml:"dont_fragment"`
	// ReadBuffer is the receive buffer (SO_RCVBUF) the Light listeners and
	// the test sockets of Full sessions ask for; 0 is the built-in 1 MiB.
	// The kernel grants at most net.core.rmem_max.
	ReadBuffer Size `yaml:"read_buffer"`
	// IPv6SourcePrefix is the length of the prefix that the limits per source
	// of Full and Light count an IPv6 address by; 128 counts each address.
	IPv6SourcePrefix int `yaml:"ipv6_source_prefix"`
}

// ControlServer configures the TWAMP-Control server (Full mode).
type ControlServer struct {
	Listen                   []string      `yaml:"listen"`
	Interface                string        `yaml:"interface"` // Listen and the Full test sockets are bound to it; empty: to none
	ACL                      []string      `yaml:"acl"`
	MaxConnections           int           `yaml:"max_connections"`
	MaxConnectionsPerSource  int           `yaml:"max_connections_per_source"` // 0 = no limit
	MaxSessionsPerConnection int           `yaml:"max_sessions_per_connection"`
	MaxSessions              int           `yaml:"max_sessions"`
	MaxSessionsPerSource     int           `yaml:"max_sessions_per_source"` // 0 = no limit
	RateLimitPPS             int           `yaml:"rate_limit_pps"`          // test packets of each session; 0 = unlimited
	SetupTimeout             time.Duration `yaml:"setup_timeout"`
	ServWait                 time.Duration `yaml:"servwait"`
	RefWait                  time.Duration `yaml:"refwait"`
	PartialMessageTimeout    time.Duration `yaml:"partial_message_timeout"`
	TestPortRange            string        `yaml:"test_port_range"`
	HonorRequestedPort       bool          `yaml:"honor_requested_port"`
	VerifySender             string        `yaml:"verify_sender"`  // address | address_port | none
	SenderAddress            string        `yaml:"sender_address"` // any | peer
	MaxPadding               int           `yaml:"max_padding"`
	PBKDF2Count              int           `yaml:"pbkdf2_count"`
	// KeysFile holds the shared secrets clients authenticate with, by
	// KeyID, in the format of perfSONAR's pfs files.
	KeysFile string `yaml:"keys_file"`
	// Modes are the security modes offered: unauthenticated, authenticated,
	// encrypted and mixed. Empty offers unauthenticated alone, or all four
	// when KeysFile is set (see OfferedModes).
	Modes []string `yaml:"modes"`
	// Extensions are the TWAMP extensions offered: individual_session_control
	// (RFC 5938), reflect_octets and symmetrical_size (RFC 6038),
	// dscp_ecn_monitoring (RFC 7750) and ptpv2_timestamp (RFC 8186). The
	// client picks among them, so offering costs nothing; all five by
	// default.
	Extensions []string `yaml:"extensions"`
	// EnforceStartTime drops the test packets that arrive before the Start
	// Time of their Request-TW-Session, by the reflector's clock (CMP-26).
	EnforceStartTime bool `yaml:"enforce_start_time"`
}

// LightReflector configures the TWAMP Light reflector.
type LightReflector struct {
	Listeners         []LightListener `yaml:"listeners"`
	ACL               []string        `yaml:"acl"`
	Sequence          string          `yaml:"sequence"` // per_flow | copy_sender
	FlowTimeout       time.Duration   `yaml:"flow_timeout"`
	MaxFlows          int             `yaml:"max_flows"`
	MaxFlowsPerSource int             `yaml:"max_flows_per_source"` // 0 = no limit
	RateLimitPPS      int             `yaml:"rate_limit_pps"`
	DSCPPolicy        string          `yaml:"dscp_policy"` // copy | fixed
	DSCPFixed         DSCP            `yaml:"dscp_fixed"`
	// DSCPECNMonitoring answers in the RFC 7750 layout, reporting the DSCP
	// and ECN each test packet arrived with; Senders must expect it.
	DSCPECNMonitoring bool `yaml:"dscp_ecn_monitoring"`
	// STAMP answers in the STAMP layout (RFC 8762, and the SSID and TLVs of
	// RFC 8972); TWAMP Light senders are answered as before, their padding
	// untouched.
	STAMP bool `yaml:"stamp"`
	// STAMPLocation answers the Location TLV with the addresses and ports of
	// the packet; false answers with zeros (RFC 8972 §4.2.2).
	STAMPLocation bool `yaml:"stamp_location"`
	// STAMPKeysFile holds the keys of STAMP sessions (RFC 8762 §4.4, RFC 8972
	// §4.8) in the format of the other keys files: the identity is an SSID, or
	// default for the sessions without a key of their own.
	STAMPKeysFile string `yaml:"stamp_keys_file"`
	// STAMPAuthenticated is the authenticated mode of STAMP: packets that the
	// keys of STAMPKeysFile do not verify are dropped, those of TWAMP Light
	// among them.
	STAMPAuthenticated bool `yaml:"stamp_authenticated"`
	// TimestampFormat is the format of the timestamps in the replies:
	// match_sender answers each packet in the format of its own timestamp
	// (CMP-24).
	TimestampFormat string `yaml:"timestamp_format"` // match_sender | ntp | ptpv2
}

// LightListener is one UDP address the Light reflector listens on.
type LightListener struct {
	Listen string `yaml:"listen"`
	// Interface is the network interface or VRF the listener is bound to;
	// empty binds to none.
	Interface string `yaml:"interface"`
}

// Store configures the result store: in memory, or kept in a SQLite
// database across restarts.
type Store struct {
	Backend string      `yaml:"backend"` // memory | sqlite
	SQLite  SQLiteStore `yaml:"sqlite"`
}

// SQLiteStore configures the SQLite result store.
type SQLiteStore struct {
	// Path is the database file.
	Path string `yaml:"path"`
	// Retention is how long results are kept; zero keeps them for ever.
	Retention time.Duration `yaml:"retention"`
	// MaxSize is the size of the database above which gotwampd warns; zero
	// never warns.
	MaxSize Size `yaml:"max_size"`
	// OnCorrupt is what a corrupt database leads to: reset moves it aside
	// and starts an empty one, fail stops gotwampd.
	OnCorrupt string `yaml:"on_corrupt"` // reset | fail
}

// Export configures the result outputs.
type Export struct {
	JSONL JSONL `yaml:"jsonl"`
	OTLP  OTLP  `yaml:"otlp"`
}

// JSONL configures the JSON Lines writer.
type JSONL struct {
	Enabled bool     `yaml:"enabled"`
	Path    string   `yaml:"path"`
	Records []string `yaml:"records"`
	Rotate  Rotate   `yaml:"rotate"`
}

// Rotate configures the rotation of the JSON Lines file.
type Rotate struct {
	// MaxSize is the size at which a new file begins; 0 is the default.
	MaxSize Size `yaml:"max_size"`
	// MaxFiles is how many rotated files are kept; 0 keeps none.
	MaxFiles int `yaml:"max_files"`
	// Daily also starts a new file at the first record of each day.
	Daily bool `yaml:"daily"`
}

// OTLP configures the export of the results as OTLP metrics to an
// OpenTelemetry Collector or another OTLP receiver (ADR 0018).
type OTLP struct {
	Enabled  bool   `yaml:"enabled"`
	Protocol string `yaml:"protocol"` // grpc | http
	// Endpoint is the host:port of the receiver.
	Endpoint string `yaml:"endpoint"`
	// URLPath is the path of the metrics service with protocol http.
	URLPath     string  `yaml:"url_path"`
	Compression string  `yaml:"compression"` // gzip | none
	TLS         OTLPTLS `yaml:"tls"`
	// Headers go with every request. They are not meant for secrets, which
	// belong in HeadersFile.
	Headers map[string]string `yaml:"headers"`
	// HeadersFile holds more headers, one "name: value" per line. It must be
	// readable by its owner only.
	HeadersFile string `yaml:"headers_file"`
	// ResourceAttributes are added to the resource attributes that identify
	// gotwampd, or replace them.
	ResourceAttributes map[string]string `yaml:"resource_attributes"`
	// Temporality is that of the counters.
	Temporality string `yaml:"temporality"` // cumulative | delta
	// Timeout bounds each attempt to send a request.
	Timeout time.Duration `yaml:"timeout"`
	// QueueSize is how many results may wait; more are dropped.
	QueueSize int `yaml:"queue_size"`
	// BatchSize is how many results go into one request, FlushInterval how
	// long a result waits for others to fill it.
	BatchSize     int           `yaml:"batch_size"`
	FlushInterval time.Duration `yaml:"flush_interval"`
}

// OTLPTLS secures the connection to the OTLP receiver.
type OTLPTLS struct {
	// Insecure sends in plaintext.
	Insecure bool `yaml:"insecure"`
	// CA is the PEM bundle that signs the receiver's certificate; empty
	// uses the CAs of the system.
	CA string `yaml:"ca"`
	// Cert and Key are the client certificate and private key for mutual
	// TLS. Key must be readable by its owner only.
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
	// ServerName overrides the host name verified in the certificate.
	ServerName string `yaml:"server_name"`
}

// Default returns the configuration used when no file exists: the reflector
// role alone, with every value at its default (SPEC appendix A).
func Default() *Config {
	return &Config{
		Version: 1,
		Daemon: Daemon{
			API: API{Socket: "/run/gotwamp/gotwampd.sock", SocketMode: "0660", SocketGroup: DefaultSocketGroup},
			Metrics: Metrics{
				Listen: "127.0.0.1:9862",
				RTTBuckets: []time.Duration{
					50 * time.Microsecond, 100 * time.Microsecond, 200 * time.Microsecond, 500 * time.Microsecond,
					time.Millisecond, 2 * time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond,
					20 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond,
					500 * time.Millisecond, time.Second,
				},
			},
			Log:          Log{Level: "info", Format: "json"},
			Timestamping: "auto",
			Clock: Clock{
				Sync: "auto", UserspaceError: 50 * time.Microsecond, KernelError: 5 * time.Microsecond,
				HardwareError: time.Microsecond, TAIOffset: "auto",
			},
			Limits: Limits{MaxSamplesPerRun: 100_000, ResultHistory: 1440, MaxConcurrentTests: 16, MaxWatchers: 32, MaxSessions: 10_000},
			Delegation: Delegation{
				ControlPorts: []string{"862"}, LightPorts: []string{"862"}, SenderPorts: []string{"1024-65535"},
				MaxRatePPS: 50, MaxPackets: 1000, MaxDuration: time.Minute, MaxPadding: 1400, MaxConcurrent: 2,
				BudgetPackets: 10_000, BudgetPeriod: time.Hour,
			},
		},
		Sender: Sender{
			Defaults: TestParams{
				Mode:                   "full",
				ControlPort:            862,
				SenderPortRange:        "49152-57343",
				Count:                  100,
				Interval:               100 * time.Millisecond,
				IntervalDistribution:   "fixed",
				Timeout:                2 * time.Second,
				Padding:                paddingUnset,
				PaddingFill:            "auto",
				TTL:                    255,
				ControlTimeout:         15 * time.Second,
				MaxPBKDF2Count:         32768,
				StartTime:              "zero",
				AcceptAlternatePort:    true,
				TolerateZeroMultiplier: true,
				TxTimestampWait:        time.Millisecond,
				ReflectorSequence:      "stateful",
				Security:               "unauthenticated",
				STAMPZeroSSID:          "continue",
				TimestampFormat:        "ntp",
				MinSamples:             1,
			},
		},
		Reflector: Reflector{
			Enabled: true,
			Control: ControlServer{
				Listen:                   []string{"0.0.0.0:862", "[::]:862"},
				MaxConnections:           64,
				MaxSessionsPerConnection: 16,
				MaxSessions:              1024,
				SetupTimeout:             30 * time.Second,
				ServWait:                 900 * time.Second,
				RefWait:                  900 * time.Second,
				PartialMessageTimeout:    60 * time.Second,
				TestPortRange:            "20000-29999",
				HonorRequestedPort:       true,
				VerifySender:             "address",
				SenderAddress:            "any",
				MaxPadding:               9000,
				PBKDF2Count:              2048,
				Extensions:               slices.Clone(offeredExtensions),
			},
			Light: LightReflector{
				Listeners:       []LightListener{{Listen: "0.0.0.0:862"}, {Listen: "[::]:862"}},
				Sequence:        "per_flow",
				FlowTimeout:     900 * time.Second,
				MaxFlows:        65536,
				DSCPPolicy:      "copy",
				STAMPLocation:   true,
				TimestampFormat: "match_sender",
			},
			TTL:              255,
			MaxPacketSize:    9000,
			IPv6SourcePrefix: 64,
		},
		Store: Store{
			Backend: "memory",
			SQLite: SQLiteStore{
				Path: "/var/lib/gotwamp/results.db", Retention: 30 * 24 * time.Hour, OnCorrupt: "reset",
			},
		},
		Export: Export{
			JSONL: JSONL{
				Path:    "/var/lib/gotwamp/results.jsonl",
				Records: []string{"run_summary", "window_summary", "run_error"},
				Rotate:  Rotate{MaxSize: 100 << 20, MaxFiles: 10},
			},
			OTLP: OTLP{
				Protocol: "grpc", URLPath: "/v1/metrics", Compression: "gzip", Temporality: "cumulative",
				Timeout: 10 * time.Second, QueueSize: 2048, BatchSize: 64, FlushInterval: 5 * time.Second,
			},
		},
	}
}

// Load reads and validates the file at path.
//
// A file that every user may write is accepted with a warning: whoever can
// change it controls what the daemon measures and where it listens.
func Load(path string) (*Config, error) {
	path = filepath.Clean(path)
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	c, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o002 != 0 {
		c.warnings = append(c.warnings, Problem{Message: fmt.Sprintf(
			"%s is writable by every user (mode %v); restrict it, for example to 0640", path, fi.Mode().Perm())})
	}
	if err := c.checkSecretFiles(); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return c, nil
}

// Parse decodes, defaults and validates a configuration document. An empty
// document yields Default. A validation failure is an *Error listing every
// problem, and so is an integer written with a fraction (CheckIntegers).
//
// The document is decoded twice: strictly into Default, which reports
// unknown keys with their lines, and then each session again on top of a
// copy of sender.defaults, so that the keys a session leaves out inherit. A
// peer profile comes between the two (WithProfile). Resolve then settles what
// depends on the session's mode.
func Parse(b []byte) (*Config, error) {
	c := Default()
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
		return nil, err // which begins with "yaml: "
	}
	if err := CheckIntegers(b, c); err != nil {
		return nil, err
	}
	more := furtherDocument(dec)
	var raw struct {
		Sender struct {
			Defaults yaml.Node   `yaml:"defaults"`
			Sessions []yaml.Node `yaml:"sessions"`
		} `yaml:"sender"`
	}
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	builtIn := Default().Sender.Defaults
	var unused []Problem
	for i := range raw.Sender.Sessions {
		// The strict decoding dropped an item without a value ("- "), so
		// the two lists would no longer line up.
		if n := &raw.Sender.Sessions[i]; n.IsZero() || n.ShortTag() == "!!null" {
			return nil, fmt.Errorf("yaml: sender.sessions[%d]: empty session", i)
		}
		// The strict decoding has read the name of the profile, if any.
		written := writtenKeys(&raw.Sender.Sessions[i])
		name := c.Sender.Defaults.Profile
		if slices.Contains(written, "profile") {
			name = c.Sender.Sessions[i].Profile
		}
		start := c.Sender.Defaults.WithProfile(name)
		// own has what the session itself says, for Warnings.
		s, own := Session{TestParams: start}, Session{TestParams: builtIn}
		for _, to := range []*Session{&s, &own} {
			if err := raw.Sender.Sessions[i].Decode(to); err != nil {
				return nil, fmt.Errorf("yaml: sender.sessions[%d]: %w", i, err)
			}
		}
		s.Resolve(start)
		s.ResolveGroup()
		c.Sender.Sessions[i] = s
		for _, w := range s.Warnings(&own.TestParams) {
			w.Path = fmt.Sprintf("sender.sessions[%d].%s", i, w.Path)
			unused = append(unused, w)
		}
		c.fromProfile = append(c.fromProfile, slices.DeleteFunc(ProfileKeys(name), func(key string) bool {
			return slices.Contains(written, key)
		}))
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	c.warnings = append(c.warnings, unused...)
	c.warnings = append(c.warnings, profileOverrides(c.Sender.Defaults.Profile, writtenKeys(&raw.Sender.Defaults))...)
	if more {
		c.warnings = append(c.warnings, Problem{Message: `only the first YAML document is read: what follows the "---" after it has no effect`})
	}
	return c, nil
}

// furtherDocument reports whether dec has anything after the document it
// has read. A "---" with nothing behind it does not count.
func furtherDocument(dec *yaml.Decoder) bool {
	var n yaml.Node
	switch err := dec.Decode(&n); {
	case errors.Is(err, io.EOF):
		return false
	case err != nil:
		return true // unreadable, and ignored as well
	default:
		return len(n.Content) != 1 || n.Content[0].ShortTag() != "!!null"
	}
}

// paddingUnset is the padding of sender.defaults when the file sets none:
// the length then depends on the security mode of each test (Resolve). It is
// far outside the valid range, so that no padding someone writes, 0 and
// negative numbers included, reads as unset (ADR 0005).
//
//declscope:shared // Validate (validate.go) accepts it in sender.defaults
const paddingUnset = math.MinInt

// The padding of a test that sets none: the shortest with which the
// reflector's packets are as long as the sender's (SPEC §5.9, ADR 0015).
//
//declscope:shared // resolve.go tells them where no padding is set
const (
	defaultPadding     = 27 // 41 octets both ways
	defaultAuthPadding = 64 // 112 octets both ways, authenticated and encrypted
)

// Resolve completes the parameters of one test, which started as a copy of
// defaults and were overlaid with the values the test sets itself. Every
// test goes through it: the sessions of the file, those of the API, and
// ad-hoc tests.
//
// It gives a test that sets no mode the one of its profile (WithProfile).
//
// It clears the values p inherited that do not apply to its mode: the
// security mode, the key and the Full extensions of a Light test, and STAMP
// of a Full one; and the rest of STAMP in a Light test that turns it off. So
// a Light session may inherit sender.defaults written for
// Full tests, and what it reports is what it runs with: unauthenticated. A
// value the session sets itself stays, and Validate refuses it. It gives a test without a
// padding the default of its security mode. And a Full test asks for the
// extensions it requires.
func (p *TestParams) Resolve(defaults TestParams) {
	if p.Mode == "" {
		p.takeProfileMode()
	}
	if p.Padding == paddingUnset {
		p.Padding = defaultPadding
		// Light ignores the security mode it inherits. The test packets of
		// the mixed mode are unauthenticated ones.
		if p.Mode == "full" && (p.Security == "authenticated" || p.Security == "encrypted") {
			p.Padding = defaultAuthPadding
		}
	}
	switch p.Mode {
	case "light":
		// TWAMP Light is unauthenticated only (RFC 5357 Appendix I): the
		// test must not report a protection it runs without. A mode that
		// a profile would have to lower was noted by takeProfileMode.
		if !p.STAMP {
			// A test that turns STAMP off does without what it inherits of
			// it: a request through the API has no way to name no TLV.
			if slices.Equal(p.STAMPTLVs, defaults.STAMPTLVs) {
				p.STAMPTLVs = nil
			}
			p.clearInheritedSTAMP(&defaults)
		}
		// The integrity protection of STAMP needs the key, not the mode.
		if p.Security == defaults.Security && (p.KeyID == defaults.KeyID || p.STAMPProtected()) {
			p.Security = "unauthenticated"
		}
		// A key that the test inherits and that nothing uses is not its
		// own, whatever it says of the security mode. One it names itself
		// stays, and the validation refuses it.
		if p.KeyID == defaults.KeyID && !p.STAMPProtected() {
			p.KeyID = ""
		}
		if slices.Equal(p.Extensions, defaults.Extensions) {
			p.Extensions = nil
		}
		if slices.Equal(p.RequireExtensions, defaults.RequireExtensions) {
			p.RequireExtensions = nil
		}
		if p.OctetsToReflect == defaults.OctetsToReflect {
			p.OctetsToReflect = 0
		}
		if p.PaddingToReflect == defaults.PaddingToReflect {
			p.PaddingToReflect = 0
		}
		// Other TLVs than the defaults ask for may leave their reply DSCP
		// without the TLV that carries it.
		if p.STAMPReplyDSCP == defaults.STAMPReplyDSCP && !slices.Equal(p.STAMPTLVs, defaults.STAMPTLVs) &&
			!slices.Contains(p.STAMPTLVs, wire.TLVClassOfService.String()) {
			p.STAMPReplyDSCP = ""
		}
	case "full":
		if p.STAMP == defaults.STAMP && p.SSID == defaults.SSID &&
			slices.Equal(p.STAMPTLVs, defaults.STAMPTLVs) && p.STAMPReplyDSCP == defaults.STAMPReplyDSCP {
			p.STAMP, p.SSID, p.STAMPTLVs, p.STAMPReplyDSCP = false, 0, nil, ""
			p.clearInheritedSTAMP(&defaults)
		}
		for _, name := range p.RequireExtensions {
			switch {
			case name == "dscp_ecn_monitoring": // which has a key of its own
				p.DSCPECNMonitoring = true
			case name == "ptpv2_timestamp": // likewise
				p.TimestampFormat = "ptpv2"
			case !slices.Contains(p.Extensions, name):
				// Extensions may share its array with the defaults.
				p.Extensions = append(slices.Clone(p.Extensions), name)
			}
		}
	}
}

// ReplyDSCP returns the DSCP that the Class of Service TLV of a STAMP test
// asks the replies to have, and whether there is one.
func (p *TestParams) ReplyDSCP() (DSCP, bool) {
	if !p.STAMP || !slices.Contains(p.STAMPTLVs, wire.TLVClassOfService.String()) {
		return 0, false
	}
	if p.STAMPReplyDSCP == "" {
		return p.DSCP, true
	}
	d, err := ParseDSCP(p.STAMPReplyDSCP) // Validate reports the error
	return d, err == nil
}

// Warnings returns the problems Validate found that do not stop the daemon.
func (c *Config) Warnings() []Problem { return c.warnings }
