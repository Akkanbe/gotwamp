// Package deviate generates the exponentially distributed pseudo-random
// numbers of RFC 4656 §5, with which a Session-Sender spaces its packets as a
// Poisson stream (RFC 2330 §11.1.1).
//
// The RFC defines the generator bit by bit, so that both ends of an OWAMP
// session compute the same send schedule from the session identifier. TWAMP
// has no need of that (RFC 5357 §3.6), but the same seed still gives the same
// schedule here as in any other implementation of the RFC.
package deviate

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

// q is the table Q of RFC 4656 §5, in units of 2^-32: q[k] is the sum of
// ln2^i/i! for i from 1 to k. q[1] is ln2.
var q = [...]uint64{
	1:  0xB17217F8,
	2:  0xEEF193F7,
	3:  0xFD271862,
	4:  0xFF9D6DD0,
	5:  0xFFF4CFD0,
	6:  0xFFFEE819,
	7:  0xFFFFE7FF,
	8:  0xFFFFFE2B,
	9:  0xFFFFFFE0,
	10: 0xFFFFFFFE,
	11: 0xFFFFFFFF,
}

// Source is a sequence of independent deviates, determined by its seed. It
// is not safe for concurrent use.
type Source struct {
	block cipher.Block
	// n is the number of uniform numbers generated so far: the counter c of
	// the RFC, whose upper 64 bits stay zero.
	n   uint64
	out [aes.BlockSize]byte
}

// New returns the Source seeded with the next 16 octets of seed. In OWAMP
// they are the session identifier.
func New(seed io.Reader) (*Source, error) {
	var key [aes.BlockSize]byte
	if _, err := io.ReadFull(seed, key[:]); err != nil {
		return nil, fmt.Errorf("deviate: read the seed: %w", err)
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("deviate: %w", err)
	}
	return &Source{block: block}, nil
}

// uniform returns the next 32 random bits: AES in counter mode, with a
// counter that counts the 32-bit numbers rather than the blocks (RFC 4656 §5,
// Unif_RNG).
func (s *Source) uniform() uint64 {
	i := s.n % 4
	if i == 0 {
		var c [aes.BlockSize]byte
		binary.BigEndian.PutUint64(c[8:], s.n)
		s.block.Encrypt(s.out[:], c[:])
	}
	s.n++
	return uint64(binary.BigEndian.Uint32(s.out[4*i:]))
}

// deviate returns the next exponential deviate of mean 1 in units of 2^-32:
// algorithm 3.4.1.S of Knuth's The Art of Computer Programming, as RFC 4656
// §5 writes it out.
func (s *Source) deviate() uint64 {
	const ln2 = 0xB17217F8
	// S1: count the ones in front of the first zero bit, and drop them and
	// the zero.
	u := s.uniform()
	j := uint64(bits.LeadingZeros32(^uint32(u)))
	u = u << (j + 1) & math.MaxUint32
	// S2: immediate acceptance.
	if u < ln2 {
		return j*ln2 + u
	}
	// S3: the least k ≥ 2 with u < q[k], and the least of k uniform numbers.
	k := 2
	for k < len(q)-1 && u >= q[k] {
		k++
	}
	v := s.uniform()
	for range k - 1 {
		v = min(v, s.uniform())
	}
	// S4.
	return mul(j<<32+v, ln2)
}

// Next returns the next deviate of an exponential distribution with the
// given mean. It is at most 32 ln2, about 22.2 times the mean.
func (s *Source) Next(mean ntptime.Timestamp) ntptime.Timestamp {
	return ntptime.Timestamp(mul(s.deviate(), uint64(mean)))
}

// mul multiplies two fixed-point numbers with 32 fractional bits, dropping
// the bits below 2^-32 as the RFC does. It saturates.
func mul(x, y uint64) uint64 {
	hi, lo := bits.Mul64(x, y)
	if hi > math.MaxUint32 {
		return math.MaxUint64
	}
	return hi<<32 | lo>>32
}

// Budget returns the time that the sum of n deviates with the given mean
// stays below, but for one time in 60 million. By the Chernoff bound, the sum
// exceeds n + √(2nt) + t times the mean with a probability of less than e^-t;
// t is 18 here. The result saturates.
func Budget(n int, mean time.Duration) time.Duration {
	if n <= 0 || mean <= 0 {
		return 0
	}
	d := (float64(n) + 6*math.Sqrt(float64(n)) + 18) * float64(mean)
	if d >= math.MaxInt64 {
		return math.MaxInt64
	}
	return time.Duration(d)
}
