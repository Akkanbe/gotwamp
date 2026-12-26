package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// withReadBuffer returns open with the receive buffer of sender.read_buffer.
// It reads the setting for every socket, so that a reload reaches the runs
// that start after it without disturbing the others.
//
//declscope:shared // Start gives the runner its sockets with it
func withReadBuffer(cfg *liveConfig, open openFunc) openFunc {
	return func(network string, local netip.AddrPort, opts tstamp.Options, target netip.Addr) (tstamp.Conn, error) {
		opts.ReadBuffer = int(cfg.get().Sender.ReadBuffer)
		return open(network, local, opts, target)
	}
}

// warnReadBuffers logs, for each role in use, that its sockets get a smaller
// receive buffer than they ask for: a warning when the setting was written,
// information when it is the default, which the usual net.core.rmem_max of a
// distribution (212992) always caps. probe is probeReadBuffer.
//
//declscope:shared // Start checks the settings with it
func warnReadBuffers(cfg *config.Config, probe func(size int) (int, error), log *slog.Logger) {
	r := cfg.Reflector
	for _, s := range []struct {
		key  string
		used bool
		size config.Size
	}{
		{"reflector.read_buffer", r.Enabled && len(r.Light.Listeners)+len(r.Control.Listen) > 0, r.ReadBuffer},
		{"sender.read_buffer", cfg.Sender.Enabled, cfg.Sender.ReadBuffer},
	} {
		if !s.used {
			continue
		}
		if w := readBufferWarning(s.key, s.size, probe); w != "" {
			level := slog.LevelWarn
			if s.size == 0 {
				level = slog.LevelInfo
			}
			log.Log(context.Background(), level, w)
		}
	}
}

// readBufferWarning says that the kernel grants less than size, the value of
// the setting key, and what to do about it. It is empty when all is well or
// the buffer granted is unknown.
//
//declscope:shared // a reload checks a changed sender.read_buffer with it
func readBufferWarning(key string, size config.Size, probe func(size int) (int, error)) string {
	want := int(size)
	if want == 0 {
		want = tstamp.DefaultReadBuffer
	}
	got, err := probe(want)
	if err != nil || got >= want {
		return ""
	}
	return fmt.Sprintf("%s: the kernel grants a receive buffer of %d octets instead of %d, which may lose test packets at high rates; set net.core.rmem_max to at least %d",
		key, got, want, want)
}

// probeReadBuffer returns the receive buffer the kernel grants a UDP socket
// that asks for size.
//
//declscope:shared // Start and a reload probe with it
func probeReadBuffer(size int) (int, error) {
	opts := tstamp.Options{Mode: tstamp.ModeUserspace, ReadBuffer: size}
	c, err := tstamp.Listen("udp4", netip.MustParseAddrPort("127.0.0.1:0"), opts)
	if err != nil {
		if c, err = tstamp.Listen("udp6", netip.MustParseAddrPort("[::1]:0"), opts); err != nil {
			return 0, err
		}
	}
	defer c.Close()
	r, ok := c.(tstamp.ReadBufferReporter)
	if !ok {
		return 0, errors.New("the socket does not report its receive buffer")
	}
	return r.ReadBuffer(), nil
}
