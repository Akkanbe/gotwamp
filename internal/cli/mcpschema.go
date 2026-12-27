package cli

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Akkanbe/gotwamp/internal/profile"
)

// mcpField describes an argument of a tool to a model.
//
//declscope:shared // the tools describe their arguments with it
type mcpField struct {
	doc string
	// def is the default if it is not 0. The daemon's own defaults are not
	// known here.
	def uint32
	// max is the largest value if it is not 0.
	max uint32
}

// mcpFields are the arguments of a tool, by the names of the fields of their
// message; one in a message inside it is "compat.start_time".
//
//declscope:shared // the tools describe their arguments with it
type mcpFields map[string]mcpField

// mcpSchema returns the JSON Schema of a message in the JSON form of Protocol
// Buffers, as the tools decode it.
//
//declscope:shared // the tools describe their arguments with it
func mcpSchema(m protoreflect.MessageDescriptor, fields mcpFields, required []string) map[string]any {
	s := mcpObjectSchema(m, "", fields)
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func mcpObjectSchema(m protoreflect.MessageDescriptor, prefix string, fields mcpFields) map[string]any {
	properties := map[string]any{}
	for i := range m.Fields().Len() {
		f := m.Fields().Get(i)
		path := prefix + string(f.Name())
		doc := fields[path]
		var s map[string]any
		if f.IsList() {
			s = map[string]any{"type": "array", "items": mcpValueSchema(f, path, mcpField{}, fields)}
		} else {
			s = mcpValueSchema(f, path, doc, fields)
		}
		s["description"] = doc.doc
		properties[string(f.Name())] = s
	}
	s := map[string]any{"type": "object", "additionalProperties": false}
	if len(properties) > 0 {
		s["properties"] = properties
	}
	return s
}

// mcpValueSchema describes one value of a field. It covers the types that the
// requests have; TestMCPSchemas fails for another one.
func mcpValueSchema(f protoreflect.FieldDescriptor, path string, doc mcpField, fields mcpFields) map[string]any {
	switch f.Kind() {
	case protoreflect.BoolKind:
		return map[string]any{"type": "boolean"}
	case protoreflect.StringKind:
		return map[string]any{"type": "string"}
	case protoreflect.Uint32Kind:
		return mcpIntegerSchema(doc)
	case protoreflect.EnumKind:
		var names []string
		for i := range f.Enum().Values().Len() {
			// Value 0 is "not set": leaving the argument out says that.
			if v := f.Enum().Values().Get(i); v.Number() != 0 {
				names = append(names, string(v.Name()))
			}
		}
		return map[string]any{"type": "string", "enum": names}
	case protoreflect.MessageKind:
		switch f.Message().FullName() {
		case "google.protobuf.Duration":
			return map[string]any{"type": "string", "pattern": `^[0-9]+(\.[0-9]{1,9})?s$`, "examples": []string{"0.1s", "2s"}}
		case "google.protobuf.Timestamp":
			return map[string]any{"type": "string", "format": "date-time", "examples": []string{"2026-01-31T09:00:00Z"}}
		}
		return mcpObjectSchema(f.Message(), path+".", fields)
	}
	return map[string]any{}
}

// mcpIntegerSchema describes a uint32.
//
//declscope:shared // watch_results has arguments of its own
func mcpIntegerSchema(doc mcpField) map[string]any {
	s := map[string]any{"type": "integer", "minimum": 0, "maximum": uint32(math.MaxUint32)}
	if doc.doc != "" {
		s["description"] = doc.doc
	}
	if doc.def != 0 {
		s["default"], s["minimum"] = doc.def, 1
	}
	if doc.max != 0 {
		s["maximum"] = doc.max
	}
	return s
}

// decodeStrict decodes JSON into v and refuses fields it does not have.
//
//declscope:shared // watch_results has arguments of its own
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// mcpTestFields describe a test, the arguments of resolve_test and run_test.
//
//declscope:shared // the tools describe their arguments with it
var mcpTestFields = mcpFields{
	"target":                {doc: "Host name or IP address of the reflector to measure against."},
	"profile":               {doc: "Name of a peer profile, one of " + strings.Join(profile.Names(), ", ") + ": settings and limits of a known TWAMP implementation, applied below the values given here. Left out, the configured default applies; an empty string applies none."},
	"mode":                  {doc: "MODE_FULL sets the test up over a TWAMP control connection (TCP 862); MODE_LIGHT sends test packets without one, to a reflector configured for it. Left out, the mode of the peer profile applies, else the configured default, which is full unless changed; an argument of the other mode is then refused."},
	"ipv":                   {doc: "Address family used to reach the target."},
	"source_address":        {doc: "Source address of the packets. Left out, the route decides."},
	"interface":             {doc: "Network interface or VRF device to bind to; an empty string binds to none."},
	"control_port":          {doc: "TCP port of the control connection (full mode); 862 by default.", max: math.MaxUint16},
	"receiver_port":         {doc: "UDP port of the reflector. By default the same as sender_port in full mode, 862 in light mode.", max: math.MaxUint16},
	"sender_port":           {doc: "UDP port to send from; 0 picks one from compat.sender_port_range.", max: math.MaxUint16},
	"count":                 {doc: "Number of packets, 1 to 100000."},
	"interval":              {doc: "Time between two packets, or its mean with an exponential distribution."},
	"interval_distribution": {doc: "Whether the time between packets is fixed or random."},
	"timeout":               {doc: "How long to wait for a reply before the packet counts as lost."},
	"padding":               {doc: "Octets of padding added to each test packet."},
	"padding_fill":          {doc: "What the padding consists of."},
	"dscp":                  {doc: "DSCP (traffic class) of the test packets.", max: 63},
	"ttl":                   {doc: "TTL or hop limit of the test packets; 255 by default.", max: math.MaxUint8},
	"dont_fragment":         {doc: "Never fragment the test packets (DF bit): one too large for the path is lost, or not sent at all (not_sent_too_large in the summary). With compare over padding it finds the path MTU. The replies may still be fragmented."},
	"security":              {doc: "Security mode (full mode only). Those other than unauthenticated need key_id. For STAMP, see stamp_authenticated."},
	"control_timeout":       {doc: "How long to wait for each answer on the control connection."},
	"compat":                {doc: "Settings that work around differences between TWAMP implementations. Rarely needed."},
	"dscp_ecn_monitoring":   {doc: "Have the reflector report the DSCP and ECN it received, which shows remarking on the way (RFC 7750)."},
	"key_id":                {doc: "Name of the shared secret in gotwampd's keys file. The secret itself is never an argument."},
	"max_pbkdf2_count":      {doc: "Largest Count of a Server Greeting to accept (full mode, authenticated and encrypted modes); 0 uses the configured default, 32768 unless changed.", max: 4194304},
	"extensions":            {doc: "TWAMP extensions to use if the server offers them (full mode only). DSCP and ECN monitoring has an argument of its own, and so has the timestamp format."},
	"octets_to_reflect":     {doc: "Two octets the server echoes when it accepts the session (RFC 6038).", max: math.MaxUint16},
	"padding_to_reflect":    {doc: "Octets of padding the reflector returns unchanged (RFC 6038).", max: math.MaxUint16},
	"stamp":                 {doc: "Send STAMP packets (RFC 8762; light mode only)."},
	"ssid":                  {doc: "STAMP session identifier (RFC 8972; light mode with stamp only); 0 sends none.", max: math.MaxUint16},
	"stamp_tlvs":            {doc: "STAMP TLVs to ask the reflector with (RFC 8972; light mode with stamp only): the addresses it sees (STAMP_TLV_LOCATION), how it takes its timestamps, the DSCP and ECN it received, its packet counters, when it sent the reply before. padding asks for the Extra Padding TLV."},
	"stamp_reply_dscp":      {doc: "DSCP the replies should have, with STAMP_TLV_CLASS_OF_SERVICE in stamp_tlvs. Left out, that of the test packets.", max: 63},
	"stamp_authenticated":   {doc: "Use the authenticated mode of STAMP (RFC 8762; light mode with stamp only) with the shared secret key_id. The reflector must be configured for it."},
	"stamp_hmac_tlv":        {doc: "Protect the STAMP TLVs with an HMAC of the shared secret key_id (RFC 8972; light mode with stamp only). stamp_authenticated with stamp_tlvs always does."},
	"stamp_zero_ssid":       {doc: "What to do when the reflector does not return the ssid: go on and count the replies, or end the test with an error."},
	"require_extensions":    {doc: "TWAMP extensions the test fails without (full mode only)."},
	"timestamp_format":      {doc: "Format of the timestamps in the packets. TIMESTAMP_FORMAT_MIXED occurs in results only."},
	"thresholds":            {doc: "Conditions METRIC>LIMIT or METRIC>=LIMIT that the results must not meet, separated by commas, such as loss>1%,rtt.p95>20ms."},
	"min_samples":           {doc: "Fewest samples a metric is usable with; 1 by default. A threshold on a metric with fewer is not evaluated.", max: 1000000},
	"accuracy_budget":       {doc: "Largest error of both clocks together the one-way delays are usable with; 0s sets no limit."},
	"compare":               {doc: "Compare 2 to 8 values of one parameter in one test, to see whether the path treats traffic classes differently (DSCP) or loses large packets (padding). The values take turns: count and interval are those of all together, so that each value gets count divided by the number of values. thresholds then apply to each value, and METRIC>baseline+LIMIT, such as rtt.p95>baseline+5ms, compares it with the first one."},

	"compare.dimension": {doc: "What the values are. The argument dscp or padding must then be left out."},
	"compare.values":    {doc: "2 to 8 different DSCPs (0 to 63) or numbers of octets of padding. The first is the baseline."},

	"compat.zero_addresses":           {doc: "Send zero addresses in the session request, for a NAT on the way."},
	"compat.start_time":               {doc: "What the Start Time of the session request holds."},
	"compat.accept_alternate_port":    {doc: "Accept another UDP port than the one asked for."},
	"compat.tolerate_zero_multiplier": {doc: "Accept replies whose error estimate has a multiplier of 0, as of unknown error."},
	"compat.control_dscp":             {doc: "DSCP of the control connection.", max: 63},
	"compat.end_delay":                {doc: "Wait before the session is stopped."},
	"compat.sender_port_range":        {doc: "Range to pick sender_port from."},
	"compat.sender_port_range.first":  {doc: "First port.", max: math.MaxUint16},
	"compat.sender_port_range.last":   {doc: "Last port, included.", max: math.MaxUint16},
	"compat.reflector_sequence":       {doc: "How the reflector numbers its replies: with a counter of its own, or with the number of the packet it answers."},
}
