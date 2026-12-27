//declscope:namespace accumulator // it tests the accumulator, with its helpers

package stats

import (
	"cmp"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// simulatedReply is a reply of a simulated path.
type simulatedReply struct {
	rec  PacketRecord
	lost bool // on the way back
}

// simulate sends n packets from sequence number first on, a millisecond
// apart, over a path that loses, duplicates and reorders in both directions,
// to a reflector that numbers from base on. It returns the replies in the
// order in which they arrive, the lost ones included.
func simulate(rnd *rand.Rand, first, base uint32, n int) []simulatedReply {
	chance := func(p float64) bool { return rnd.Float64() < p }
	delay := func() time.Duration { return time.Millisecond + time.Duration(rnd.ExpFloat64()*float64(ms(1.5))) }
	loss, dup := rnd.Float64()*0.2, rnd.Float64()*0.2
	if chance(0.3) {
		loss = 0
	}
	var requests []PacketRecord
	for i := range n {
		t1 := t0.Add(time.Duration(i) * time.Millisecond)
		for range 1 + rnd.IntN(3)*rnd.IntN(2) {
			if !chance(loss) {
				requests = append(requests, PacketRecord{SenderSeq: first + uint32(i), T1: t1, T2: t1.Add(delay())})
			}
			if !chance(dup) {
				break
			}
		}
	}
	slices.SortStableFunc(requests, func(a, b PacketRecord) int { return a.T2.Compare(b.T2) })
	var replies []simulatedReply
	for i, r := range requests {
		r.ReflectorSeq = base + uint32(i)
		r.T3 = r.T2.Add(time.Duration(rnd.IntN(1000)))
		r.SenderClock, r.ReflectorClock = synced, synced
		for {
			r.T4 = r.T3.Add(delay())
			replies = append(replies, simulatedReply{r, chance(loss)})
			if !chance(dup) {
				break
			}
		}
	}
	slices.SortStableFunc(replies, func(a, b simulatedReply) int { return a.rec.T4.Compare(b.rec.T4) })
	return replies
}

// referenceDistribution is Distribution by its definitions: everything is
// kept, and sorted.
func referenceDistribution(values []time.Duration) Distribution {
	if len(values) == 0 {
		return Distribution{}
	}
	x := slices.Clone(values)
	slices.Sort(x)
	n := float64(len(x))
	var sum, squares float64
	for _, v := range x {
		sum += float64(v)
	}
	for _, v := range x {
		squares += (float64(v) - sum/n) * (float64(v) - sum/n)
	}
	quantile := func(p float64) time.Duration {
		h := p * (n - 1)
		lo, hi := x[int(h)], x[int(math.Ceil(h))]
		return lo + time.Duration(math.Round((h-math.Floor(h))*float64(hi-lo)))
	}
	d := Distribution{
		Count: uint64(len(x)), Samples: len(x), Min: x[0], Max: x[len(x)-1], Mean: time.Duration(math.Round(sum / n)),
		Median: quantile(0.5), P90: quantile(0.9), P95: quantile(0.95), P99: quantile(0.99), P999: quantile(0.999),
	}
	if len(x) > 1 {
		d.StdDev = time.Duration(math.Round(math.Sqrt(squares / (n - 1))))
	}
	return d
}

// sameDistribution allows the moments the rounding of the last bit.
func sameDistribution(a, b Distribution) bool {
	near := func(x, y time.Duration) bool { return x-y <= 1 && y-x <= 1 }
	ok := near(a.Mean, b.Mean) && near(a.StdDev, b.StdDev)
	a.Mean, a.StdDev = b.Mean, b.StdDev
	return ok && a == b
}

// TestAgainstReference compares runs over random paths with a computation
// from the definitions of SPEC §7.2 and §7.3 that has all replies at hand.
func TestAgainstReference(t *testing.T) {
	splits, bases := 0, 0
	for seed := range uint64(400) {
		rnd := rand.New(rand.NewPCG(seed, 11))
		// Sender numbers wrap in some runs, reflector numbers in none.
		first, base, n := uint32(rnd.IntN(200))-100, uint32(rnd.IntN(3))*50, 1+rnd.IntN(120)
		replies := simulate(rnd, first, base, n)
		timeout := []time.Duration{ms(6), ms(60)}[rnd.IntN(2)] // some replies are late, or hardly any

		a := NewAccumulator(Config{Timeout: timeout})
		a.SetReflectorBase(base)
		var lost []Lost
		sent := 0
		send := func(until time.Time) {
			for ; sent < n; sent++ {
				t1 := t0.Add(time.Duration(sent) * time.Millisecond)
				if t1.After(until) {
					return
				}
				a.Sent(first+uint32(sent), t1)
			}
		}
		// The reference: the first reply of each packet within the timeout.
		accepted := make(map[uint32]PacketRecord)
		seen := make(map[[2]uint32]bool)
		var arrival []PacketRecord
		var received, dupForward, dupReverse, discarded, reordered, reorderedReverse uint64
		rMax := int64(base) - 1
		for _, r := range replies {
			if r.lost {
				continue
			}
			send(r.rec.T4)
			a.Add(r.rec)
			if rnd.IntN(4) == 0 {
				lost = a.Expire(r.rec.T4, lost)
			}
			key := [2]uint32{r.rec.SenderSeq, r.rec.ReflectorSeq}
			_, again := accepted[r.rec.SenderSeq]
			switch {
			case r.rec.T4.Sub(r.rec.T1) > timeout:
				discarded++
				continue
			case again && seen[key]:
				dupReverse++
				continue
			case again:
				dupForward++
			default:
				// RFC 4737 §3.3: reordered if a larger number came before.
				isAfter := func(p PacketRecord) bool { return p.SenderSeq-first > r.rec.SenderSeq-first }
				if slices.ContainsFunc(arrival, isAfter) {
					reordered++
				}
				if slices.ContainsFunc(arrival, func(p PacketRecord) bool { return p.ReflectorSeq > r.rec.ReflectorSeq }) {
					reorderedReverse++
				}
				received++
				accepted[r.rec.SenderSeq] = r.rec
				arrival = append(arrival, r.rec)
			}
			seen[key] = true
			rMax = max(rMax, int64(r.rec.ReflectorSeq))
		}
		send(t0.Add(time.Hour))
		lost = a.Expire(t0.Add(time.Hour), lost)
		s := a.Summary()

		if s.Sent != uint64(n) || s.Received != received || s.Lost != uint64(n)-received || uint64(len(lost)) != s.Lost || s.Pending != 0 ||
			s.DupForward != dupForward || s.DupReverse != dupReverse || s.Late+s.Stray != discarded {
			t.Fatalf("seed %d: received %d, duplicates %d and %d, discarded %d, but %+v", seed, received, dupForward, dupReverse, discarded, s)
		}
		if s.Reordered != reordered || s.ReorderedReverse != reorderedReverse {
			t.Fatalf("seed %d: reordered %d and %d, want %d and %d", seed, s.Reordered, s.ReorderedReverse, reordered, reorderedReverse)
		}
		if !slices.IsSortedFunc(lost, func(a, b Lost) int { return cmp.Compare(a.Seq-first, b.Seq-first) }) {
			t.Fatalf("seed %d: lost out of order: %v", seed, lost)
		}

		delays := func(of func(PacketRecord) time.Duration) (all, variation []time.Duration) {
			for i := range uint32(n) {
				r, ok := accepted[first+i]
				if !ok {
					continue
				}
				all = append(all, of(r))
				if p, ok := accepted[first+i-1]; ok && i > 0 {
					variation = append(variation, max(of(r)-of(p), of(p)-of(r)))
				}
			}
			return all, variation
		}
		rtt := func(r PacketRecord) time.Duration { return r.T4.Sub(r.T1) - r.T3.Sub(r.T2) }
		for _, m := range []struct {
			name           string
			of             func(PacketRecord) time.Duration
			got, variation Distribution
		}{
			{"rtt", rtt, s.RTT, s.Jitter.IPDVRTT},
			{"forward", func(r PacketRecord) time.Duration { return r.T2.Sub(r.T1) }, s.Forward, s.Jitter.IPDVForward},
			{"reverse", func(r PacketRecord) time.Duration { return r.T4.Sub(r.T3) }, s.Reverse, s.Jitter.IPDVReverse},
		} {
			all, variation := delays(m.of)
			if want := referenceDistribution(all); !sameDistribution(m.got, want) {
				t.Fatalf("seed %d: %s\n got %+v\nwant %+v", seed, m.name, m.got, want)
			}
			if want := referenceDistribution(variation); !sameDistribution(m.variation, want) {
				t.Fatalf("seed %d: ipdv of %s\n got %+v\nwant %+v", seed, m.name, m.variation, want)
			}
		}

		// Where the direction of loss is told, it is the true one, but for
		// what rule 4 of SPEC §7.2 says: reflections after R_max count as
		// lost forward, and copies made forward and lost back do not count
		// as copies.
		if s.LossSplitValid {
			splits++
			if want := uint64(rMax-int64(base)+1) - dupForward; s.LostForward != uint64(n)-want || s.LostReverse != want-received {
				t.Fatalf("seed %d: lost %d forward and %d back, reflected %d", seed, s.LostForward, s.LostReverse, want)
			}
		}
		// The end of the window is the true one too. (Only a copy made
		// forward after R_max and lost on its way back could hide; no run
		// here has one with no packet lost.)
		next := base
		for _, r := range replies {
			next = max(next, r.rec.ReflectorSeq+1)
		}
		if got, ok := a.NextReflectorBase(); ok {
			bases++
			if got != next {
				t.Fatalf("seed %d: next reflector number %d, want %d", seed, got, next)
			}
		}
	}
	if splits < 50 || bases < 20 {
		t.Errorf("only %d runs told the direction of loss, and %d the next number", splits, bases)
	}
}
