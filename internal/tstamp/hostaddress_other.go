//go:build !linux

package tstamp

// HostAddresses is not supported outside Linux.
func HostAddresses() ([]HostAddress, map[int]int, error) { return nil, nil, ErrUnsupported }

// linkMaster returns "" outside Linux.
//
//declscope:shared // the interface lookup goes through it
func linkMaster(string) string { return "" }
