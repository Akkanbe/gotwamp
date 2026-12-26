//go:build !linux

package tstamp

import "syscall"

// BindToInterface is not supported outside Linux.
func BindToInterface(syscall.RawConn, string) error { return ErrUnsupported }

// linkMaster returns "" outside Linux.
//
//declscope:shared // the interface lookup goes through it
func linkMaster(string) string { return "" }

// IsVRF reports false outside Linux, which has no VRF devices.
func IsVRF(string) bool { return false }
