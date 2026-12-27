package fixtures

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// stampCapture says what one file of a run with a STAMP peer holds.
type stampCapture struct {
	octets int // of each datagram
	// seqs are the Sequence Numbers of the replies, one for each exchange.
	seqs []uint32
	ssid uint16 // of the requests
	// light: gotwampd answered without light.stamp, in the format of TWAMP
	// Light, which has no SSID.
	light bool
	ttl   uint8 // Sender TTL, that of the requests
	// ttl and TOS of the datagrams gotwamp received.
	inTTL, inTOS int
	ptp          bool // the requests have PTPv2 timestamps
	// auth: both datagrams are in the authenticated format, with
	// stampAuthKey. hmac: gotwampd had the key, for the HMAC TLV.
	auth, hmac bool
	// tlvs are the flags and the type of each TLV of a reply, up to the first
	// malformed one.
	tlvs []uint16
}

// Types and flags of the TLVs in the captures (RFC 8972 §5.1, §5.2).
const (
	u  = uint16(wire.TLVUnrecognized) << 8
	um = u | uint16(wire.TLVMalformed)<<8
	ui = u | 0x2000
)

// stampAuthKey is the key of test/interop/stamp.
const stampAuthKey = "0123456789abcdef"

// base returns the octets of the base packet.
func (c stampCapture) base() int {
	if c.auth {
		return wire.STAMPAuthBaseSize
	}
	return wire.STAMPBaseSize
}

// stampCaptures describes the captures of the runs with the STAMP peers.
// teaparty's sender sends one packet, numbered 34, in each of three runs.
var stampCaptures = map[string]stampCapture{
	// gotwamp's Session-Sender with stamp-suite as a stateful reflector.
	"stamp-suite/TestGotwampToReflector-ipv4-stamp-suite_stateful-base-44":                  {octets: 44, seqs: []uint32{0, 1, 49}, ttl: 255, inTTL: 255},
	"stamp-suite/TestGotwampToReflector-ipv4-stamp-suite_stateful-dscp_ef_ttl_64-44":        {octets: 44, seqs: []uint32{0, 1, 49}, ttl: 64, inTTL: 255},
	"stamp-suite/TestGotwampToReflector-ipv4-stamp-suite_stateful-ptpv2-44":                 {octets: 44, seqs: []uint32{0, 1, 49}, ttl: 255, inTTL: 255, ptp: true},
	"stamp-suite/TestGotwampToReflector-ipv4-stamp-suite_stateful-ssid-44":                  {octets: 44, seqs: []uint32{0, 1, 49}, ssid: 0x1234, ttl: 255, inTTL: 255},
	"stamp-suite/TestGotwampToReflector-ipv4-stamp-suite_stateful-ssid_extra_padding_30-74": {octets: 74, seqs: []uint32{0, 1, 49}, ssid: 0xffff, ttl: 255, inTTL: 255, tlvs: []uint16{1}},
	// The TLVs of gotwamp's Session-Sender.
	"stamp-suite/TestGotwampTLVs-ipv4-stamp-suite_stateful-location-104":             {octets: 104, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, tlvs: []uint16{2}},
	"teaparty/TestGotwampTLVs-ipv4-teaparty-location-104":                            {octets: 104, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, tlvs: []uint16{2}},
	"stamp-suite/TestGotwampTLVs-ipv4-stamp-suite_stateful-timestamp_information-52": {octets: 52, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, tlvs: []uint16{3}},
	"teaparty/TestGotwampTLVs-ipv4-teaparty-timestamp_information-52":                {octets: 52, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, tlvs: []uint16{3}},
	"stamp-suite/TestGotwampTLVs-ipv4-stamp-suite_stateful-class_of_service-52":      {octets: 52, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, inTOS: 40, tlvs: []uint16{4}},
	"teaparty/TestGotwampTLVs-ipv4-teaparty-class_of_service-52":                     {octets: 52, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, inTOS: 40, tlvs: []uint16{4}},
	"stamp-suite/TestGotwampTLVs-ipv4-stamp-suite_stateful-direct_measurement-60":    {octets: 60, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, tlvs: []uint16{5}},
	"teaparty/TestGotwampTLVs-ipv4-teaparty-direct_measurement-60":                   {octets: 60, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, tlvs: []uint16{u | 5}},
	"stamp-suite/TestGotwampTLVs-ipv4-stamp-suite_stateful-follow-up_telemetry-64":   {octets: 64, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, tlvs: []uint16{7}},
	"teaparty/TestGotwampTLVs-ipv4-teaparty-follow-up_telemetry-64":                  {octets: 64, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, tlvs: []uint16{7}},
	// stamp-suite as sender with gotwampd's Light reflector.
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-light.stamp_base-44":                   {octets: 44, seqs: []uint32{0, 1, 49}, ttl: 255, inTTL: 255},
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-light.stamp_ssid-44":                   {octets: 44, seqs: []uint32{0, 1, 49}, ssid: 4660, ttl: 255, inTTL: 255},
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-light.stamp_ptpv2-44":                  {octets: 44, seqs: []uint32{0, 1, 49}, ttl: 255, inTTL: 255, ptp: true},
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-light.stamp_extra_padding_64-112":      {octets: 112, seqs: []uint32{0, 1, 49}, ssid: 4660, ttl: 255, inTTL: 255, tlvs: []uint16{1}},
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-twamp_light_base-44":                   {octets: 44, seqs: []uint32{0, 1, 49}, light: true, ttl: 255, inTTL: 255},
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-twamp_light_ssid-44":                   {octets: 44, seqs: []uint32{0, 1, 49}, ssid: 4660, light: true, ttl: 255, inTTL: 255},
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-twamp_light_ptpv2-44":                  {octets: 44, seqs: []uint32{0, 1, 49}, light: true, ttl: 255, inTTL: 255, ptp: true},
	"stamp-suite/TestStampSuiteToGotwampd-ipv4-twamp_light_extra_padding_64-112":      {octets: 112, seqs: []uint32{0, 1, 49}, ssid: 4660, light: true, ttl: 255, inTTL: 255},
	"stamp-suite/TestStampSuiteTLVs-ipv4-timestamp_information_direct_measurement-68": {octets: 68, seqs: []uint32{0, 1, 9}, ttl: 255, inTTL: 255, tlvs: []uint16{3, 5}},
	"stamp-suite/TestStampSuiteTLVs-ipv4-class_of_service-52":                         {octets: 52, seqs: []uint32{0, 1, 9}, ttl: 255, inTTL: 255, inTOS: 184, tlvs: []uint16{4}},
	"stamp-suite/TestStampSuiteTLVs-ipv4-location_follow-up_telemetry-112":            {octets: 112, seqs: []uint32{0, 1, 9}, ttl: 255, inTTL: 255, tlvs: []uint16{2, 7}},
	"stamp-suite/TestStampSuiteTLVs-ipv4-bad_length-52":                               {octets: 52, seqs: []uint32{0, 1, 9}, ttl: 255, inTTL: 255, tlvs: []uint16{um | 1}},
	// gotwamp's Session-Sender with teaparty as a stateful reflector, whose
	// count starts with 1.
	"teaparty/TestGotwampToReflector-ipv4-teaparty-base-44":                  {octets: 44, seqs: []uint32{1, 2, 50}, ttl: 255, inTTL: 64},
	"teaparty/TestGotwampToReflector-ipv4-teaparty-dscp_ef_ttl_64-44":        {octets: 44, seqs: []uint32{1, 2, 50}, ttl: 64, inTTL: 64},
	"teaparty/TestGotwampToReflector-ipv4-teaparty-ptpv2-44":                 {octets: 44, seqs: []uint32{1, 2, 50}, ttl: 255, inTTL: 64, ptp: true},
	"teaparty/TestGotwampToReflector-ipv4-teaparty-ssid-44":                  {octets: 44, seqs: []uint32{1, 2, 50}, ssid: 0x1234, ttl: 255, inTTL: 64},
	"teaparty/TestGotwampToReflector-ipv4-teaparty-ssid_extra_padding_30-74": {octets: 74, seqs: []uint32{1, 2, 50}, ssid: 0xffff, ttl: 255, inTTL: 64, tlvs: []uint16{1}},
	// teaparty as sender with gotwampd's Light reflector.
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_base-44":              {octets: 44, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_ssid-44":              {octets: 44, seqs: []uint32{0, 1, 2}, ssid: 0x1234, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_dscp_ef_ttl_255-44":   {octets: 44, seqs: []uint32{0, 1, 2}, ttl: 255, inTTL: 255, inTOS: 184},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_extra_padding_64-112": {octets: 112, seqs: []uint32{0, 1, 2}, ssid: 0x1234, ttl: 64, inTTL: 64, tlvs: []uint16{1}},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_class_of_service-52":  {octets: 52, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64, tlvs: []uint16{4}},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_base-44":              {octets: 44, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_ssid-44":              {octets: 44, seqs: []uint32{0, 1, 2}, ssid: 0x1234, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_dscp_ef_ttl_255-44":   {octets: 44, seqs: []uint32{0, 1, 2}, light: true, ttl: 255, inTTL: 255, inTOS: 184},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_extra_padding_64-112": {octets: 112, seqs: []uint32{0, 1, 2}, ssid: 0x1234, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_class_of_service-52":  {octets: 52, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	// The TLVs that gotwampd understands, and three that it does not.
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_timestamp_information-52": {octets: 52, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64, tlvs: []uint16{3}},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_timestamp_information-52": {octets: 52, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_location-84":              {octets: 84, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64, tlvs: []uint16{2}},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_location-84":              {octets: 84, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_follow-up_telemetry-64":   {octets: 64, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64, tlvs: []uint16{7}},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_follow-up_telemetry-64":   {octets: 64, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_access_report-52":         {octets: 52, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64, tlvs: []uint16{u | 6}},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_access_report-52":         {octets: 52, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_hmac-64":                  {octets: 64, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64, tlvs: []uint16{u | 8}},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_hmac-64":                  {octets: 64, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	"teaparty/TestTeapartyToGotwampd-ipv4-light.stamp_unassigned_type-80":       {octets: 80, seqs: []uint32{0, 1, 2}, ttl: 64, inTTL: 64, tlvs: []uint16{u | 0xff}},
	"teaparty/TestTeapartyToGotwampd-ipv4-twamp_light_unassigned_type-80":       {octets: 80, seqs: []uint32{0, 1, 2}, light: true, ttl: 64, inTTL: 64},
	// The authenticated mode, and the HMAC TLV in both modes.
	"stamp-suite/TestGotwampAuthenticated-ipv4-stamp-suite_stateful-base-112":           {octets: 112, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, auth: true},
	"stamp-suite/TestGotwampAuthenticated-ipv4-stamp-suite_stateful-hmac_tlv-132":       {octets: 132, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, auth: true, hmac: true, tlvs: []uint16{8}},
	"stamp-suite/TestGotwampAuthenticated-ipv4-stamp-suite_unauthenticated-hmac_tlv-64": {octets: 64, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, hmac: true, tlvs: []uint16{8}},
	"stamp-suite/TestStampSuiteAuthenticated-ipv4-mode_A_base-112":                      {octets: 112, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, auth: true},
	"stamp-suite/TestStampSuiteAuthenticated-ipv4-mode_O_extra_padding_64-132":          {octets: 132, seqs: []uint32{0, 1, 19}, ssid: 0x1234, ttl: 255, inTTL: 255, hmac: true, tlvs: []uint16{1, 8}},
	"teaparty/TestGotwampAuthenticated-ipv4-teaparty-base-112":                          {octets: 112, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, auth: true},
	"teaparty/TestGotwampAuthenticated-ipv4-teaparty-hmac_tlv-132":                      {octets: 132, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, auth: true, hmac: true, tlvs: []uint16{8}},
	"teaparty/TestGotwampAuthenticated-ipv4-teaparty_unauthenticated-hmac_tlv-64":       {octets: 64, seqs: []uint32{1, 2, 20}, ssid: 0x1234, ttl: 255, inTTL: 64, hmac: true, tlvs: []uint16{8}},
	"teaparty/TestTeapartyAuthenticated-ipv4-base-112":                                  {octets: 112, seqs: []uint32{0}, ssid: 0x1234, ttl: 64, inTTL: 64, auth: true},
	"teaparty/TestTeapartyAuthenticated-ipv4-hmac_tlv-132":                              {octets: 132, seqs: []uint32{0}, ssid: 0x1234, ttl: 64, inTTL: 64, auth: true, hmac: true, tlvs: []uint16{8}},
	"teaparty/TestTeapartyAuthenticated-ipv4-extra_padding-132":                         {octets: 132, seqs: []uint32{0}, ssid: 0x1234, ttl: 64, inTTL: 64, auth: true, tlvs: []uint16{1}},
	"teaparty/TestTeapartyAuthenticated-ipv4-class_of_service_without_the_hmac_tlv-120": {octets: 120, seqs: []uint32{0}, ssid: 0x1234, ttl: 64, inTTL: 64, auth: true, tlvs: []uint16{ui | 4}},
	// A TLV sent without the U flag, which gotwampd leaves as it is.
	"teaparty/TestTLVWithoutUFlag-ipv4-70": {octets: 70, seqs: []uint32{0}, ttl: 64, inTTL: 64, tlvs: []uint16{1}},
}

// TestSTAMP decodes each capture of the STAMP peers and checks what it shows.
func TestSTAMP(t *testing.T) {
	var files []string
	for _, dir := range []string{"stamp-suite", "teaparty"} {
		f, err := filepath.Glob(filepath.Join(dir, "*"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f...)
	}
	if len(files) != len(stampCaptures) {
		t.Errorf("%d files, %d described: %q", len(files), len(stampCaptures), files)
	}
	for name, want := range stampCaptures {
		t.Run(name, func(t *testing.T) {
			text, err := os.ReadFile(filepath.FromSlash(name) + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			ds, err := parse(string(text))
			if err != nil {
				t.Fatal(err)
			}
			if len(ds) != 2*len(want.seqs) {
				t.Fatalf("%d datagrams, want %d requests, each with its reply", len(ds), len(want.seqs))
			}
			for i := range want.seqs {
				checkSTAMPExchange(t, ds[2*i], ds[2*i+1], want, i)
			}
		})
	}
}

// checkSTAMPExchange checks the exchange number i of a capture.
func checkSTAMPExchange(t *testing.T, req, rep datagram, want stampCapture, i int) {
	t.Helper()
	if req.received == rep.received {
		t.Fatalf("exchange %d: both datagrams went the same way", i)
	}
	in := rep
	if req.received {
		in = req
	}
	if in.ttl != want.inTTL || in.tos != want.inTOS {
		t.Errorf("exchange %d: received with TTL %d, TOS %d, want %d and %d", i, in.ttl, in.tos, want.inTTL, want.inTOS)
	}
	if len(req.data) != want.octets || len(rep.data) != want.octets {
		t.Fatalf("exchange %d: %d and %d octets, want %d", i, len(req.data), len(rep.data), want.octets)
	}

	// The request: the base packet has nothing but these fields.
	var q wire.STAMPSenderPacket
	var p wire.ReflectorPacket
	put, decodeReply := q.PutHeader, p.Decode
	if want.auth {
		put, decodeReply = q.PutAuthHeader, p.DecodeSTAMPAuth
		if err := q.DecodeAuth(req.data); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	} else {
		var light wire.SenderPacket
		if err := light.Decode(req.data); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		q = wire.STAMPSenderPacket{Seq: light.Seq, Timestamp: light.Timestamp, ErrorEstimate: light.ErrorEstimate}
	}
	base := make([]byte, want.base())
	q.SSID = want.ssid
	if err := put(base); err != nil {
		t.Fatal(err)
	}
	if want.auth {
		if err := wire.NewSTAMPAuth([]byte(stampAuthKey)).SealBase(base); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(base, req.data[:want.base()]) || q.ErrorEstimate.PTP() != want.ptp {
		t.Errorf("request %d is not what its fields encode to: % x", i, req.data)
	}

	// The reply.
	if err := decodeReply(rep.data); err != nil {
		t.Fatalf("reply %d: %v", i, err)
	}
	if p.Seq != want.seqs[i] || p.SenderTTL != want.ttl {
		t.Errorf("reply %d: Sequence Number %d, Sender TTL %d, want %d, %d", i, p.Seq, p.SenderTTL, want.seqs[i], want.ttl)
	}
	if !p.ErrorEstimate.Valid() {
		t.Errorf("reply %d: Error Estimate %v", i, p.ErrorEstimate)
	}
	checkSTAMPReflected(t, req, rep, p, want, i)
}

// gotwampdFacts are what gotwampd knew of the request when it answered with rep:
// the ports are those of test/interop/stamp, which gives it no clock state, and
// nothing was lost. The follow-up of the last exchange tells of a reply
// that is not in the capture, so it is taken from rep.
func gotwampdFacts(req, rep datagram, p wire.ReflectorPacket, want stampCapture) wire.TLVFacts {
	loopback := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	info := wire.TimestampInfo{MethodIn: wire.TimestampSWLocal, MethodOut: wire.TimestampSWLocal}
	f := wire.TLVFacts{
		Location: wire.Location{Destination: loopback, DestinationPort: 28895, Source: loopback, SourcePort: 28897}, ReportLocation: true,
		Timestamps: info, TOS: req.tos, OnlyDSCP: -1, Counted: true, Received: p.Seq + 1, Transmitted: p.Seq + 1,
	}
	if want.auth || want.hmac {
		f.Auth, f.Authenticated, f.RequestSeq, f.ReplySeq = wire.NewSTAMPAuth([]byte(stampAuthKey)), want.auth, p.SenderSeq, p.Seq
	}
	for t, rest := wire.NextTLV(rep.data[want.base():]); t != nil; t, rest = wire.NextTLV(rest) {
		if t.Type() == wire.TLVFollowUpTelemetry {
			f.FollowUp = t.FollowUp()
		}
	}
	return f
}

// checkSTAMPReflected checks that reply number i is what gotwampd makes of its
// request, given the numbers and times in p: octet for octet, and for the
// replies of a peer up to its TLVs, whose values differ. Those of a peer with
// an HMAC TLV have to verify.
func checkSTAMPReflected(t *testing.T, req, rep datagram, p wire.ReflectorPacket, want stampCapture, i int) {
	t.Helper()
	made := bytes.Clone(req.data)
	reflect := p.ReflectSTAMP
	if want.light {
		reflect = p.Reflect
	} else if want.auth {
		reflect = p.ReflectSTAMPAuth
	}
	if _, err := reflect(made, len(made)); err != nil {
		t.Fatalf("reply %d: %v", i, err)
	}
	if !want.light {
		facts := gotwampdFacts(req, rep, p, want)
		facts.ReflectTLVs(made[want.base():])
		if want.auth {
			_ = facts.Auth.SealBase(made)
		}
		tlvs := rep.data[want.base():]
		for j, tlv := range want.tlvs {
			at := walkTLVs(tlvs, j)
			if at < 0 || uint16(tlvs[at])<<8|uint16(tlvs[at+1]) != tlv {
				t.Errorf("reply %d: TLV %d is not %#04x: % x", i, j, tlv, tlvs)
			}
		}
	}
	if want.hmac {
		wire.ReadTLVs(req.data[want.base():], rep.data[want.base():], wire.NewSTAMPAuth([]byte(stampAuthKey)), p.Seq, func(typ wire.TLVType, status wire.TLVStatus, _ wire.TLV) {
			if status != wire.TLVAnswered {
				t.Errorf("reply %d: TLV %v is %v", i, typ, status)
			}
		})
	}
	compared := len(made)
	if rep.received {
		compared = want.base()
	}
	if !bytes.Equal(made[:compared], rep.data[:compared]) {
		t.Errorf("reply %d is not what gotwampd makes of the request:\n% x\n% x", i, rep.data, made)
	}
}

// walkTLVs returns the offset of TLV number n, or -1.
func walkTLVs(b []byte, n int) int {
	at := 0
	for ; n > 0 && at+4 <= len(b); n-- {
		at += 4 + int(b[at+2])<<8 + int(b[at+3])
	}
	if at+4 > len(b) {
		return -1
	}
	return at
}

func TestWalkTLVs(t *testing.T) {
	b := []byte{0x80, 1, 0, 2, 9, 9, 0x80, 4, 0, 0}
	for n, want := range []int{0, 6, -1, -1} {
		if got := walkTLVs(b, n); got != want {
			t.Errorf("TLV %d at %d, want %d", n, got, want)
		}
	}
	if got := walkTLVs([]byte(strings.Repeat("\xff", 6)), 1); got != -1 {
		t.Errorf("a TLV that runs past the packet: %d", got)
	}
}
