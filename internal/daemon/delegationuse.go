package daemon

import (
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/export/prom"
)

// clientKey tells whose use of daemon.delegation a test counts for. All
// callers with the same key share (SPEC §9.5).
//
//declscope:shared // access.go finds it for a caller
type clientKey struct {
	kind clientKind
	// name is the entry of the list, the name of the certificate or the user.
	name string
}

// clientKind is where the name of a client is from, so that the same name
// from elsewhere is another client.
type clientKind int

const (
	// clientListed is an entry of delegated_names. The configuration bounds
	// their number, so each is always kept apart, and has metrics of its own.
	//
	//declscope:shared // access.go
	clientListed clientKind = iota + 1
	// clientAllowed is an entry of allowed_names.
	//
	//declscope:shared // access.go
	clientAllowed
	// clientCertificate is the name of a certificate, without lists.
	//
	//declscope:shared // access.go
	clientCertificate
	// clientUser is a user over the Unix domain socket.
	//
	//declscope:shared // access.go
	clientUser
	// clientOverflow is all those beyond maxClients.
	clientOverflow
)

// maxClients is how many clients that are not listed are kept apart.
const maxClients = 1024

// otherClients is the label of the clients that are not listed.
const otherClients = "(other)"

// delegationUse is what delegated tests use: the places of max_concurrent and
// the packets of the budget, by client and of all together. Each method takes
// from both or from neither, or gives back to both, in one step.
//
//declscope:shared // delegation.go holds the tests within it
type delegationUse struct {
	limits config.Delegation

	mu      sync.Mutex
	all     clientUse
	clients map[clientKey]*clientUse
	// others is how many of clients are not listed.
	others int
	// overflow remembers who shares the extra entry until its use expires.
	// Once it fills, all newcomers share until then.
	overflow map[clientKey]struct{}
	// tests and refusals are counters by outcome and by reason, sent is one
	// of packets, and counters has refusals and packets by label.
	tests, refusals map[string]uint64
	sent            uint64
	counters        map[string]*clientCounters
}

// clientUse is what one client uses, or all together.
//
//declscope:shared // delegation.go holds that of a test's client
type clientUse struct {
	//declscope:private
	running int
	//declscope:private
	budget packetBudget
}

type clientCounters struct{ refused, sent uint64 }

// newDelegationUse returns the use of a daemon that starts, with the clients
// named listed.
//
//declscope:shared // newDelegation
func newDelegationUse(c config.Delegation, listed []string) *delegationUse {
	u := &delegationUse{
		limits: c, clients: map[clientKey]*clientUse{}, tests: map[string]uint64{}, refusals: map[string]uint64{},
		counters: map[string]*clientCounters{otherClients: {}},
	}
	u.all.budget = packetBudget{limit: c.BudgetPackets, period: c.BudgetPeriod}
	for _, name := range listed {
		u.counters[name] = &clientCounters{}
	}
	for _, r := range refusalReasons {
		u.refusals[r] = 0
	}
	for _, o := range testOutcomes {
		u.tests[o] = 0
	}
	return u
}

// clientLimits returns the tests at once and the budget of one client: its
// own limits, or those of all.
//
//declscope:shared // delegation.go tells them to the client
func (u *delegationUse) clientLimits() (tests, packets int) {
	tests, packets = u.limits.MaxConcurrent, u.limits.BudgetPackets
	if n := u.limits.MaxConcurrentPerClient; n > 0 {
		tests = n
	}
	if n := u.limits.BudgetPacketsPerClient; n > 0 {
		packets = n
	}
	return tests, packets
}

// useLimit is the limit that has no room for a test.
//
//declscope:shared // delegation.go refuses the test
type useLimit int

const (
	// hasRoom is no limit.
	//
	//declscope:shared // delegation.go
	hasRoom useLimit = iota
	// clientFull is the limit of the client alone.
	//
	//declscope:shared // delegation.go
	clientFull
	// allFull is the limit of all clients together.
	//
	//declscope:shared(test) // the tests of the accounting tell the limits apart
	allFull
)

var overflowKey = clientKey{kind: clientOverflow, name: otherClients}

// account returns the key under which k's use counts. A client that has
// used the shared entry keeps it even when an individual slot becomes free.
// The caller holds the lock.
func (u *delegationUse) account(k clientKey, now time.Time) clientKey {
	if k.kind == clientListed || u.clients[k] != nil {
		return k
	}
	if shared := u.clients[overflowKey]; shared != nil {
		if shared.running == 0 && shared.budget.used(now) == 0 {
			clear(u.overflow)
		} else if _, ok := u.overflow[k]; ok || len(u.overflow) >= maxClients {
			return overflowKey
		}
	}
	if u.others >= maxClients {
		maps.DeleteFunc(u.clients, func(k clientKey, c *clientUse) bool {
			gone := k.kind != clientListed && k.kind != clientOverflow && c.running == 0 && c.budget.used(now) == 0
			if gone {
				u.others--
			}
			return gone
		})
		if u.others >= maxClients {
			return overflowKey
		}
	}
	return k
}

// take takes a place for a test of k, or tells which limit has none; usedBy
// then has the clients with the most places if it is that of all.
//
//declscope:shared // delegation.go admits a test with it
func (u *delegationUse) take(k clientKey) (c *clientUse, full useLimit, usedBy string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	key := u.account(k, time.Now())
	c = u.clients[key]
	if n := u.limits.MaxConcurrentPerClient; n > 0 && c != nil && c.running >= n {
		return nil, clientFull, ""
	}
	if u.all.running >= u.limits.MaxConcurrent {
		return nil, allFull, u.most(func(c *clientUse) int { return c.running })
	}
	if c == nil {
		_, packets := u.clientLimits()
		c = &clientUse{budget: packetBudget{limit: packets, period: u.limits.BudgetPeriod}}
		u.clients[key] = c
		if key == overflowKey {
			u.overflow = make(map[clientKey]struct{})
		} else if key.kind != clientListed {
			u.others++
		}
	}
	if key == overflowKey && len(u.overflow) < maxClients {
		u.overflow[k] = struct{}{}
	}
	c.running++
	u.all.running++
	return c, hasRoom, ""
}

// budgetRefusal tells why packets were not charged.
//
//declscope:shared // delegation.go refuses the test
type budgetRefusal struct {
	// full is the limit that has no room.
	full useLimit
	// left is what is left of it.
	left int
	// wait is how long it takes until both have room, 0 if that is not known.
	wait time.Duration
	// never is set where the test is larger than a whole budget.
	never bool
	// usedBy are the clients with the most packets, if full is that of all.
	usedBy string
}

// charge takes n packets for a test of c, or tells why it cannot.
//
//declscope:shared // delegation.go admits a test with it
func (u *delegationUse) charge(c *clientUse, n int) budgetRefusal {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	own, all := c.budget.remaining(now), u.all.budget.remaining(now)
	r := budgetRefusal{never: n > min(c.budget.limit, u.all.budget.limit)}
	switch {
	case n > own && u.limits.BudgetPacketsPerClient > 0:
		r.full, r.left = clientFull, own
	case n > all:
		r.full, r.left = allFull, all
		r.usedBy = u.most(func(c *clientUse) int { return c.budget.used(now) })
	default:
		c.budget.take(n)
		u.all.budget.charge(n, now)
		return r
	}
	known := true
	for _, b := range []*packetBudget{&c.budget, &u.all.budget} {
		if n > b.remaining(now) {
			w := b.wait(n, now)
			known = known && w > 0
			r.wait = max(r.wait, w)
		}
	}
	if !known {
		r.wait = 0
	}
	return r
}

// most lists the clients that use the most, up to 5, with their use.
func (u *delegationUse) most(use func(*clientUse) int) string {
	type entry struct {
		name string
		used int
	}
	// Keep only the five leaders while holding the accounting lock.
	// Equal counts are ordered by name for a stable audit record.
	var top [5]entry
	for k, c := range u.clients {
		n := use(c)
		if n == 0 {
			continue
		}
		for i, e := range top {
			if n > e.used || n == e.used && k.name < e.name {
				copy(top[i+1:], top[i:])
				top[i] = entry{k.name, n}
				break
			}
		}
	}
	text := make([]string, 0, len(top))
	for _, e := range top {
		if e.used == 0 {
			break
		}
		text = append(text, fmt.Sprintf("%s: %d", auditText(e.name), e.used))
	}
	return strings.Join(text, ", ")
}

// refuse counts the refusal of a test of k, and gives back the place of c, if
// it has one, and the packets it was charged.
//
//declscope:shared // delegation.go
func (u *delegationUse) refuse(k clientKey, c *clientUse, charged int, reason string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if c != nil {
		for _, e := range []*clientUse{c, &u.all} {
			e.running--
			e.budget.giveBack(charged)
		}
	}
	u.refusals[reason]++
	u.counters[u.label(k)].refused++
}

// end counts a test of k that ended, and frees its place of c. What it was
// charged counts for a period more.
//
//declscope:shared // delegation.go
func (u *delegationUse) end(k clientKey, c *clientUse, charged int, outcome string, sent uint64) (ownLeft, allLeft int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	c.running--
	u.all.running--
	at := u.all.budget.end(charged, now)
	c.budget.endAt(charged, at)
	u.tests[outcome]++
	u.sent += sent
	u.counters[u.label(k)].sent += sent
	return c.budget.remaining(now), u.all.budget.remaining(now)
}

// status reads the client and the total at one instant, so that a test
// cannot start, end or expire between the two readings.
//
//declscope:shared // delegation.go tells the client
func (u *delegationUse) status(k clientKey) (running, left, allRunning, allLeft int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	c := u.clients[u.account(k, now)]
	if c == nil {
		_, left = u.clientLimits()
	} else {
		running, left = c.running, c.budget.remaining(now)
	}
	return running, left, u.all.running, u.all.budget.remaining(now)
}

// label is the client in the metrics.
func (u *delegationUse) label(k clientKey) string {
	if k.kind == clientListed && u.counters[k.name] != nil {
		return k.name
	}
	return otherClients
}

// stats returns what the Prometheus exporter reports.
//
//declscope:shared // delegation.go
func (u *delegationUse) stats() prom.DelegationStats {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	s := prom.DelegationStats{
		Tests: maps.Clone(u.tests), Refused: maps.Clone(u.refusals), Running: u.all.running, PacketsSent: u.sent,
		BudgetRemaining: u.all.budget.remaining(now), Clients: map[string]prom.DelegationClientStats{},
	}
	for name, c := range u.counters {
		s.Clients[name] = prom.DelegationClientStats{Refused: c.refused, PacketsSent: c.sent}
	}
	for k, c := range u.clients {
		cs := s.Clients[u.label(k)]
		cs.Running += c.running
		cs.BudgetUsed += c.budget.used(now)
		s.Clients[u.label(k)] = cs
	}
	return s
}
