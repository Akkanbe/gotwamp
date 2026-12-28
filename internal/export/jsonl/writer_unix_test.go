//go:build unix

//declscope:namespace writer // the writer tests on a FIFO, with the helpers of writer_test.go

package jsonl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func newFIFO(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "results.jsonl")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	return path
}

func openReader(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// TestFIFOWithoutReader: Open does not wait for a reader, records are dropped
// until there is one, and again after it has gone.
func TestFIFOWithoutReader(t *testing.T) {
	path := newFIFO(t)
	clock := &fakeClock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)}
	var w *Writer
	opened := make(chan error, 1)
	go func() {
		var err error
		w, err = Open(Config{Path: path, Now: clock.now})
		opened <- err
	}()
	select {
	case err := <-opened:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		openReader(t, path) // lets Open go on
		<-opened
		_ = w.Close()
		t.Fatal("Open waits for a reader")
	}
	var written, dropped uint64
	for range 2 {
		clock.set(clock.now().Add(reopenDelay))
		w.Publish(failure(0))
		dropped++
		waitFor(t, func() bool { return w.Dropped() == dropped })
		if err := w.Err(); err == nil {
			t.Error("no error without a reader")
		}
		reader := openReader(t, path)
		clock.set(clock.now().Add(reopenDelay))
		w.Publish(failure(1))
		written++
		waitWritten(t, w, written)
		if err := w.Err(); err != nil {
			t.Errorf("error with a reader: %v", err)
		}
		if line, err := bufio.NewReader(reader).ReadString('\n'); err != nil || len(line) != 130 {
			t.Errorf("read %q, %v", line, err)
		}
		_ = reader.Close()
	}
	if err := w.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// TestFIFONotRotated: moving a FIFO away would cut its reader off.
func TestFIFONotRotated(t *testing.T) {
	path := newFIFO(t)
	reader := openReader(t, path)
	w, err := Open(Config{Path: path, MaxSize: 150, MaxFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		w.Publish(failure(i))
		waitWritten(t, w, uint64(i+1))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	n := 0
	sc := bufio.NewScanner(reader)
	for sc.Scan() {
		n++
	}
	if n != 10 {
		t.Errorf("the reader got %d records, want 10", n)
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Errorf("files %v, %v, want the FIFO alone", files, err)
	}
}

// TestStandardOutputNotRotated: /dev/stdout is a link to the output of the
// process. When that is a file, a rotation would rename the link.
func TestStandardOutputNotRotated(t *testing.T) {
	dir := t.TempDir()
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	path := filepath.Join(dir, "stdout")
	if err := os.Symlink(fmt.Sprintf("/dev/fd/%d", out.Fd()), path); err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = out
	t.Cleanup(func() { os.Stdout = orig })
	w, err := Open(Config{Path: path, MaxSize: 150, MaxFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		w.Publish(failure(i))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if lines := readLines(t, out.Name()); len(lines) != 5 {
		t.Errorf("%d records in the output, want 5", len(lines))
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Errorf("files %v, %v, want the output and the link", files, err)
	}
}

// TestShutdownBlockedOutput: with a reader that never reads, writes to a
// FIFO block; Shutdown still returns by its deadline, drops what was left
// and ends the writer goroutine (Codex re-review M9).
func TestShutdownBlockedOutput(t *testing.T) {
	path := newFIFO(t)
	openReader(t, path)
	w, err := Open(Config{Path: path, MaxSize: -1, Buffer: 8192})
	if err != nil {
		t.Fatal(err)
	}
	// About 650 kB of records: far more than a pipe and the buffer hold.
	for i := range 5000 {
		w.Publish(failure(i))
	}
	// The writer takes records until the pipe and its buffer are full, and
	// then blocks with the rest queued.
	waitFor(t, func() bool { return len(w.ch) < 5000 })
	time.Sleep(100 * time.Millisecond)
	if len(w.ch) == 0 {
		t.Fatal("the FIFO took every record; the test needs more")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = w.Shutdown(ctx)
	if d := time.Since(start); d > time.Second {
		t.Errorf("Shutdown took %v", d)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Shutdown = %v", err)
	}
	select {
	case <-w.done:
	default:
		t.Error("the writer goroutine is still running")
	}
	if w.Dropped() == 0 || w.Written()+w.Dropped() > 5000 {
		t.Errorf("written %d, dropped %d", w.Written(), w.Dropped())
	}
	// Later calls and publishes do not block either.
	if err := w.Shutdown(context.Background()); err != nil && !errors.Is(err, os.ErrClosed) {
		t.Logf("second Shutdown: %v", err)
	}
	w.Publish(failure(0))
}

// TestShutdownInTime: an output that keeps up is written in full.
func TestShutdownInTime(t *testing.T) {
	w, err := Open(Config{Path: filepath.Join(t.TempDir(), "results.jsonl")})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		w.Publish(failure(i))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := w.Shutdown(ctx); err != nil || w.Written() != 100 {
		t.Errorf("Shutdown = %v, written %d", err, w.Written())
	}
}
