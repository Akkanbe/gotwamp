package deviate

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

// one is a mean of 1 s.
const one = ntptime.Timestamp(1 << 32)

func newSource(t testing.TB, seed []byte) *Source {
	t.Helper()
	s, err := New(bytes.NewReader(seed))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestAppendixB checks the generator against the test vectors of RFC 4656
// Appendix B, which an implementation MUST reproduce exactly.
func TestAppendixB(t *testing.T) {
	file, err := os.ReadFile("../../../test/golden/exp-deviates.txt")
	if err != nil {
		t.Fatal(err)
	}
	vectors := 0
	for line := range strings.Lines(string(file)) {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "#" {
			continue
		}
		vectors++
		t.Run(f[0], func(t *testing.T) {
			t.Parallel()
			seed, err := hex.DecodeString(f[0])
			if err != nil {
				t.Fatal(err)
			}
			want, err := strconv.ParseUint(f[1], 16, 64)
			if err != nil {
				t.Fatal(err)
			}
			s := newSource(t, seed)
			var sum ntptime.Timestamp
			for range 1_000_000 {
				sum += s.Next(one)
			}
			if uint64(sum) != want {
				t.Errorf("sum %016x, want %016x", uint64(sum), want)
			}
		})
	}
	if vectors != 4 {
		t.Errorf("%d vectors, want the 4 of Appendix B", vectors)
	}
}

func TestNewShortSeed(t *testing.T) {
	if _, err := New(bytes.NewReader(make([]byte, 15))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}

// TestDistribution compares the empirical distribution of the deviates with
// 1 - e^-x. The seed is fixed, so the test is deterministic.
func TestDistribution(t *testing.T) {
	const n = 200_000
	const mean = 20 * time.Millisecond
	s := newSource(t, []byte("0123456789abcdef"))
	limits := []float64{0.1, 0.5, 1, 2, 5}
	below := make([]int, len(limits))
	for range n {
		d := s.Next(ntptime.FromDuration(mean)).Duration()
		for i, x := range limits {
			if d < time.Duration(x*float64(mean)) {
				below[i]++
			}
		}
	}
	for i, x := range limits {
		p := 1 - math.Exp(-x)
		if got := float64(below[i]) / n; math.Abs(got-p) > 5*math.Sqrt(p*(1-p)/n) {
			t.Errorf("P(d < %v means) = %v, want %v", x, got, p)
		}
	}
}

// sourceOf returns a Source whose next uniform numbers are u.
func sourceOf(t *testing.T, u [4]uint32) *Source {
	t.Helper()
	s := newSource(t, make([]byte, aes.BlockSize))
	for i, v := range u {
		binary.BigEndian.PutUint32(s.out[4*i:], v)
	}
	// Three numbers of the block remain after a first one that is skipped,
	// so that the block is not generated anew.
	s.n = 1
	return s
}

// TestDeviateSteps follows the steps of the algorithm at their limits, which
// the test vectors reach rarely or never.
func TestDeviateSteps(t *testing.T) {
	const ln2 = 0xB17217F8
	for _, tt := range []struct {
		name string
		u    [3]uint32
		want uint64
		used uint64
	}{
		{"S2, no leading one", [3]uint32{0x00000001}, 2, 1},
		{"S2, one leading one", [3]uint32{0x80000001}, ln2 + 4, 1},
		{"S2, just below ln2", [3]uint32{ln2/2 - 1}, ln2 - 2, 1},
		{"S3 at ln2, k=2, first is least", [3]uint32{ln2 / 2, 1 << 31, 1<<31 + 1}, ln2 / 2, 3},
		{"S3 at ln2, k=2, second is least", [3]uint32{ln2 / 2, 1 << 31, 1 << 30}, ln2 / 4, 3},
		{"31 ones, then a zero", [3]uint32{0xfffffffe}, 31 * ln2, 1},
		{"only ones", [3]uint32{0xffffffff}, 32 * ln2, 1},
	} {
		s := sourceOf(t, [4]uint32{0, tt.u[0], tt.u[1], tt.u[2]})
		if got := s.deviate(); got != tt.want || s.n != 1+tt.used {
			t.Errorf("%s: %#x after %d numbers, want %#x after %d", tt.name, got, s.n-1, tt.want, tt.used)
		}
	}
	// The largest u after the shift takes the last entry of the table: 11
	// more numbers.
	s := sourceOf(t, [4]uint32{0, 0x7fffffff})
	if s.deviate(); s.n != 1+1+11 {
		t.Errorf("u = 0xfffffffe used %d numbers after it, want 11", s.n-2)
	}
}

func FuzzMul(f *testing.F) {
	f.Add(uint64(1<<32), uint64(1<<32))
	f.Add(uint64(math.MaxUint64), uint64(math.MaxUint64))
	f.Add(uint64(32*0xB17217F8), uint64(3600<<32))
	f.Fuzz(func(t *testing.T, x, y uint64) {
		p := new(big.Int).Mul(new(big.Int).SetUint64(x), new(big.Int).SetUint64(y))
		p.Rsh(p, 32)
		want := uint64(math.MaxUint64)
		if p.IsUint64() {
			want = p.Uint64()
		}
		if got := mul(x, y); got != want {
			t.Errorf("mul(%#x, %#x) = %#x, want %#x", x, y, got, want)
		}
	})
}

// FuzzNext checks for any seed that the sequence depends on nothing else and
// that no deviate exceeds 32 ln2 means.
func FuzzNext(f *testing.F) {
	f.Add([]byte("0123456789abcdef"), int64(100*time.Millisecond))
	f.Fuzz(func(t *testing.T, seed []byte, mean int64) {
		if len(seed) != aes.BlockSize || mean <= 0 || mean > int64(time.Hour) {
			t.Skip()
		}
		m := ntptime.FromDuration(time.Duration(mean))
		a, b := newSource(t, seed), newSource(t, seed)
		for range 100 {
			x := a.Next(m)
			if y := b.Next(m); x != y {
				t.Fatalf("the same seed gave %v and %v", x, y)
			}
			if limit := mul(32*0xB17217F8, uint64(m)); uint64(x) > limit {
				t.Fatalf("deviate %#x above %#x", uint64(x), limit)
			}
		}
	})
}

func TestBudget(t *testing.T) {
	for _, tt := range []struct {
		n    int
		mean time.Duration
		want time.Duration
	}{
		{0, time.Second, 0},
		{-1, time.Second, 0},
		{100, 0, 0},
		{1, time.Second, 25 * time.Second},
		{100, 100 * time.Millisecond, 17800 * time.Millisecond},
		{math.MaxInt, time.Hour, math.MaxInt64},
	} {
		if got := Budget(tt.n, tt.mean); got != tt.want {
			t.Errorf("Budget(%d, %v) = %v, want %v", tt.n, tt.mean, got, tt.want)
		}
	}
	s := newSource(t, []byte("fedcba9876543210"))
	for _, n := range []int{1, 10, 100} {
		for range 2_000 {
			var sum time.Duration
			for range n {
				sum += s.Next(ntptime.FromDuration(time.Second)).Duration()
			}
			if limit := Budget(n, time.Second); sum > limit {
				t.Fatalf("%d deviates sum up to %v, above %v", n, sum, limit)
			}
		}
	}
}
