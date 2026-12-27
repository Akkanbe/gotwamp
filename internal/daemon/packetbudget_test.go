package daemon

import (
	"math/rand/v2"
	"testing"
	"time"
)

// TestPacketBudget: a test is charged in full until a period after its end,
// and the wait for room is the one to the ends that make it.
func TestPacketBudget(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	b := packetBudget{limit: 100, period: time.Hour}
	if !b.charge(60, now) || b.charge(41, now) || b.remaining(now) != 40 {
		t.Fatalf("remaining %d after 60 of 100", b.remaining(now))
	}
	if w := b.wait(50, now); w != 0 {
		t.Errorf("wait = %v while the test that takes the budget is running", w)
	}
	now = now.Add(10 * time.Minute)
	b.end(60, now)
	now = now.Add(time.Minute)
	if !b.charge(40, now) {
		t.Fatal("the last 40 were refused")
	}
	b.giveBack(40)
	if got := b.remaining(now); got != 40 {
		t.Errorf("remaining %d after giving back", got)
	}
	w := b.wait(41, now)
	if w < 59*time.Minute || w > 59*time.Minute+5*time.Second {
		t.Errorf("wait = %v, want 59m and up to a thousandth of the period", w)
	}
	if b.charge(41, now.Add(w-time.Nanosecond)) || !b.charge(41, now.Add(w)) {
		t.Error("the wait is not when there is room")
	}
	if b.wait(101, now) != 0 {
		t.Error("a wait for more than the whole budget")
	}
}

// TestPacketBudgetWindow: whatever the lengths and ends of the tests, the
// packets of the tests that were running at some time within a period never
// exceed the limit, and the memory stays bounded.
func TestPacketBudgetWindow(t *testing.T) {
	type run struct {
		n          int
		begin, end time.Time
	}
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a test
	b := packetBudget{limit: 1000, period: time.Hour}
	now := time.Unix(1_800_000_000, 0)
	var done, live []run
	for range 20_000 {
		now = now.Add(time.Duration(rnd.Int64N(int64(20 * time.Second))))
		if len(live) > 0 && rnd.IntN(2) == 0 {
			r := live[0]
			live = live[1:]
			r.end = now
			b.end(r.n, now)
			done = append(done, r)
		} else if n := 1 + rnd.IntN(20); b.charge(n, now) {
			live = append(live, run{n: n, begin: now})
		}
		sum := 0
		for _, r := range live {
			sum += r.n
		}
		for i := len(done) - 1; i >= 0 && now.Sub(done[i].end) < b.period; i-- {
			sum += done[i].n
		}
		if sum > b.limit {
			t.Fatalf("%d packets within a period, the limit is %d", sum, b.limit)
		}
		if len(b.ended) > budgetSteps+1 {
			t.Fatalf("remembers %d ends", len(b.ended))
		}
	}
	if len(done) < 1000 {
		t.Errorf("only %d tests ran", len(done))
	}
}

// TestPacketBudgetBeyondLimit: a budget that take charged beyond its limit has
// nothing left, and the wait for room covers what is beyond it too.
func TestPacketBudgetBeyondLimit(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	b := packetBudget{limit: 100, period: time.Hour}
	b.take(130)
	if got := b.remaining(now); got != 0 {
		t.Errorf("%d remaining", got)
	}
	b.end(50, now)
	later := now.Add(time.Minute)
	b.end(80, later)
	// The first end leaves 100-80 packets, too few.
	if w, want := b.wait(40, later), b.period+b.period/budgetSteps; w != want {
		t.Errorf("wait = %v, want %v", w, want)
	}
	if b.used(later.Add(2*time.Hour)) != 0 || b.remaining(later.Add(2*time.Hour)) != 100 {
		t.Error("not empty after a period")
	}
}

// BenchmarkPacketBudget: a charge with a period full of ends.
func BenchmarkPacketBudget(b *testing.B) {
	now := time.Unix(1_800_000_000, 0)
	p := packetBudget{limit: 1 << 30, period: time.Hour}
	for i := range budgetSteps - 10 {
		p.take(1)
		p.end(1, now.Add(time.Duration(i)*p.period/budgetSteps*101/100))
	}
	now = p.ended[len(p.ended)-1].at
	b.ReportAllocs()
	for b.Loop() {
		if !p.charge(1, now) {
			b.Fatal("no room")
		}
		p.giveBack(1)
	}
}
