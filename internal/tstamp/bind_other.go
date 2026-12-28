//go:build !linux

package tstamp

import (
	"net"
	"syscall"
)

// BindToInterface is not supported outside Linux.
func BindToInterface(syscall.RawConn, string) error { return ErrUnsupported }

// linkMaster returns "" outside Linux.
//
//declscope:shared // the interface lookup goes through it
func linkMaster(string) string { return "" }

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
