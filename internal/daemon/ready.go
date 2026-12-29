package daemon

import (
	"fmt"
	"net"
	"os"
)

// notifyReady tells systemd that the start is over, for a unit of
// Type=notify (sd_notify(3)). Until then systemd holds back a reload, whose
// SIGHUP would end a process that is not yet ready for signals. Without
// NOTIFY_SOCKET, so outside such a unit, it does nothing.
//
//declscope:shared // Run calls it once Start has returned
func notifyReady() error {
	// The net package takes a leading @ for the abstract namespace, as
	// systemd does.
	path := os.Getenv("NOTIFY_SOCKET")
	if path == "" {
		return nil
	}
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return fmt.Errorf("tell systemd of the start: %w", err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("READY=1")); err != nil {
		return fmt.Errorf("tell systemd of the start: %w", err)
	}
	return nil
}
