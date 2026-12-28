//declscope:namespace sqlite

package sqlite

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// The payload of a result row (results.data) is the JSON of its Summary or
// RunError in one of two formats, told apart by the first octet:
//
//   - '{': the JSON itself (schema version 1).
//   - payloadDeflate: the compact JSON, without the fields whose value is
//     their type's zero value, compressed with DEFLATE and dictionary 1.
//     It takes about 500 octets for a summary where the JSON takes over 2 KiB.
//
// Leaving out zero values loses nothing: decoding into a zero value leaves
// the missing fields zero. The dictionary is part of the format and never
// changes; a new dictionary would be a new format octet.
const payloadDeflate = 0x01

// maxPayloadJSON is the most JSON that a compressed payload may unpack to: far
// more than any result takes, and little for a corrupt row, which could
// otherwise unpack to a thousand times its size.
const maxPayloadJSON = 1 << 20

// compactPayload writes the payloads of the writer. It keeps its DEFLATE
// state between rows, so it belongs to the writer goroutine alone.
type compactPayload struct {
	buf bytes.Buffer
	fw  *flate.Writer
}

func newCompactPayload() *compactPayload {
	c := &compactPayload{}
	// Level 7 saves 2% over the default level, 6. flate.NewWriterDict fails
	// only for an invalid level.
	c.fw, _ = flate.NewWriterDict(&c.buf, 7, []byte(dictionary1))
	return c
}

// encode returns the payload of v, a *sender.Summary or a *store.RunError,
// in the compressed format.
func (c *compactPayload) encode(v any) ([]byte, error) {
	b, err := compactJSON(v)
	if err != nil {
		return nil, err
	}
	c.buf.Reset()
	c.buf.WriteByte(payloadDeflate)
	c.fw.Reset(&c.buf)
	if _, err := c.fw.Write(b); err != nil {
		return nil, err
	}
	if err := c.fw.Close(); err != nil {
		return nil, err
	}
	return bytes.Clone(c.buf.Bytes()), nil
}

// compactJSON returns the JSON of v without the fields holding the zero
// value of their type.
func compactJSON(v any) ([]byte, error) {
	switch v.(type) {
	case *sender.Summary, *store.RunError:
		// The options of encoding/json: the form its Unmarshal reads.
		return jsonv2.Marshal(v, json.DefaultOptionsV1(), jsonv2.OmitZeroStructFields(true))
	default:
		return nil, fmt.Errorf("no compact form for %T", v)
	}
}

// payloadJSON returns the JSON of a payload in either format.
func payloadJSON(data []byte) ([]byte, error) {
	switch {
	case len(data) == 0:
		return nil, errors.New("empty payload")
	case data[0] == '{':
		return data, nil
	case data[0] == payloadDeflate:
		r := flate.NewReaderDict(bytes.NewReader(data[1:]), []byte(dictionary1))
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, maxPayloadJSON+1))
		if len(b) > maxPayloadJSON {
			return nil, fmt.Errorf("the payload unpacks to more than %d octets", maxPayloadJSON)
		}
		return b, err
	default:
		return nil, fmt.Errorf("unknown payload format %#x", data[0])
	}
}

// dictionary1 is the DEFLATE dictionary of format payloadDeflate: the
// compact JSON of a summary and of a run error with every field set, with
// the fields of each object in alphabetical order. Never change
// it: rows written with it would no longer decode.
const dictionary1 = `{"Aborted":true,"DSCPReflected":{"CE":51,"Count":51,"Mode":51,"Remarked":51},"DupForward":51,"DupRev` +
	`erse":51,"EndedAt":"2026-10-05T01:26:14.870342795Z","ForeignSource":51,"Forward":{"Count":51,"Max":1` +
	`4857,"Mean":14857,"Median":14857,"Min":14857,"P90":14857,"P95":14857,"P99":14857,"P999":14857,"Sampl` +
	`es":51,"StdDev":14857},"ForwardHops":{"Count":51,"Max":51,"Min":51,"Mode":51},"Invalid":true,"Invali` +
	`dRTT":51,"Jitter":{"IPDVForward":{"Count":51,"Max":14857,"Mean":14857,"Median":14857,"Min":14857,"P9` +
	`0":14857,"P95":14857,"P99":14857,"P999":14857,"Samples":51,"StdDev":14857},"IPDVRTT":{"Count":51,"Ma` +
	`x":14857,"Mean":14857,"Median":14857,"Min":14857,"P90":14857,"P95":14857,"P99":14857,"P999":14857,"S` +
	`amples":51,"StdDev":14857},"IPDVReverse":{"Count":51,"Max":14857,"Mean":14857,"Median":14857,"Min":1` +
	`4857,"P90":14857,"P95":14857,"P99":14857,"P999":14857,"Samples":51,"StdDev":14857},"P95P50":14857,"P` +
	`DV":{"Count":51,"Max":14857,"Mean":14857,"Median":14857,"Min":14857,"P90":14857,"P95":14857,"P99":14` +
	`857,"P999":14857,"Samples":51,"StdDev":14857},"RFC3550":14857},"Late":51,"Local":"192.0.2.1:50000","` +
	`LossRatio":0.02,"LossSplitValid":true,"Lost":51,"LostForward":51,"LostReverse":51,"Malformed":51,"Ma` +
	`xClockError":14857,"MaxClockErrorUnknown":true,"NegativeOWD":51,"OWDValid":true,"Pending":51,"RTT":{` +
	`"Count":51,"Max":14857,"Mean":14857,"Median":14857,"Min":14857,"P90":14857,"P95":14857,"P99":14857,"` +
	`P999":14857,"Samples":51,"StdDev":14857},"Received":51,"ReflectedMismatch":51,"ReflectorDelay":{"Cou` +
	`nt":51,"Max":14857,"Mean":14857,"Median":14857,"Min":14857,"P90":14857,"P95":14857,"P99":14857,"P999` +
	`":14857,"Samples":51,"StdDev":14857},"ReflectorSynced":true,"Remote":"192.0.2.1:50000","Reordered":5` +
	`1,"ReorderedReverse":51,"Reverse":{"Count":51,"Max":14857,"Mean":14857,"Median":14857,"Min":14857,"P` +
	`90":14857,"P95":14857,"P99":14857,"P999":14857,"Samples":51,"StdDev":14857},"ReverseHops":{"Count":5` +
	`1,"Max":51,"Min":51,"Mode":51},"SID":"33333333333333333333333333333333","SendErrors":51,"SenderSynce` +
	`d":true,"Sent":51,"StartedAt":"2026-10-05T01:26:14.870342795Z","Stray":51,"Timestamping":51,"TxInval` +
	`id":51,"TxMissing":51,"TxTimestamps":true,"Unsupported":51,"Window":51}{"Accept":3,"Message":"accept` +
	`-session accept=3","Stage":"request"}`
