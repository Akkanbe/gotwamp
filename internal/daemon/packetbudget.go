package daemon

import "time"

// packetBudget is the most packets that delegated tests may send within any
// period of time. A test is charged with all of its packets when it starts,
// and what it is charged with counts until a period after its end: at any
// moment, the packets of the period before were sent by tests that still
// count, however the starts and ends of the tests fall.
//
//declscope:shared // delegationuse.go charges the tests; it holds the lock
type packetBudget struct {
	limit  int
	period time.Duration
	// running are the packets of the tests that have not ended.
	//
	//declscope:private
	running int
	// ended are those of the tests that have, oldest first.
	//
	//declscope:private
	ended []endedPackets
	// endedSum is the sum of ended.
	//
	//declscope:private
	endedSum int
}

// endedPackets are the packets of tests that ended at about the same time.
type endedPackets struct {
	packets int
	// at is when they ended, or a little later.
	at time.Time
}

// budgetSteps is how many parts a period has for the ends of tests, which
// limits what a packetBudget remembers. An end counts as that of its part.
const budgetSteps = 1000

// remaining returns how many packets a test that starts now may have: none
// also where take has charged more than the limit.
//
//declscope:shared // delegationuse.go reports it
func (b *packetBudget) remaining(now time.Time) int { return max(b.limit-b.used(now), 0) }

// used returns how many packets count now.
//
//declscope:shared // delegationuse.go reports it
func (b *packetBudget) used(now time.Time) int {
	for len(b.ended) > 0 && now.Sub(b.ended[0].at) >= b.period {
		b.endedSum -= b.ended[0].packets
		b.ended = b.ended[1:]
	}
	return b.running + b.endedSum
}

// charge takes n packets, or reports that they are not left.
//
//declscope:shared // delegationuse.go charges a test when it starts
func (b *packetBudget) charge(n int, now time.Time) bool {
	if n > b.remaining(now) {
		return false
	}
	b.take(n)
	return true
}

// take charges n packets, left or not: for a budget that only counts what is
// used, because another one bounds it.
//
//declscope:shared // delegationuse.go counts for a client what the total has room for
func (b *packetBudget) take(n int) { b.running += n }

// wait returns how long it takes until n packets are left if no other test
// starts, or 0 if that depends on the tests that are running.
//
//declscope:shared // delegationuse.go tells a client that is refused
func (b *packetBudget) wait(n int, now time.Time) time.Duration {
	left := b.limit - b.used(now)
	for _, e := range b.ended {
		if left += e.packets; left >= n {
			return e.at.Add(b.period).Sub(now)
		}
	}
	return 0
}

// giveBack returns the n packets of a test that never started.
//
//declscope:shared // delegationuse.go refuses tests after it charged them
func (b *packetBudget) giveBack(n int) { b.running -= n }

// end notes that a test charged with n packets has ended. It returns the
// end of the step so the client's charge can expire at the same instant.
//
//declscope:shared // delegationuse.go ends the tests
func (b *packetBudget) end(n int, now time.Time) time.Time {
	at := now.Add(b.period / budgetSteps)
	if last := len(b.ended) - 1; last >= 0 && !now.After(b.ended[last].at) {
		at = b.ended[last].at
	}
	b.endAt(n, at)
	return at
}

// endAt settles a charge in the step ending at at.
//
//declscope:shared // the client's budget follows the steps of the total
func (b *packetBudget) endAt(n int, at time.Time) {
	b.running -= n
	b.endedSum += n
	if last := len(b.ended) - 1; last >= 0 && at.Equal(b.ended[last].at) {
		b.ended[last].packets += n
		return
	}
	b.ended = append(b.ended, endedPackets{packets: n, at: at})
}
