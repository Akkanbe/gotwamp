//go:build !linux

package tstamp

// QueryHardware is not supported outside Linux.
func QueryHardware(string) (HardwareCapability, error) {
	return HardwareCapability{PHC: -1}, ErrUnsupported
}
