package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// The error codes of JSON-RPC 2.0 §5.1, and the one that MCP 2026-07-28
// defines and this server uses.
const (
	codeParse = -32700
	//declscope:shared // connection.go refuses a second request with an id in use
	codeInvalidRequest = -32600
	//declscope:shared // connection.go refuses what it does not serve
	codeMethodNotFound = -32601
	//declscope:shared // connection.go and call.go check the parameters
	codeInvalidParams = -32602
	//declscope:shared // connection.go cannot encode a result
	codeInternal = -32603
	//declscope:shared // connection.go checks the revision of each request
	codeUnsupportedVersion = -32022
)

// wireError is the error object of a response.
//
//declscope:shared // connection.go and call.go answer with it
type wireError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

//declscope:shared // connection.go and call.go answer with it
func errorf(code int, format string, args ...any) *wireError {
	return &wireError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// object is a JSON object, its members still encoded. Unlike a struct, it
// tells names apart by case, as JSON does.
type object map[string]json.RawMessage

// message is what a client sent: a request, a notification (without an id)
// or a response (without a method).
//
//declscope:shared // connection.go dispatches it
type message struct {
	id     json.RawMessage // a string or an integer; nil if there is none
	method string
	params object // nil if there are none
}

// decodeMessage decodes one line. With an error, the message has the id if
// it could be read, and the method if the line is a notification: that one
// must not be answered, not even with the error.
//
//declscope:shared // connection.go decodes its input
func decodeMessage(line []byte) (message, *wireError) {
	var m message
	if !utf8.Valid(line) || !json.Valid(line) {
		return m, errorf(codeParse, "the message is not valid JSON in UTF-8")
	}
	fields, ok := decodeObject(line)
	if !ok {
		return m, errorf(codeInvalidRequest, "the message is not a JSON object; batches are not supported")
	}
	if id, ok := fields["id"]; ok {
		if !isID(id) {
			return m, errorf(codeInvalidRequest, "the id is neither a string nor an integer")
		}
		m.id = id
	}
	if v, _ := decodeString(fields["jsonrpc"]); v != "2.0" {
		return m, errorf(codeInvalidRequest, `"jsonrpc" is not "2.0"`)
	}
	raw, ok := fields["method"]
	if !ok {
		if fields["result"] != nil || fields["error"] != nil {
			return m, nil // a response
		}
		return m, errorf(codeInvalidRequest, "the message has no method")
	}
	if m.method, ok = decodeString(raw); !ok || m.method == "" {
		return m, errorf(codeInvalidRequest, "the method is not a name")
	}
	if raw := fields["params"]; !isNull(raw) {
		if m.params, ok = decodeObject(raw); !ok {
			return m, errorf(codeInvalidParams, "the params are not an object")
		}
	}
	return m, nil
}

// isNull reports whether a member is absent or null.
//
//declscope:shared // call.go and connection.go treat optional parameters alike
func isNull(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

//declscope:shared // connection.go reads _meta, call.go the arguments
func decodeObject(raw json.RawMessage) (object, bool) {
	if b := bytes.TrimLeft(raw, " \t\r\n"); len(b) == 0 || b[0] != '{' {
		return nil, false
	}
	var o object
	return o, json.Unmarshal(raw, &o) == nil
}

//declscope:shared // connection.go and call.go read names and versions
func decodeString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	return s, json.Unmarshal(raw, &s) == nil
}

// isID reports whether a valid JSON value can identify a request: MCP allows
// strings and integers.
//
//declscope:shared // progress.go checks the token of a client with it
func isID(raw json.RawMessage) bool {
	return len(raw) > 0 && (raw[0] == '"' || raw[0] != 'n' && raw[0] != 't' && raw[0] != 'f' && !bytes.ContainsAny(raw, "[{.eE"))
}
