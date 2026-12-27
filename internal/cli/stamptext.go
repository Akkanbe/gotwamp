package cli

import (
	"fmt"
	"net"
	"strings"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// stampText renders the lines of a summary on what the replies said about
// STAMP: one on the authenticated mode, one for each TLV asked with, one on
// the padding unless every reply returned it as it should, and one on the SSID
// when the reflector does not return it (SPEC §10.3).
//
//declscope:shared // the summary block holds it
func stampText(s *gotwampv1.RunSummary) string {
	st := s.GetStamp()
	var b strings.Builder
	if st.GetAuthenticated() {
		b.WriteString("stamp: authenticated mode\n")
	}
	if n := st.GetSsidNotReturned(); n > 0 {
		fmt.Fprintf(&b, "stamp ssid: %d of %d replies did not return it\n", n, s.GetReceived())
	}
	for _, t := range st.GetTlvs() {
		if t.GetTlv() == gotwampv1.StampTlv_STAMP_TLV_EXTRA_PADDING && t.GetAnswered() == uint64(s.GetReceived()) {
			continue
		}
		fmt.Fprintf(&b, "stamp %s: answered by %d of %d replies", enumList([]gotwampv1.StampTlv{t.GetTlv()}, "STAMP_TLV_"), t.GetAnswered(), s.GetReceived())
		for _, c := range []struct {
			n    uint64
			text string
		}{
			{t.GetNotUnderstood(), "not understood"},
			{t.GetMalformed(), "malformed"},
			{t.GetNotVerified(), "not verified"},
			{t.GetMissing(), "missing"},
		} {
			if c.n > 0 {
				fmt.Fprintf(&b, ", %d %s", c.n, c.text)
			}
		}
		if v := stampValue(t.GetTlv(), s); v != "" && t.GetAnswered() > 0 {
			b.WriteString(": " + v)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// stampValue renders what the last reply with the TLV t said.
func stampValue(t gotwampv1.StampTlv, run *gotwampv1.RunSummary) string {
	s := run.GetStamp()
	switch t {
	case gotwampv1.StampTlv_STAMP_TLV_LOCATION:
		l := s.GetLocation()
		text := fmt.Sprintf("sent from %s, arrived at %s", stampEndpoint(l.GetSource()), stampEndpoint(l.GetDestination()))
		if mac := l.GetSourceMac(); len(mac) > 0 {
			text += ", last hop " + net.HardwareAddr(mac).String()
		}
		if n := s.GetLocationChanges(); n > 0 {
			text += fmt.Sprintf(", %d changes", n)
		}
		return text
	case gotwampv1.StampTlv_STAMP_TLV_TIMESTAMP_INFORMATION:
		i := s.GetTimestampInformation()
		return fmt.Sprintf("T2 %s, clock %s; T3 %s, clock %s", stampMethod(i.GetTimestampIn()), stampSource(i.GetSyncSourceIn()),
			stampMethod(i.GetTimestampOut()), stampSource(i.GetSyncSourceOut()))
	case gotwampv1.StampTlv_STAMP_TLV_CLASS_OF_SERVICE:
		return fmt.Sprintf("reply dscp %s, %d refused, %d remarked, %d ce",
			dscpName(run.GetSpec().GetStampReplyDscp()), s.GetReplyDscpRefused(), s.GetReplyDscpRemarked(), s.GetReplyCe())
	case gotwampv1.StampTlv_STAMP_TLV_DIRECT_MEASUREMENT:
		d := s.GetDirectMeasurement()
		return fmt.Sprintf("%d sent; reflector %d received, %d sent", d.GetSenderTx(), d.GetReflectorRx(), d.GetReflectorTx())
	case gotwampv1.StampTlv_STAMP_TLV_FOLLOW_UP_TELEMETRY:
		u := s.GetFollowUpTelemetry()
		if u == nil {
			return "nothing to report"
		}
		at := "at an unknown time"
		if u.GetSentAt() != nil {
			at = "at " + u.GetSentAt().AsTime().Format(time.RFC3339Nano)
		}
		return fmt.Sprintf("reply %d sent %s, %s", u.GetReflectorSeq(), at, stampMethod(u.GetMethod()))
	}
	return ""
}

// stampEndpoint formats an end of the location, whose address and port the
// reflector may keep to itself.
func stampEndpoint(e *gotwampv1.Endpoint) string {
	switch {
	case e == nil:
		return "(not reported)"
	case e.GetAddress() == "":
		return fmt.Sprintf("(not reported):%d", e.GetPort())
	case e.GetPort() == 0:
		return e.GetAddress() + " (port not reported)"
	}
	return endpoint(e)
}

func stampMethod(m gotwampv1.StampTimestampMethod) string {
	if m == gotwampv1.StampTimestampMethod_STAMP_TIMESTAMP_METHOD_UNSPECIFIED {
		return "(not reported)"
	}
	return enumList([]gotwampv1.StampTimestampMethod{m}, "STAMP_TIMESTAMP_METHOD_")
}

func stampSource(s gotwampv1.StampSyncSource) string {
	if s == gotwampv1.StampSyncSource_STAMP_SYNC_SOURCE_UNSPECIFIED {
		return "(not reported)"
	}
	return enumList([]gotwampv1.StampSyncSource{s}, "STAMP_SYNC_SOURCE_")
}
