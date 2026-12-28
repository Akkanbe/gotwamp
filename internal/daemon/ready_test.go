package daemon

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// TestNotifyReady: gotwampd tells systemd that it has started once it serves,
// and runs without a systemd to tell.
func TestNotifyReady(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notify.sock")
	systemd, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer systemd.Close()
	t.Setenv("NOTIFY_SOCKET", path)
	c := testConfig(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c, Options{}) }()

	if err := systemd.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 100)
	n, err := systemd.Read(b)
	if err != nil || string(b[:n]) != "READY=1" {
		t.Fatalf("systemd got %q, %v", b[:n], err)
	}
	api, err := net.Dial("unix", c.Daemon.API.Socket)
	if err != nil {
		t.Errorf("ready without an API: %v", err)
	} else {
		_ = api.Close()
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}

	t.Setenv("NOTIFY_SOCKET", "")
	if err := notifyReady(); err != nil {
		t.Errorf("without NOTIFY_SOCKET: %v", err)
	}
}
