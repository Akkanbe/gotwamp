package mcp

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

// TestWriteLineAfterEnd: once the connection ends, a slow client still gets a
// message within drainTime. One that takes longer loses it and those after it,
// which then wait no more.
func TestWriteLineAfterEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		out, w := io.Pipe()
		defer out.Close()
		c := &connection{ctx: ctx, out: w}

		got := make(chan string, 1)
		go func() {
			time.Sleep(drainTime / 2)
			b := make([]byte, 8)
			n, _ := out.Read(b)
			got <- string(b[:n])
		}()
		for _, tc := range []struct {
			line string
			wait time.Duration
		}{{"slow\n", drainTime / 2}, {"stuck\n", drainTime}, {"lost\n", 0}} {
			start := time.Now()
			if err := c.writeLine([]byte(tc.line)); err != nil || time.Since(start) != tc.wait {
				t.Errorf("%q: %v after %v, want %v", tc.line, err, time.Since(start), tc.wait)
			}
		}
		if line := <-got; line != "slow\n" {
			t.Errorf("the client got %q", line)
		}
	})
}
