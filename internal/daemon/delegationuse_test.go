package daemon

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/export/prom"
)

// TestDelegationUsePeriod: each client has its share of the budget and all
// have the whole, until a period after the end of the tests; the wait is the
// one until both have room.
func TestDelegationUsePeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := newDelegationUse(config.Delegation{MaxConcurrent: 10, BudgetPackets: 100, BudgetPacketsPerClient: 60, BudgetPeriod: time.Hour}, []string{"a", "b"})
		a, b := clientKey{clientListed, "a"}, clientKey{clientListed, "b"}
		run := func(k clientKey, n int) budgetRefusal {
			t.Helper()
			c, full, _ := u.take(k)
			if full != hasRoom {
				t.Fatalf("no place: %v", full)
			}
			r := u.charge(c, n)
			if r.full != hasRoom {
				u.refuse(k, c, 0, "budget")
				return r
			}
			time.Sleep(time.Minute)
			u.end(k, c, n, "completed", 1)
			return r
		}
		about := func(got, want time.Duration) bool { return got >= want && got <= want+4*time.Second }
		if r := run(a, 60); r.full != hasRoom {
			t.Fatalf("the share of a: %+v", r)
		}
		time.Sleep(10 * time.Minute)
		if r := run(a, 1); r.full != clientFull || r.left != 0 || r.never || r.usedBy != "" || !about(r.wait, 50*time.Minute) {
			t.Errorf("beyond the share of a: %+v", r)
		}
		if r := run(b, 40); r.full != hasRoom {
			t.Errorf("b, which a cannot shut out: %+v", r)
		}
		// b has 20 of its own left, and all have none until those of a are back.
		r := run(b, 20)
		if r.full != allFull || r.left != 0 || r.usedBy != "a: 60, b: 40" || !about(r.wait, 49*time.Minute) {
			t.Errorf("beyond the whole: %+v", r)
		}
		// 30 need those of b itself, which are back 11 minutes later.
		if r := run(b, 30); r.full != clientFull || r.left != 20 || !about(r.wait, time.Hour) {
			t.Errorf("beyond the share of b: %+v", r)
		}
		if r := run(b, 61); r.full != clientFull || !r.never || r.wait != 0 {
			t.Errorf("more than a whole share: %+v", r)
		}
		time.Sleep(r.wait)
		if running, left, _, _ := u.status(a); running != 0 || left != 60 {
			t.Errorf("a after the period: %d running, %d left", running, left)
		}
		if r := run(b, 20); r.full != hasRoom {
			t.Errorf("after the wait: %+v", r)
		}
	})
}

// TestDelegationUseWithoutShare: without a limit of its own a client has the
// total, and a refusal is about that.
func TestDelegationUseWithoutShare(t *testing.T) {
	u := newDelegationUse(config.Delegation{MaxConcurrent: 1, BudgetPackets: 100, BudgetPeriod: time.Hour}, nil)
	k := clientKey{clientUser, "uid:1"}
	c, full, _ := u.take(k)
	if full != hasRoom {
		t.Fatal(full)
	}
	if _, full, by := u.take(k); full != allFull || by != "uid:1: 1" {
		t.Errorf("second place: %v, used by %q", full, by)
	}
	u.charge(c, 70)
	if r := u.charge(c, 31); r.full != allFull || r.left != 30 || r.wait != 0 || r.never {
		t.Errorf("budget: %+v", r)
	}
	if r := u.charge(c, 101); r.full != allFull || !r.never {
		t.Errorf("more than the whole budget: %+v", r)
	}
}

// TestDelegationUseCountsWithoutShare: two clients finishing in one step
// regain the full budget together.
func TestDelegationUseCountsWithoutShare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := newDelegationUse(config.Delegation{MaxConcurrent: 4, BudgetPackets: 100, BudgetPeriod: time.Hour}, []string{"a", "b"})
		a, b := clientKey{clientListed, "a"}, clientKey{clientListed, "b"}
		ca, _, _ := u.take(a)
		cb, _, _ := u.take(b)
		u.charge(ca, 10)
		u.charge(cb, 30)
		u.end(a, ca, 10, "completed", 10)
		time.Sleep(time.Second) // less than a step of the period, 3.6s
		u.end(b, cb, 30, "completed", 30)
		time.Sleep(time.Hour + 3*time.Second) // both charges have expired
		cb, _, _ = u.take(b)
		if r := u.charge(cb, 100); r.full != hasRoom {
			t.Fatalf("the whole budget: %+v", r)
		}
		if s := u.stats(); s.BudgetRemaining != 0 || s.Clients["b"].BudgetUsed != 100 {
			t.Errorf("while it runs: %d left for all, %+v", s.BudgetRemaining, s.Clients["b"])
		}
		u.end(b, cb, 100, "completed", 100)
		time.Sleep(2 * time.Hour)
		if running, left, _, _ := u.status(b); running != 0 || left != 100 {
			t.Errorf("b after the period: %d running, %d left", running, left)
		}
		if s := u.stats(); s.BudgetRemaining != 100 || s.Clients["b"].BudgetUsed != 0 {
			t.Errorf("after the period: %d left for all, %+v", s.BudgetRemaining, s.Clients["b"])
		}
	})
}

// TestDelegationUseClients: clients with the same name from elsewhere are
// apart, and those that are not listed are bounded, forgotten when idle, and
// beyond that share one limit. The totals and the metrics count all of them.
func TestDelegationUseClients(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const places = 3 * maxClients
		u := newDelegationUse(config.Delegation{MaxConcurrent: places, MaxConcurrentPerClient: 2, BudgetPackets: places, BudgetPeriod: time.Hour}, []string{"uid:0"})
		take := func(k clientKey) (*clientUse, useLimit) { c, full, _ := u.take(k); return c, full }
		type place struct {
			k clientKey
			c *clientUse
		}
		var held []place
		hold := func(k clientKey) useLimit {
			c, full := take(k)
			if full == hasRoom {
				u.charge(c, 1)
				held = append(held, place{k, c})
			}
			return full
		}
		for _, kind := range []clientKind{clientListed, clientUser, clientAllowed, clientCertificate} {
			for n, want := range []useLimit{hasRoom, hasRoom, clientFull} {
				if got := hold(clientKey{kind, "uid:0"}); got != want {
					t.Errorf("kind %d, test %d: %v, want %v", kind, n+1, got, want)
				}
			}
		}
		for i := range maxClients - 3 {
			if full := hold(clientKey{clientCertificate, fmt.Sprint(i)}); full != hasRoom {
				t.Fatalf("client %d: %v", i, full)
			}
		}
		// Three clients more have two places together, and a listed one its own.
		got := []useLimit{hold(clientKey{clientUser, "x"}), hold(clientKey{clientUser, "y"}), hold(clientKey{clientUser, "z"})}
		if fmt.Sprint(got) != fmt.Sprint([]useLimit{hasRoom, hasRoom, clientFull}) {
			t.Errorf("clients beyond the most: %v", got)
		}
		if running, _, _, _ := u.status(clientKey{clientUser, "z"}); running != 2 {
			t.Errorf("a client that shares is told %d running tests", running)
		}
		if len(u.clients) != maxClients+2 {
			t.Errorf("%d clients kept", len(u.clients))
		}
		s := u.stats()
		want := map[string]prom.DelegationClientStats{"uid:0": {Running: 2, BudgetUsed: 2}, otherClients: {Running: len(held) - 2, BudgetUsed: len(held) - 2}}
		if s.Running != len(held) || s.BudgetRemaining != places-len(held) || fmt.Sprint(s.Clients) != fmt.Sprint(want) {
			t.Errorf("stats = %+v, want %d running and %v", s, len(held), want)
		}

		for _, p := range held {
			u.end(p.k, p.c, 1, "stopped", 1)
		}
		// What they used counts, so they are kept; after a period they go.
		if full := hold(clientKey{clientUser, "new"}); full != hasRoom || len(u.clients) != maxClients+2 {
			t.Errorf("%v, %d clients kept", full, len(u.clients))
		}
		time.Sleep(2 * time.Hour)
		if full := hold(clientKey{clientUser, "newer"}); full != hasRoom || u.others != 1 || len(u.clients) != 3 {
			t.Errorf("%v, %d of %d clients kept", full, u.others, len(u.clients))
		}
		if s := u.stats(); s.Running != 2 || s.BudgetRemaining != places-2 {
			t.Errorf("stats = %+v", s)
		}
	})
}

// TestDelegationUseConcurrent: however the tests of several clients overlap,
// no limit is exceeded for a moment, and nothing is left when they are over.
func TestDelegationUseConcurrent(t *testing.T) {
	limits := config.Delegation{MaxConcurrent: 5, MaxConcurrentPerClient: 2, BudgetPackets: 1000, BudgetPacketsPerClient: 300, BudgetPeriod: 24 * time.Hour}
	u := newDelegationUse(limits, []string{"a", "b", "c", "d"})
	var all atomic.Int64
	var charged [4]atomic.Int64
	var running [4]atomic.Int64
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			i := g % 4
			k := clientKey{clientListed, string(rune('a' + i))}
			for n := range 500 {
				c, full, _ := u.take(k)
				if full != hasRoom {
					continue
				}
				if a, r := all.Add(1), running[i].Add(1); a > 5 || r > 2 {
					t.Errorf("%d tests at once, %d of one client", a, r)
				}
				packets, started := n%7+1, false
				if n%3 != 0 {
					started = u.charge(c, packets).full == hasRoom
				}
				all.Add(-1)
				running[i].Add(-1)
				switch {
				case started && n%5 == 0:
					u.refuse(k, c, packets, "concurrency") // by daemon.limits
				case started:
					charged[i].Add(int64(packets))
					u.end(k, c, packets, "completed", 0)
				default:
					u.refuse(k, c, 0, "budget")
				}
			}
		})
	}
	wg.Wait()
	sum := int64(0)
	for i := range charged {
		n := charged[i].Load()
		sum += n
		_, left, _, _ := u.status(clientKey{clientListed, string(rune('a' + i))})
		if n > 300 || int64(left) != 300-n {
			t.Errorf("client %d was charged %d and has %d left", i, n, left)
		}
	}
	if s := u.stats(); sum > 1000 || s.Running != 0 || int64(s.BudgetRemaining) != 1000-sum {
		t.Errorf("%d charged, stats %+v", sum, s)
	}
}

// The total and every client must release the same packets on the same tick.
func TestDelegationUseExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := newDelegationUse(config.Delegation{MaxConcurrent: 2, BudgetPackets: 20, BudgetPacketsPerClient: 10, BudgetPeriod: time.Hour}, []string{"a", "b"})
		for _, name := range []string{"a", "b"} {
			k := clientKey{clientListed, name}
			c, _, _ := u.take(k)
			u.charge(c, 10)
			u.end(k, c, 10, "completed", 10)
			time.Sleep(time.Second)
		}
		time.Sleep(time.Hour + 2*time.Second)
		s := u.stats()
		if got := s.Clients["a"].BudgetUsed + s.Clients["b"].BudgetUsed; got != 20-s.BudgetRemaining {
			t.Errorf("clients use %d packets but the total is %d", got, 20-s.BudgetRemaining)
		}
	})
}

func TestDelegationUseOverflow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := newDelegationUse(config.Delegation{MaxConcurrent: 1, MaxConcurrentPerClient: 1, BudgetPackets: 2 * maxClients, BudgetPacketsPerClient: 1, BudgetPeriod: time.Hour}, nil)
		for i := range maxClients {
			k := clientKey{clientUser, fmt.Sprint(i)}
			c, _, _ := u.take(k)
			u.charge(c, 1)
			u.end(k, c, 1, "completed", 1)
		}
		time.Sleep(time.Minute)
		k := clientKey{clientUser, "shared"}
		c, _, _ := u.take(k)
		u.charge(c, 1)
		if _, full, _ := u.take(k); full != clientFull {
			t.Errorf("both concurrency limits reached: got %v, want the client limit", full)
		}
		u.end(k, c, 1, "completed", 1)
		// The first clients' charges expire while the shared one still counts.
		time.Sleep(time.Hour - 30*time.Second)
		if _, left, _, total := u.status(k); left != 0 || total != 2*maxClients-1 {
			t.Errorf("packets left: client %d, all %d", left, total)
		}
		c, _, _ = u.take(k)
		if r := u.charge(c, 1); r.full != clientFull {
			t.Fatalf("shared charge forgotten when a place became free: %+v", r)
		}
		u.refuse(k, c, 0, "client_budget")
		time.Sleep(time.Minute)
		if _, left, _, total := u.status(k); left != 1 || total != 2*maxClients {
			t.Errorf("after expiry: client %d, all %d", left, total)
		}
	})
}

func TestDelegationUseLeaders(t *testing.T) {
	u := newDelegationUse(config.Delegation{MaxConcurrent: 10}, nil)
	for _, name := range []string{"z", "a", "b", "f", "e", "d", "c", "z", "b", "z"} {
		u.take(clientKey{clientUser, name})
	}
	if _, full, by := u.take(clientKey{clientUser, "new"}); full != allFull || by != "z: 3, b: 2, a: 1, c: 1, d: 1" {
		t.Errorf("full = %v, used by %q", full, by)
	}
}

func BenchmarkDelegationRefusal(b *testing.B) {
	u := newDelegationUse(config.Delegation{MaxConcurrent: maxClients, BudgetPackets: maxClients, BudgetPeriod: time.Hour}, nil)
	for i := range maxClients {
		u.take(clientKey{clientUser, fmt.Sprint(i)})
	}
	k := clientKey{clientUser, "extra"}
	b.ReportAllocs()
	for b.Loop() {
		u.take(k)
	}
}

func TestDelegationUseOverflowBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := newDelegationUse(config.Delegation{MaxConcurrent: 1, BudgetPackets: 3 * maxClients, BudgetPeriod: time.Hour}, []string{"listed"})
		for i := range 2*maxClients + 10 {
			k := clientKey{clientUser, fmt.Sprint(i)}
			c, _, _ := u.take(k)
			u.charge(c, 1)
			u.end(k, c, 1, "completed", 1)
		}
		if len(u.overflow) != maxClients {
			t.Errorf("remembered %d shared clients", len(u.overflow))
		}
		if _, left, _, _ := u.status(clientKey{clientListed, "listed"}); left != 3*maxClients {
			t.Errorf("listed client has %d packets left", left)
		}
		time.Sleep(2 * time.Hour)
		c, _, _ := u.take(clientKey{clientUser, "new"})
		if c == u.clients[overflowKey] || len(u.overflow) != 0 {
			t.Error("still sharing after the last charge expired")
		}
	})
}
