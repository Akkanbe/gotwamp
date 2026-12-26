//go:build linux

//declscope:namespace kernel

package tstamp

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// QueryHardware asks the driver of the card of ifname what it can timestamp.
// It changes nothing, sends nothing and needs no privilege.
func QueryHardware(ifname string) (HardwareCapability, error) {
	none := HardwareCapability{PHC: -1}
	// The ioctl goes to any socket; this one is not bound.
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		// A kernel without IPv4.
		if fd, err = unix.Socket(unix.AF_INET6, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0); err != nil {
			return none, fmt.Errorf("tstamp: socket: %w", err)
		}
	}
	defer func() { _ = unix.Close(fd) }()
	info, err := getTsInfo(fd, ifname)
	if err != nil {
		return none, fmt.Errorf("tstamp: %s: ETHTOOL_GET_TS_INFO: %w", ifname, err)
	}
	// What ModeHardware needs of a card (enableCard).
	return HardwareCapability{
		Receive:  info.So_timestamping&rxHardware == rxHardware && info.Rx_filters&(1<<unix.HWTSTAMP_FILTER_ALL) != 0,
		Transmit: info.So_timestamping&txHardware != 0 && info.Tx_types&(1<<unix.HWTSTAMP_TX_ON) != 0,
		PHC:      int(info.Phc_index),
	}, nil
}
