package daemon

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestWarnReadBuffers: each role in use is told once when the kernel grants
// less than its setting asks for: as a warning for a written setting, as
// information for the default.
func TestWarnReadBuffers(t *testing.T) {
	// The limit of many distributions.
	const limit = 212_992
	capped := func(size int) (int, error) { return min(size, limit), nil }
	for _, tc := range []struct {
		name  string
		setup func(*config.Config)
		probe func(int) (int, error)
		want  []string
		// warns is how many of them are warnings.
		warns int
	}{
		{"defaults", func(*config.Config) {}, capped, []string{
			"reflector.read_buffer: the kernel grants a receive buffer of 212992 octets instead of 1048576",
			"sender.read_buffer: the kernel grants a receive buffer of 212992 octets instead of 1048576",
		}, 0},
		{"one too large", func(c *config.Config) {
			c.Sender.ReadBuffer, c.Reflector.ReadBuffer = limit, 8<<20
		}, capped, []string{"net.core.rmem_max to at least 8388608"}, 1},
		{"roles off", func(c *config.Config) {
			c.Sender.Enabled, c.Reflector.Enabled = false, false
		}, capped, nil, 0},
		{"nothing listens", func(c *config.Config) {
			c.Sender.Enabled = false
			c.Reflector.Light.Listeners, c.Reflector.Control.Listen = nil, nil
		}, capped, nil, 0},
		{"unknown", func(*config.Config) {}, func(int) (int, error) { return 0, errors.New("no socket") }, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig(t)
			tc.setup(c)
			var logs syncBuffer
			warnReadBuffers(c, tc.probe, slog.New(slog.NewTextHandler(&logs, nil)))
			if n := strings.Count(logs.String(), "the kernel grants"); n != len(tc.want) {
				t.Errorf("%d messages, want %d:\n%s", n, len(tc.want), logs.String())
			}
			if n := strings.Count(logs.String(), "level=WARN"); n != tc.warns {
				t.Errorf("%d warnings, want %d:\n%s", n, tc.warns, logs.String())
			}
			for _, w := range tc.want {
				if !strings.Contains(logs.String(), w) {
					t.Errorf("missing %q in:\n%s", w, logs.String())
				}
			}
		})
	}
}
