//go:build linux

//declscope:namespace kernel

package tstamp

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestQueryHardware: the capabilities are those ModeHardware needs, and
// asking for them changes nothing on the card.
func TestQueryHardware(t *testing.T) {
	for _, tc := range []struct {
		name string
		card func(*fakeCard)
		want HardwareCapability
	}{
		{"both", func(*fakeCard) {}, HardwareCapability{Receive: true, Transmit: true, PHC: 2}},
		{"ptp filters only", func(c *fakeCard) { c.info.Rx_filters = 1 << unix.HWTSTAMP_FILTER_PTP_V2_EVENT }, HardwareCapability{Transmit: true, PHC: 2}},
		{"no transmit", func(c *fakeCard) { c.info.Tx_types = 1 << unix.HWTSTAMP_TX_OFF }, HardwareCapability{Receive: true, PHC: 2}},
		{"software only", func(c *fakeCard) {
			c.info = unix.EthtoolTsInfo{So_timestamping: unix.SOF_TIMESTAMPING_SOFTWARE, Phc_index: -1}
		}, HardwareCapability{PHC: -1}},
	} {
		c := capable()
		tc.card(c)
		c.install(t)
		if got, err := QueryHardware("eth9"); err != nil || got != tc.want || len(c.sets) != 0 || len(c.ifnames) != 1 || c.ifnames[0] != "eth9" {
			t.Errorf("%s: %+v, %v (%d changes, asked %v), want %+v", tc.name, got, err, len(c.sets), c.ifnames, tc.want)
		}
	}
	c := capable()
	c.infoErr = unix.EOPNOTSUPP
	c.install(t)
	if got, err := QueryHardware("eth9"); err == nil || got != (HardwareCapability{PHC: -1}) {
		t.Errorf("a card that does not answer: %+v, %v", got, err)
	}
}

// TestQueryHardwareLoopback asks the kernel for real: the loopback interface
// has no card.
func TestQueryHardwareLoopback(t *testing.T) {
	if got, err := QueryHardware("lo"); err == nil && (got.Receive || got.Transmit) {
		t.Errorf("lo: %+v", got)
	}
}
