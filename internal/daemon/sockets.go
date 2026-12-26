package daemon

import (
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// socketOpener opens the daemon's test sockets. With timestamping hardware
// it names the interface whose card timestamps a socket bound to the
// wildcard address (daemon.hardware_interface, or the route to a Light
// sender's target), and logs once per interface and outcome whether the card
// timestamps or why the socket fell back to kernel timestamps.
//
//declscope:shared // Start shares one among the reflector role and the runner
type socketOpener struct {
	// iface is daemon.hardware_interface.
	iface string
	log   *slog.Logger
	// reported holds the outcomes already logged.
	//
	//declscope:private
	reported sync.Map
	// rejected counts the receive timestamps of the card that were not used.
	rejected hardwareRejections
}

// listen is tstamp.Listen, as the reflector role opens sockets.
//
//declscope:shared // the reflectors' Deps.Listen
func (o *socketOpener) listen(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
	return o.listenTo(network, local, opts, netip.Addr{})
}

// listenTo is listen for a socket that sends to target, whose route names
// the interface when none is configured. An invalid target names none.
//
//declscope:shared // the runner opens the sockets of the runs with it
func (o *socketOpener) listenTo(network string, local netip.AddrPort, opts tstamp.Options, target netip.Addr) (tstamp.Conn, error) {
	if o == nil {
		return tstamp.Listen(network, local, opts)
	}
	if opts.Mode != tstamp.ModeHardware {
		return tstamp.Listen(network, local, opts)
	}
	c, err := tstamp.Listen(network, local, o.hardwareOptions(local, opts, target))
	if err == nil {
		o.report(c)
	}
	return c, err
}

// hardwareOptions completes the options of a socket in hardware mode: the
// interface of one bound to the wildcard address, and the count of rejected
// timestamps.
func (o *socketOpener) hardwareOptions(local netip.AddrPort, opts tstamp.Options, target netip.Addr) tstamp.Options {
	if opts.Interface == "" && local.Addr().IsUnspecified() {
		opts.Interface = o.cardOf(opts.BindInterface, target)
	}
	opts.OnHardwareRejected = func(ifname string) { o.rejected.add(o.log, ifname) }
	return opts
}

// cardOf names the interface whose card timestamps a socket on the wildcard
// address that is bound to the interface bind, or to none, and sends to
// target when that is valid (SPEC §8.1). A bound socket sees that interface's
// packets only, so the setting counts for it just in a VRF, which has no card
// of its own, and there after the route.
func (o *socketOpener) cardOf(bind string, target netip.Addr) string {
	if bind != "" && !tstamp.IsVRF(bind) {
		return bind
	}
	if bind == "" && o.iface != "" || !target.IsValid() {
		return o.iface
	}
	name, err := tstamp.RouteInterface(target, bind)
	if err != nil {
		return o.iface
	}
	return name
}

// report logs the hardware timestamping of c the first time its interface
// and outcome are seen.
func (o *socketOpener) report(c tstamp.Conn) {
	hr, ok := c.(tstamp.HardwareReporter)
	if !ok {
		return
	}
	st := hr.Hardware()
	outcome := "ok"
	if st.Err != nil {
		outcome = st.Err.Error()
	}
	if _, seen := o.reported.LoadOrStore(st.Interface+"\x00"+outcome, true); seen {
		return
	}
	if st.Err != nil {
		o.log.Warn("hardware timestamping unavailable; using kernel timestamps", "interface", st.Interface, "error", st.Err)
		return
	}
	// phc2sys must keep this clock on CLOCK_REALTIME (SPEC §8.1).
	o.log.Info("hardware timestamping", "interface", st.Interface, "phc", fmt.Sprintf("/dev/ptp%d", st.PHC))
}

// rejectionLogEvery bounds how often rejected hardware timestamps are logged:
// a clock that is off rejects those of every packet.
const rejectionLogEvery = time.Minute

// hardwareRejections counts, over every test socket of the daemon, the receive
// timestamps of the card that disagreed with the kernel's (ADR 0014).
type hardwareRejections struct {
	total atomic.Uint64

	mu      sync.Mutex
	last    time.Time
	skipped int
}

// count returns the number of timestamps rejected so far.
//
//declscope:shared // GetStatus and the metrics report it
func (r *hardwareRejections) count() uint64 { return r.total.Load() }

// add counts one timestamp of the card of ifname. It logs the first at once
// and later ones at most once per rejectionLogEvery, with how many it left
// out.
func (r *hardwareRejections) add(log *slog.Logger, ifname string) {
	r.total.Add(1)
	r.mu.Lock()
	now := time.Now()
	if !r.last.IsZero() && now.Sub(r.last) < rejectionLogEvery {
		r.skipped++
		r.mu.Unlock()
		return
	}
	skipped := r.skipped
	r.last, r.skipped = now, 0
	r.mu.Unlock()
	log.Warn("hardware receive timestamp rejected; using the kernel's: the card's clock is not synchronized to CLOCK_REALTIME (check phc2sys)",
		"interface", ifname, "suppressed", skipped)
}
