package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOTLPDefaults(t *testing.T) {
	c, err := Parse([]byte("export: {otlp: {enabled: true, endpoint: 'collector:4317'}}"))
	if err != nil {
		t.Fatal(err)
	}
	o := c.Export.OTLP
	if o.Protocol != "grpc" || o.URLPath != "/v1/metrics" || o.Compression != "gzip" || o.Temporality != "cumulative" || o.TLS.Insecure ||
		o.Timeout != 10*time.Second || o.QueueSize != 2048 || o.BatchSize != 64 || o.FlushInterval != 5*time.Second {
		t.Errorf("defaults = %+v", o)
	}
	if d := Default().Export.OTLP; d.Enabled || d.Endpoint != "" {
		t.Errorf("Default = %+v", d)
	}
	if ch := Diff(Default(), c); !slices.Equal(ch.Restart, []string{"export"}) {
		t.Errorf("a changed export.otlp needs %v restarted", ch.Restart)
	}
}

func TestOTLPValidation(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"endpoint: ''", "export.otlp.endpoint: is required when export.otlp.enabled is true"},
		{"endpoint: 'http://c:4317'", "export.otlp.endpoint: "},
		{"endpoint: ':4317'", "export.otlp.endpoint: \":4317\" is not host:port"},
		{"endpoint: 'c:0'", "export.otlp.endpoint: port \"0\" is not 1-65535"},
		{"protocol: udp", "export.otlp.protocol: "},
		{"url_path: v1/metrics", "export.otlp.url_path: "},
		{"compression: zstd", "export.otlp.compression: "},
		{"temporality: gauge", "export.otlp.temporality: "},
		{"tls: {ca: ca.pem}", "export.otlp.tls.ca: \"ca.pem\" is not an absolute path"},
		{"tls: {cert: /c.pem}", "export.otlp.tls: cert and key go together"},
		{"tls: {insecure: true, ca: /ca.pem}", "export.otlp.tls.insecure: "},
		{"headers: {'a b': x}", "export.otlp.headers.a b: header name is not"},
		{"headers: {Grpc-Timeout: 1S}", "export.otlp.headers.Grpc-Timeout: header name is reserved"},
		{`headers: {x-tenant: "a\nb"}`, "export.otlp.headers.x-tenant: header value is not printable ASCII"},
		{"headers_file: headers", "export.otlp.headers_file: "},
		{"resource_attributes: {'': x}", "export.otlp.resource_attributes.: "},
		{"timeout: 0s", "export.otlp.timeout: "},
		{"flush_interval: 1h", "export.otlp.flush_interval: "},
		{"queue_size: 0", "export.otlp.queue_size: "},
		{"batch_size: 1001", "export.otlp.batch_size: "},
	} {
		doc := "export:\n  otlp:\n    enabled: true\n    " + tc.yaml + "\n"
		if !strings.HasPrefix(tc.yaml, "endpoint") {
			doc += "    endpoint: 'c:4317'\n"
		}
		_, err := Parse([]byte(doc))
		if err == nil || !strings.Contains(err.Error(), "(1 problem)") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want one problem %q", tc.yaml, err, tc.want)
		}
	}
	// Nothing is checked while it is off.
	if _, err := Parse([]byte("export: {otlp: {protocol: udp}}")); err != nil {
		t.Errorf("disabled: %v", err)
	}
	for _, ep := range []string{"192.0.2.1:4317", "[2001:db8::1]:4317", "otel.example.net:4318"} {
		if _, err := Parse([]byte("export: {otlp: {enabled: true, protocol: http, endpoint: '" + ep + "'}}")); err != nil {
			t.Errorf("endpoint %s: %v", ep, err)
		}
	}
}

// TestOTLPHeadersCase: which of two headers that differ in case only is sent
// does not change from start to start.
func TestOTLPHeadersCase(t *testing.T) {
	o := OTLP{Headers: map[string]string{"X-A": "1", "X-a": "2", "x-A": "3", "x-a": "4"}}
	for range 100 {
		all, err := o.AllHeaders()
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 1 || all["x-a"] != "4" {
			t.Fatalf("headers %v, want x-a: 4", all)
		}
	}
}

func TestOTLPSecretWarnings(t *testing.T) {
	c, err := Parse([]byte("export: {otlp: {enabled: true, endpoint: 'c:4317', tls: {insecure: true}, headers: {Authorization: Bearer hunter2, x-tenant: a}, headers_file: /h}}"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range c.Warnings() {
		if strings.Contains(w.String(), "hunter2") {
			t.Errorf("a warning shows a secret: %s", w)
		}
		got = append(got, w.Path)
	}
	for _, p := range []string{"export.otlp.headers.Authorization", "export.otlp.headers_file"} {
		if !slices.Contains(got, p) {
			t.Errorf("no warning for %s in %v", p, got)
		}
	}
}

func TestOTLPAllHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "headers")
	write := func(s string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	o := OTLP{Headers: map[string]string{"X-Tenant": "a", "api-key": "old"}, HeadersFile: path}
	write("# comment\n\nApi-Key: s3cret:x\r\nauthorization:Basic Zm9v", 0o600)
	got, err := o.AllHeaders()
	want := map[string]string{"x-tenant": "a", "api-key": "s3cret:x", "authorization": "Basic Zm9v"}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("AllHeaders = %v, %v", got, err)
	}
	for _, body := range []string{"x: ok\ns3cret\n", "\ns3cret name: x\n", "\nx: s3cret\x01\n"} {
		write(body, 0o600)
		if _, err := o.AllHeaders(); err == nil || !strings.Contains(err.Error(), ":2: ") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: %v", body, err)
		}
	}

	// What is read is checked, whatever Load saw before.
	write("x: s3cret", 0o640)
	if _, err := o.AllHeaders(); err == nil || !strings.Contains(err.Error(), "export.otlp.headers_file: "+path+" has mode -rw-r-----") {
		t.Errorf("read with mode 0640: %v", err)
	}
	write("x: "+strings.Repeat("a", 1<<20), 0o600)
	if _, err := o.AllHeaders(); err == nil || !strings.Contains(err.Error(), "is larger than 1MiB") {
		t.Errorf("read more than 1MiB: %v", err)
	}

	// Load refuses a file that others may read, or that is missing.
	cfg := filepath.Join(t.TempDir(), "gotwampd.yaml")
	doc := "export: {otlp: {enabled: true, endpoint: 'c:4317', headers_file: " + path + "}}"
	if err := os.WriteFile(cfg, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	write("x: y", 0o640)
	if _, err := Load(cfg); err == nil || !strings.Contains(err.Error(), "export.otlp.headers_file: ") {
		t.Errorf("mode 0640: %v", err)
	}
	write("x: y", 0o600)
	if _, err := Load(cfg); err != nil {
		t.Errorf("mode 0600: %v", err)
	}
	o.HeadersFile = path + ".missing"
	if _, err := o.AllHeaders(); err == nil {
		t.Error("a missing file was accepted")
	}
}
