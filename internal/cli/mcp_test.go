package cli

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// TestMCPExit: how the command ends. Wrong TLS files show at the start.
func TestMCPExit(t *testing.T) {
	h := newHarness(t)
	if code, out, errs := h.runInput(t.Context(), strings.NewReader(""), "mcp"); code != ExitOK || out != "" || errs != "" {
		t.Errorf("no input: exit %d %q %q", code, out, errs)
	}
	if code, _, errs := h.runInput(t.Context(), iotest.ErrReader(errors.New("broken")), "mcp"); code != ExitFailure || !strings.Contains(errs, "broken") {
		t.Errorf("broken input: exit %d %q", code, errs)
	}
	files := []string{"--server", "192.0.2.1:9443", "--tls-ca", "/nonexistent", "--tls-cert", "/nonexistent", "--tls-key", "/nonexistent"}
	if code, out, errs := h.runInput(t.Context(), strings.NewReader(""), append(files, "mcp")...); code != ExitUsage || out != "" || !strings.Contains(errs, "--tls-ca") {
		t.Errorf("wrong TLS files: exit %d %q %q", code, out, errs)
	}

	in, inW := io.Pipe()
	defer inW.Close()
	interrupts := make(chan struct{}, 1)
	code := make(chan int, 1)
	go func() {
		code <- Main(t.Context(), []string{"mcp"}, BuildInfo{}, Env{Stdin: in, Interrupt: interrupts})
	}()
	interrupts <- struct{}{}
	select {
	case c := <-code:
		if c != ExitInterrupted {
			t.Errorf("interrupted: exit %d", c)
		}
	case <-time.After(10 * time.Second):
		t.Error("an interrupt does not end the command")
	}
}
