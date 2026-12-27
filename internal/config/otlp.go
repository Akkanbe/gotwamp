package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// otlpHeaderRE matches the header names that both HTTP and gRPC metadata
// allow.
var otlpHeaderRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// otlpReservedHeaders are the headers the transports set themselves.
var otlpReservedHeaders = []string{
	"connection", "content-encoding", "content-length", "content-type", "host", "te", "trailer",
	"transfer-encoding", "upgrade", "user-agent",
}

// checkOTLPHeader checks one header. Its errors do not show the value.
//
//declscope:shared // Validate checks export.otlp.headers with it
func checkOTLPHeader(name, value string) error {
	lower := strings.ToLower(name)
	switch {
	case !otlpHeaderRE.MatchString(name):
		return errors.New("header name is not made of letters, digits, '-', '_' and '.'")
	case strings.HasPrefix(lower, "grpc-") || strings.HasSuffix(lower, "-bin") || slices.Contains(otlpReservedHeaders, lower):
		return errors.New("header name is reserved")
	}
	for i := range len(value) {
		if value[i] < 0x20 || value[i] > 0x7e {
			return errors.New("header value is not printable ASCII")
		}
	}
	return nil
}

// AllHeaders returns Headers with those of HeadersFile, which win. Header
// names have no case: of two in Headers that differ in it only, the last in
// byte order wins, the one in lower case. The errors name the line of the
// file and never show a value.
func (o OTLP) AllHeaders() (map[string]string, error) {
	all := make(map[string]string, len(o.Headers))
	for _, name := range slices.Sorted(maps.Keys(o.Headers)) {
		all[strings.ToLower(name)] = o.Headers[name]
	}
	if o.HeadersFile == "" {
		return all, nil
	}
	b, err := keystore.ReadSecretFile(o.HeadersFile)
	if err != nil {
		return nil, fmt.Errorf("export.otlp.headers_file: %w", err)
	}
	n := 0
	for line := range strings.Lines(string(b)) {
		n++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok {
			return nil, fmt.Errorf(`export.otlp.headers_file: %s:%d: not "name: value"`, o.HeadersFile, n)
		}
		if err := checkOTLPHeader(name, value); err != nil {
			return nil, fmt.Errorf("export.otlp.headers_file: %s:%d: %w", o.HeadersFile, n, err)
		}
		all[strings.ToLower(name)] = value
	}
	return all, nil
}
