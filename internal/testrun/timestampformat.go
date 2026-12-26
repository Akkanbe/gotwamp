package testrun

import (
	"fmt"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
)

// timestampFormats are the values of timestamp_format in the configuration
// and in the API.
var timestampFormats = map[string]gotwampv1.TimestampFormat{
	"ntp":   gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP,
	"ptpv2": gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2,
}

// timestampFormatName converts the timestamp format a request asks for; it is
// empty for one that is not set. The other values are refused, among them
// "mixed", which only results have.
//
//declscope:shared // requests are checked and applied with it
func timestampFormatName(f gotwampv1.TimestampFormat) (string, error) {
	if f == gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_UNSPECIFIED {
		return "", nil
	}
	for name, v := range timestampFormats {
		if v == f {
			return name, nil
		}
	}
	return "", fmt.Errorf("timestamp_format: %v is not a format to send", f)
}

// timestampFormatProto converts a timestamp_format of the configuration.
//
//declscope:shared // SpecProto reports it
func timestampFormatProto(name string) gotwampv1.TimestampFormat { return timestampFormats[name] }

// timestampInfoProto reports the timestamp formats on the wire. It is nil
// when they are not known, as for a result stored before gotwamp kept them.
//
//declscope:shared // the summaries carry it
func timestampInfoProto(t sender.Timestamps) *gotwampv1.TimestampInfo {
	if t.Sender == sender.TimestampUnknown {
		return nil
	}
	info := &gotwampv1.TimestampInfo{Sender: observedFormat(t.Sender), Reflector: observedFormat(t.Reflector)}
	if t.TAIKnown {
		info.TaiOffset = durationpb.New(t.TAIOffset)
	}
	return info
}

func observedFormat(f sender.TimestampFormat) gotwampv1.TimestampFormat {
	switch f {
	case sender.TimestampNTP:
		return gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP
	case sender.TimestampPTPv2:
		return gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2
	case sender.TimestampMixed:
		return gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_MIXED
	default:
		return gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_UNSPECIFIED
	}
}
