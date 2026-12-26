package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// localHost is what the local checks look at. They open sockets only through
// it, on loopback addresses, and close them before they return.
//
//declscope:shared // the doctor fills in its own settings
type localHost struct {
	// readBuffer is the receive buffer to check for, in octets, and
	// readBufferKey where it was set.
	readBuffer    int
	readBufferKey string
	// socket is the API socket of gotwampd, and status asks gotwampd over it;
	// nil when the API is not on this host.
	socket string
	status func(context.Context) (*gotwampv1.GetStatusResponse, error)

	//declscope:private
	clock func() (synced bool, maxErr time.Duration, err error)
	//declscope:private
	listen func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error)
	//declscope:private
	hardware func(ifname string) (tstamp.HardwareCapability, error)
	//declscope:private
	interfaces func() ([]localInterface, error)
}

// localInterface is a network interface that is up.
type localInterface struct {
	name     string
	loopback bool
	addrs    []netip.Addr
}

// thisHost returns the host gotwamp runs on.
//
//declscope:shared // the doctor checks it
func thisHost() *localHost {
	return &localHost{
		readBuffer: tstamp.DefaultReadBuffer, readBufferKey: "the default",
		clock: clock.Read, listen: tstamp.Listen, hardware: tstamp.QueryHardware, interfaces: upInterfaces,
	}
}

// upInterfaces lists the interfaces that are up.
func upInterfaces() ([]localInterface, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var up []localInterface
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagUp == 0 {
			continue
		}
		l := localInterface{name: ifi.Name, loopback: ifi.Flags&net.FlagLoopback != 0}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue // it went away meanwhile
		}
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				l.addrs = append(l.addrs, p.Addr().Unmap())
			}
		}
		up = append(up, l)
	}
	return up, nil
}

// checks makes the local checks, in the order of SPEC §10.7.
//
//declscope:shared // the doctor runs them
func (h *localHost) checks(ctx context.Context) []check {
	checks := h.clockChecks()
	checks = append(checks, h.timestampChecks()...)
	checks = append(checks, h.hardwareCheck(), h.privilegedPortCheck(), h.readBufferCheck())
	checks = append(checks, h.networkChecks()...)
	return append(checks, h.apiCheck(ctx))
}

// unboundedClockError is the maximum error of a clock that nothing bounds.
const unboundedClockError = 16 * time.Second

func (h *localHost) clockChecks() []check {
	sync, bound := check{ID: "clock.sync"}, check{ID: "clock.max_error"}
	synced, maxErr, err := h.clock()
	const daemon = "run chrony, ntpd or systemd-timesyncd here and on the reflector's host"
	switch {
	case err != nil:
		sync.Result, sync.Detail = checkSkipped, err.Error()
		bound.Result, bound.Detail = checkSkipped, "the clock state cannot be read"
	case !synced:
		sync.Result, sync.Detail = checkWarning, "the kernel does not report the clock as synchronized: one-way delays are not valid, round-trip times are"
		sync.Suggestion = daemon + "; for one that does not tell the kernel, set daemon.clock.sync"
		bound.Result, bound.Detail = checkSkipped, "the clock is not synchronized"
	case maxErr >= unboundedClockError:
		sync.Result, sync.Detail = checkOK, "synchronized"
		bound.Result, bound.Detail = checkWarning, fmt.Sprintf("%v: nothing bounds the error of the clock", maxErr)
		bound.Suggestion = daemon + ", or set daemon.clock.max_error"
	default:
		sync.Result, sync.Detail = checkOK, "synchronized"
		bound.Result, bound.Detail = checkOK, fmt.Sprintf("at most %v; the reflector's error comes on top of it in one-way delays", maxErr)
	}
	return []check{sync, bound}
}

// loopbackConn opens a UDP socket on the first loopback address this host has.
func (h *localHost) loopbackConn(port uint16, opts tstamp.Options) (tstamp.Conn, error) {
	var errs []error
	for _, addr := range loopbacks {
		conn, err := h.listen(udpNetwork(addr), netip.AddrPortFrom(addr, port), opts)
		if err == nil {
			return conn, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

func udpNetwork(addr netip.Addr) string {
	if addr.Is4() {
		return "udp4"
	}
	return "udp6"
}

// echoWait is how long a datagram may take to itself over loopback, and its
// transmit timestamp to arrive.
const echoWait = time.Second

// echo sends a datagram from conn to itself. It reports whether the kernel
// timestamped its reception and, where conn asks for it, its transmission.
func echo(conn tstamp.Conn) (rx, tx bool, err error) {
	deadline := time.Now().Add(echoWait)
	if err := conn.SetReadDeadline(deadline); err != nil {
		return false, false, err
	}
	stamper, ok := conn.(tstamp.TxTimestamper)
	ok = ok && stamper.TxTimestamps()
	msg := []byte("gotwamp doctor")
	if ok {
		_, _, err = stamper.WriteToID(msg, conn.LocalAddr(), -1)
	} else {
		_, err = conn.WriteTo(msg, conn.LocalAddr(), -1)
	}
	if err != nil {
		return false, false, err
	}
	b := make([]byte, 64)
	for {
		n, from, meta, err := conn.ReadFrom(b)
		if err != nil {
			return false, false, err
		}
		if from == conn.LocalAddr() && string(b[:n]) == string(msg) {
			rx = meta.Kernel
			break
		}
	}
	for ok && !tx {
		if _, err := stamper.ReadTxTimestamps(func(uint32, time.Time) { tx = true }); err != nil || !time.Now().Before(deadline) {
			break
		}
		if !tx {
			time.Sleep(time.Millisecond)
		}
	}
	return rx, tx, nil
}

func (h *localHost) timestampChecks() []check {
	try := func(opts tstamp.Options) (rx, tx bool, err error) {
		conn, err := h.loopbackConn(0, opts)
		if err != nil {
			return false, false, err
		}
		defer func() { err = errors.Join(err, conn.Close()) }()
		return echo(conn)
	}
	user := check{ID: "timestamps.userspace", Result: checkOK, Detail: "a datagram went over loopback and back"}
	if _, _, err := try(tstamp.Options{Mode: tstamp.ModeUserspace}); err != nil {
		user.Result, user.Detail = checkFailed, err.Error()
		user.Suggestion = "gotwamp needs UDP sockets on Linux: a sandbox or a packet filter may forbid them, on loopback too"
	}
	const refused = "a sandbox may refuse SO_TIMESTAMPING; gotwamp falls back to user space, whose times include the scheduling of the process"
	receive := check{ID: "timestamps.kernel_receive", Result: checkOK, Detail: "works"}
	transmit := check{ID: "timestamps.kernel_transmit", Result: checkOK, Detail: "works"}
	switch rx, tx, err := try(tstamp.Options{Mode: tstamp.ModeKernel, TxTimestamps: true}); {
	case user.Result == checkFailed:
		receive.Result, receive.Detail = checkSkipped, "no datagram came back over loopback"
		transmit.Result, transmit.Detail = receive.Result, receive.Detail
	case err != nil:
		receive.Result, receive.Detail, receive.Suggestion = checkWarning, err.Error(), refused
		transmit.Result, transmit.Detail = checkSkipped, "needs the kernel's receive timestamps"
	default:
		if !rx {
			receive.Result, receive.Detail, receive.Suggestion = checkWarning, "the kernel took the setting but gave no timestamp", refused
		}
		if !tx {
			transmit.Result, transmit.Detail, transmit.Suggestion = checkWarning, "the kernel gave no timestamp", refused
		}
	}
	return []check{user, receive, transmit}
}

func (h *localHost) hardwareCheck() check {
	c := check{ID: "timestamps.hardware", Result: checkOK}
	ifs, err := h.interfaces()
	if err != nil {
		c.Result, c.Detail = checkSkipped, fmt.Sprintf("cannot list the interfaces: %v", err)
		return c
	}
	var capable []string
	for _, ifi := range ifs {
		if ifi.loopback {
			continue
		}
		hw, err := h.hardware(ifi.name)
		if err != nil || !hw.Receive {
			continue // it cannot tell, or not timestamp every packet
		}
		text := ifi.name + " reports receive"
		if hw.Transmit {
			text += " and transmit"
		}
		text += " timestamps"
		if hw.PHC >= 0 {
			text += fmt.Sprintf(" (/dev/ptp%d)", hw.PHC)
		}
		capable = append(capable, text)
	}
	if len(capable) == 0 {
		c.Detail = "no interface reports that its card timestamps every packet; this is optional"
		return c
	}
	c.Detail = strings.Join(capable, ", ") + "; not tried"
	c.Suggestion = "optional: gotwampd uses them with daemon.timestamping: hardware, once phc2sys keeps the card's clock on the system's"
	return c
}

// privilegedPort is the port of TWAMP, below 1024.
const privilegedPort = 862

func (h *localHost) privilegedPortCheck() check {
	c := check{ID: "ports.privileged", Result: checkOK, Detail: fmt.Sprintf("this user may bind UDP port %d", privilegedPort)}
	conn, err := h.loopbackConn(privilegedPort, tstamp.Options{Mode: tstamp.ModeUserspace})
	switch {
	case err == nil:
		_ = conn.Close()
	case errors.Is(err, syscall.EADDRINUSE):
		// The kernel looks at the privilege first.
		c.Detail += ", which is in use, by a running reflector for example"
	case errors.Is(err, syscall.EACCES):
		c.Result, c.Detail = checkWarning, fmt.Sprintf("this user may not bind UDP port %d", privilegedPort)
		c.Suggestion = "only a reflector needs it: gotwampd has CAP_NET_BIND_SERVICE from its systemd unit, or listens on a port from 1024. Measuring does not need it"
	default:
		c.Result, c.Detail = checkSkipped, err.Error()
	}
	return c
}

func (h *localHost) readBufferCheck() check {
	c := check{ID: "buffers.receive", Result: checkOK}
	conn, err := h.loopbackConn(0, tstamp.Options{Mode: tstamp.ModeUserspace, ReadBuffer: h.readBuffer})
	if err != nil {
		c.Result, c.Detail = checkSkipped, err.Error()
		return c
	}
	defer conn.Close()
	r, ok := conn.(tstamp.ReadBufferReporter)
	if !ok {
		c.Result, c.Detail = checkSkipped, "the socket does not report its receive buffer"
		return c
	}
	got := r.ReadBuffer()
	c.Detail = fmt.Sprintf("the kernel grants the %d octets of %s", h.readBuffer, h.readBufferKey)
	if got < h.readBuffer {
		c.Result = checkWarning
		c.Detail = fmt.Sprintf("the kernel grants %d octets instead of the %d of %s", got, h.readBuffer, h.readBufferKey)
		c.Suggestion = fmt.Sprintf("this may lose packets at high rates: sysctl -w net.core.rmem_max=%d", h.readBuffer)
	}
	return c
}

func (h *localHost) networkChecks() []check {
	ifs, ifErr := h.interfaces()
	family := func(addr netip.Addr) (usable bool, detail string) {
		conn, err := h.listen(udpNetwork(addr), netip.AddrPortFrom(addr, 0), tstamp.Options{Mode: tstamp.ModeUserspace})
		if err != nil {
			return false, err.Error()
		}
		_ = conn.Close()
		if ifErr != nil {
			return true, fmt.Sprintf("works on loopback; cannot list the interfaces: %v", ifErr)
		}
		var with []string
		for _, ifi := range ifs {
			// A link-local address alone reaches no other network.
			if !ifi.loopback && slices.ContainsFunc(ifi.addrs, func(a netip.Addr) bool { return a.Is4() == addr.Is4() && !a.IsLinkLocalUnicast() }) {
				with = append(with, ifi.name)
			}
		}
		if len(with) == 0 {
			return false, "works on loopback, but no other interface has an address"
		}
		return true, "addresses on " + strings.Join(with, ", ")
	}
	v4, v6 := check{ID: "network.ipv4", Result: checkOK}, check{ID: "network.ipv6", Result: checkOK}
	for _, f := range []struct {
		c    *check
		addr netip.Addr
		name string
	}{{&v4, loopbacks[0], "IPv4"}, {&v6, loopbacks[1], "IPv6"}} {
		usable, detail := family(f.addr)
		f.c.Detail = detail
		if !usable {
			f.c.Result, f.c.Suggestion = checkWarning, "targets with "+f.name+" addresses cannot be measured from here"
		}
	}
	return []check{v4, v6}
}

// apiWait is how long gotwampd may take to answer.
const apiWait = 2 * time.Second

func (h *localHost) apiCheck(ctx context.Context) check {
	c := check{ID: "daemon.api", Result: checkOK}
	if h.status == nil {
		c.Result, c.Detail = checkSkipped, "--server names a gotwampd over TCP, which the local checks do not contact: gotwamp status does"
		return c
	}
	ctx, cancel := context.WithTimeout(ctx, apiWait)
	defer cancel()
	st, err := h.status(ctx)
	if err == nil {
		var roles []string
		if st.GetSenderEnabled() {
			roles = append(roles, "sender")
		}
		if st.GetReflectorEnabled() {
			roles = append(roles, "reflector")
		}
		c.Detail = fmt.Sprintf("gotwampd %s answers at %s, roles: %s", orDash(st.GetVersion()), h.socket, orDash(strings.Join(roles, ", ")))
		return c
	}
	c.Result = checkWarning
	c.Detail = fmt.Sprintf("no gotwampd at %s: %s", h.socket, status.Convert(err).Message())
	if status.Code(err) == codes.DeadlineExceeded || ctx.Err() != nil {
		c.Detail = fmt.Sprintf("gotwampd did not answer at %s within %v", h.socket, apiWait)
	}
	c.Suggestion = "gotwamp ping --direct needs no gotwampd. If one should run here: is it started, is --socket right, and may this user open the socket (group gotwamp)?"
	return c
}
