package jsonl

import (
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
)

// timestampsRecord tells the timestamp formats on the wire (SPEC §9.7).
//
//declscope:shared // the summary record holds it
type timestampsRecord struct {
	Sender string `json:"sender"`
	// Reflector is null without a reply.
	Reflector *string `json:"reflector"`
	// TAIOffset is null when it was not known or not needed.
	TAIOffset *float64 `json:"tai_offset"`
}

// timestamps returns the record of t, or nil when it is not known.
//
//declscope:shared // summary calls it
func timestamps(t sender.Timestamps) *timestampsRecord {
	if t.Sender == sender.TimestampUnknown {
		return nil
	}
	r := &timestampsRecord{Sender: t.Sender.String()}
	if t.Reflector != sender.TimestampUnknown {
		name := t.Reflector.String()
		r.Reflector = &name
	}
	if t.TAIKnown {
		offset := t.TAIOffset.Seconds()
		r.TAIOffset = &offset
	}
	return r
}

// packetFormat names the format of the timestamps that the Error Estimate e
// covers.
//
//declscope:shared // packet calls it
func packetFormat(e errest.Estimate) string {
	if e.PTP() {
		return sender.TimestampPTPv2.String()
	}
	return sender.TimestampNTP.String()
}
