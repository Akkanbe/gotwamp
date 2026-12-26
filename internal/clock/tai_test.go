//declscope:namespace clock

package clock

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestParseTAI(t *testing.T) {
	for in, want := range map[string]TAI{
		"":     {},
		"auto": {},
		"0s":   {set: true},
		"0":    {set: true},
		"37s":  {offset: 37 * time.Second, set: true},
		"100s": {offset: 100 * time.Second, set: true},
	} {
		if got, err := ParseTAI(in); err != nil || got != want {
			t.Errorf("ParseTAI(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"37", "-1s", "101s", "36500ms", "kernel"} {
		if got, err := ParseTAI(in); err == nil {
			t.Errorf("ParseTAI(%q) = %+v, want an error", in, got)
		}
	}
}

func checkTAI(t *testing.T, m *Monitor, want time.Duration, wantKnown bool) {
	t.Helper()
	if got, known := m.TAIOffset(); got != want || known != wantKnown {
		t.Errorf("TAIOffset() = %v, %v; want %v, %v", got, known, want, wantKnown)
	}
}

// TestMonitorTAIOffset: the kernel's offset follows its reads, 0 means
// unknown, and a change is logged.
func TestMonitorTAIOffset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &fakeSource{}
		src.set(true, time.Millisecond, nil)
		var logs bytes.Buffer
		m := newMonitor(Config{Logger: slog.New(slog.NewTextHandler(&logs, nil))}, src)
		checkTAI(t, m, 0, false) // not started
		m.Start(t.Context())
		checkTAI(t, m, 0, false)
		src.setTAI(37 * time.Second)
		time.Sleep(time.Second)
		synctest.Wait()
		checkTAI(t, m, 37*time.Second, true)
		if !strings.Contains(logs.String(), "tai_offset=37s") {
			t.Errorf("the change is not logged:\n%s", logs.String())
		}
		src.set(true, time.Millisecond, errors.New("boom"))
		time.Sleep(time.Second)
		synctest.Wait()
		checkTAI(t, m, 0, false)
	})
}

// TestMonitorTAIOverride: a configured offset wins, and 0s is an offset, not
// "unknown".
func TestMonitorTAIOverride(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &fakeSource{}
		src.setTAI(36 * time.Second)
		for in, want := range map[string]time.Duration{"37s": 37 * time.Second, "0s": 0} {
			tai, err := ParseTAI(in)
			if err != nil {
				t.Fatal(err)
			}
			m := newMonitor(Config{TAI: tai}, src)
			m.Start(t.Context())
			checkTAI(t, m, want, true)
		}
	})
}
