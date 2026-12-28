package store

import "testing"

type countSink struct{ n int }

func (c *countSink) Publish(Event) { c.n++ }

func TestFanout(t *testing.T) {
	a, b := &countSink{}, &countSink{}
	f := Fanout{a, b}
	f.Publish(Event{})
	f.Publish(Event{})
	if a.n != 2 || b.n != 2 {
		t.Errorf("sinks got %d and %d events", a.n, b.n)
	}
}

func TestSameSeries(t *testing.T) {
	info := func() *SessionInfo {
		return &SessionInfo{Name: "a", Target: "192.0.2.1", Mode: "light", Labels: map[string]string{"site": "tokyo"}}
	}
	for name, c := range map[string]struct {
		change func(*SessionInfo)
		want   bool
	}{
		"count":  {func(i *SessionInfo) { i.Count = 5 }, true},
		"name":   {func(i *SessionInfo) { i.Name = "b" }, false},
		"target": {func(i *SessionInfo) { i.Target = "192.0.2.2" }, false},
		"mode":   {func(i *SessionInfo) { i.Mode = "full" }, false},
		"labels": {func(i *SessionInfo) { i.Labels = map[string]string{"site": "osaka"} }, false},
	} {
		a, b := info(), info()
		c.change(b)
		if a.SameSeries(b) != c.want || b.SameSeries(a) != c.want || !b.SameSeries(b) {
			t.Errorf("another %s: SameSeries = %v, want %v", name, !c.want, c.want)
		}
	}
}

func TestEventKindString(t *testing.T) {
	for k, want := range map[EventKind]string{
		EventRunSummary:    "run_summary",
		EventWindowSummary: "window_summary",
		EventRunError:      "run_error",
		EventRunSkipped:    "run_skipped",
		EventPacket:        "packet",
		EventLost:          "lost",
		0:                  "unknown",
	} {
		if got := k.String(); got != want {
			t.Errorf("%d: %q, want %q", k, got, want)
		}
	}
}
