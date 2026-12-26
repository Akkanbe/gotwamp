//go:build linux

package clock

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// adjtimex reads the kernel clock state with adjtimex(2) in read-only mode,
// which needs no privilege.
type adjtimex struct{}

// systemSource returns the kernel clock source of this platform.
//
//declscope:shared // NewMonitor's default source
func systemSource() source { return adjtimex{} }

func (adjtimex) read() (state, error) {
	var tx unix.Timex // Modes 0: read only
	clockState, err := unix.Adjtimex(&tx)
	if err != nil {
		return state{}, fmt.Errorf("clock: adjtimex: %w", err)
	}
	return fromTimex(clockState, tx.Status, int64(tx.Maxerror), tx.Tai), nil
}

// fromTimex interprets the result of adjtimex: the clock state, the status
// bits, maxerror in microseconds and the TAI offset in seconds.
func fromTimex(clockState int, status int32, maxerrorUS int64, tai int32) state {
	s := state{
		synced: clockState != unix.TIME_ERROR && status&unix.STA_UNSYNC == 0,
		maxErr: maxErrorLimit,
		tai:    time.Duration(tai) * time.Second,
	}
	if maxerrorUS >= 0 && maxerrorUS <= int64(maxErrorLimit/time.Microsecond) {
		s.maxErr = time.Duration(maxerrorUS) * time.Microsecond
	}
	return s
}
