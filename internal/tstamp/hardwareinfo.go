package tstamp

// HardwareCapability is what the driver of a network card says it can do for
// ModeHardware. Whether its clock agrees with CLOCK_REALTIME is another
// matter, which only a measurement shows.
type HardwareCapability struct {
	// Receive reports that the card timestamps every received packet.
	Receive bool
	// Transmit reports that the card timestamps transmitted packets.
	Transmit bool
	// PHC is the index of the card's clock (/dev/ptpN), or -1 without one.
	PHC int
}
