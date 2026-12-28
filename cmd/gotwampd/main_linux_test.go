//declscope:namespace main

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestSIGHUPDuringStart: a SIGHUP that comes while gotwampd still reads its
// configuration does not end it. It is a reload once the start is over.
func TestSIGHUPDuringStart(t *testing.T) {
	body := "daemon: {api: {socket: " + filepath.Join(t.TempDir(), "d.sock") + "}, metrics: {listen: \"\"}}\n" +
		"reflector: {light: {listeners: [{listen: \"127.0.0.1:0\"}]}, control: {listen: [\"127.0.0.1:0\"]}}\n"
	// The start waits for the end of a FIFO.
	path := filepath.Join(t.TempDir(), "fifo.yaml")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out syncBuffer
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"--config", path}, &out, &out) }()
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s:\n%s", what, out.String())
			}
		}
	}
	// Opening it for writing without waiting works once it is being read.
	var fifo *os.File
	waitFor("gotwampd to open its configuration", func() bool {
		var err error
		fifo, err = os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		return err == nil
	})
	defer fifo.Close()

	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(writeConfig(t, body), path); err != nil { // for the reload
		t.Fatal(err)
	}
	if _, err := fifo.WriteString(body); err != nil {
		t.Fatal(err)
	}
	if err := fifo.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor("the reload", func() bool { return strings.Contains(out.String(), `"msg":"configuration reloaded"`) })
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("exit %d:\n%s", code, out.String())
	}
}
