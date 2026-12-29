package cli

import (
	"fmt"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// parseTimestampFormat converts the name of a timestamp format to send.
//
//declscope:shared // --timestamp-format and the session file take it
func parseTimestampFormat(name string) (gotwampv1.TimestampFormat, error) {
	switch name {
	case "ntp":
		return gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP, nil
	case "ptpv2":
		return gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2, nil
	default:
		return 0, fmt.Errorf("%q is not ntp or ptpv2", name)
	}
}

// ptpv2Used reports whether an end is known to have used PTPv2 timestamps,
// for which the sender needs the TAI offset.
//
//declscope:shared // the notes on the one-way delays depend on it
func ptpv2Used(t *gotwampv1.TimestampInfo) bool {
	const ntp = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP
	return t != nil && (t.GetSender() != ntp || t.GetReflector() > ntp)
}

// timestampFormatText renders the line of a summary on the timestamp formats
// on the wire (SPEC §10.3). It is empty when both ends used NTP, or when the
// formats are not known.
//
//declscope:shared // the summary block holds it
func timestampFormatText(t *gotwampv1.TimestampInfo) string {
	if !ptpv2Used(t) {
		return ""
	}
	formats := enumName(t.GetSender(), "TIMESTAMP_FORMAT_") + " (sender)"
	if t.GetReflector() != gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_UNSPECIFIED {
		formats += ", " + enumName(t.GetReflector(), "TIMESTAMP_FORMAT_") + " (reflector)"
	}
	if t.TaiOffset == nil {
		return "format: " + formats + "; TAI offset unknown: one-way delays not valid\n"
	}
	return fmt.Sprintf("format: %s; TAI offset %g s\n", formats, t.GetTaiOffset().AsDuration().Seconds())
}
