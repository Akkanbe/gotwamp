//go:build !linux

package tstamp

import (
	"net"
	"syscall"
)

// BindToInterface is not supported outside Linux.
func BindToInterface(syscall.RawConn, string) error { return ErrUnsupported }

// IsVRF reports false outside Linux, which has no VRF devices.
func IsVRF(string) bool { return false }

// interfaceIndex returns the index of the interface name.
//
//declscope:shared // InterfaceName goes by it
func interfaceIndex(name string) (int, error) {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return 0, err
	}
	return ifi.Index, nil
}
