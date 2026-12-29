//go:build linux

//declscope:namespace conn

package tstamp

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Addresses on the link of ownNetwork that no host has: a packet to one stays
// in the send buffer until the test names a hardware address for it.
var absent = []netip.AddrPort{netip.MustParseAddrPort("192.0.2.8:9"), netip.MustParseAddrPort("192.0.2.9:9")}

// network is a network namespace of a test, with the loopback interface and one
// end of a veth pair, whose address is 192.0.2.1/24.
type network struct {
	t  *testing.T
	fd int
}

// ownNetwork moves the goroutine of the test to a network namespace of its own,
// for good: its thread ends with it. It skips the test where that needs a
// privilege or a program that is not there.
func ownNetwork(t *testing.T) network {
	t.Helper()
	runtime.LockOSThread()
	if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
		t.Skipf("a network namespace: %v", err)
	}
	fd, err := unix.Open("/proc/thread-self/ns/net", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	n := network{t, fd}
	n.run("ip", "link", "set", "lo", "up")
	n.run("ip", "link", "add", "v0", "type", "veth", "peer", "name", "v1")
	n.run("ip", "address", "add", "192.0.2.1/24", "dev", "v0")
	n.run("ip", "link", "set", "v0", "up")
	n.run("ip", "link", "set", "v1", "up")
	return n
}

// run runs a program in the network, and skips the test when there is no such
// program.
func (n network) run(name string, args ...string) {
	n.t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		n.t.Skip(err)
	}
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		n.t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

// release lets the packets to an absent address leave.
func (n network) release(to netip.AddrPort) {
	n.t.Helper()
	n.run("ip", "neighbour", "replace", to.Addr().String(), "lladdr", "02:00:00:00:00:09", "dev", "v0", "nud", "permanent")
}

// smallBuffer opens a Conn on the wildcard address of f with transmit
// timestamps and a send buffer of about size octets.
func smallBuffer(t *testing.T, f family, size int) *udpConn {
	t.Helper()
	unspecified := netip.IPv4Unspecified()
	if f.loopback.Is6() {
		unspecified = netip.IPv6Unspecified()
	}
	c, err := Listen(f.network, netip.AddrPortFrom(unspecified, 0), Options{Mode: ModeKernel, TxTimestamps: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	u := c.(*udpConn)
	if !u.TxTimestamps() {
		t.Skip("no transmit timestamps")
	}
	if err := u.c.SetWriteBuffer(size); err != nil {
		t.Fatal(err)
	}
	return u
}

// room returns how much of its send buffer the socket has left.
func room(t *testing.T, u *udpConn) int {
	t.Helper()
	var size, used int
	var err1, err2 error
	if err := u.tx.rc.Control(func(fd uintptr) {
		size, err1 = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_SNDBUF)
		used, err2 = unix.IoctlGetInt(int(fd), unix.SIOCOUTQ)
	}); err != nil || err1 != nil || err2 != nil {
		t.Fatal(err, err1, err2)
	}
	return size - used
}

// stamps reads the identifiers of the transmit timestamps until there are n.
func stamps(t *testing.T, tt TxTimestamper, n int) []uint32 {
	t.Helper()
	var got []uint32
	for deadline := time.Now().Add(2 * time.Second); len(got) < n && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if _, err := tt.ReadTxTimestamps(func(id uint32, _ time.Time) { got = append(got, id) }); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

// TestSendBufferFull: a send that finds the send buffer full waits for room and
// then returns EAGAIN without having sent the packet, whose timestamp is old by
// then (SPEC §6.4 step 9). A transmit timestamp that arrives meanwhile, which
// wakes the poller too, does not end the wait. The timestamps stay paired with
// the packets, whether the kernel numbered the refused one or not.
func TestSendBufferFull(t *testing.T) {
	n := ownNetwork(t)
	c := smallBuffer(t, families[0], 16<<10)
	var want []uint32
	send := func(to netip.AddrPort) (time.Time, error) {
		at, id, err := c.WriteToID(make([]byte, 100), to, -1)
		if err == nil {
			want = append(want, id)
		}
		return at, err
	}
	for to := absent[0]; room(t, c) > 0; to = absent[1] {
		if _, err := send(to); err != nil {
			t.Fatal(err)
		}
	}
	var at time.Time
	done := make(chan error, 1)
	go func() {
		var err error
		at, err = send(absent[1])
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	n.release(absent[0]) // one packet leaves, and its timestamp arrives
	select {
	case err := <-done:
		t.Fatalf("the send returned %v while the buffer was full", err)
	case <-time.After(100 * time.Millisecond):
	}
	n.release(absent[1])
	if err := <-done; !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("a send into a full buffer: %v, want EAGAIN", err)
	}
	if waited := time.Since(at); waited < 100*time.Millisecond {
		t.Errorf("the send took its time %v ago, want before the wait for room", waited)
	}
	if _, err := send(absent[1]); err != nil {
		t.Fatalf("the next send: %v", err)
	}
	if got := stamps(t, c, len(want)); !slices.Equal(got, want) {
		t.Errorf("transmit timestamps of packets %v, want %v", got, want)
	}
}

// TestCloseWhileSendWaits: Close ends a send that waits for room.
func TestCloseWhileSendWaits(t *testing.T) {
	ownNetwork(t)
	c := smallBuffer(t, families[0], 4<<10)
	for room(t, c) > 0 {
		if _, err := c.WriteTo(make([]byte, 100), absent[0], -1); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.WriteTo(make([]byte, 100), absent[0], -1)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, net.ErrClosed) {
		t.Errorf("the send returned %v, want net.ErrClosed", err)
	}
}

// TestReadWhileSendBufferHalfFull: reads go on when a transmit timestamp
// arrives while the send buffer is so full that the socket is not writable.
// epoll then reports an error and nothing else, for which the runtime fails the
// reads.
func TestReadWhileSendBufferHalfFull(t *testing.T) {
	ownNetwork(t)
	c := smallBuffer(t, families[0], 16<<10)
	peer := listenLoopback(t, families[0], Options{})
	type result struct {
		n   int
		err error
	}
	read := func(d time.Duration) <-chan result {
		if err := c.SetReadDeadline(time.Now().Add(d)); err != nil {
			t.Fatal(err)
		}
		done := make(chan result, 1)
		go func() {
			n, _, _, err := c.ReadFrom(make([]byte, 64))
			done <- result{n, err}
		}()
		return done
	}
	pending := read(5 * time.Second)
	time.Sleep(20 * time.Millisecond) // let it wait
	for start := room(t, c); room(t, c) > start/3; {
		if _, err := c.WriteTo(make([]byte, 100), absent[0], -1); err != nil {
			t.Fatal(err)
		}
	}
	// It leaves at once, and its timestamp comes back.
	if _, err := c.WriteTo([]byte{1}, peer.LocalAddr(), -1); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-pending:
		t.Fatalf("the read returned %d octets, %v without a datagram", r.n, r.err)
	case <-time.After(50 * time.Millisecond):
	}
	to := netip.AddrPortFrom(families[0].loopback, c.LocalAddr().Port())
	if _, err := peer.WriteTo([]byte("reply"), to, -1); err != nil {
		t.Fatal(err)
	}
	if r := <-pending; r.n != 5 || r.err != nil {
		t.Errorf("read %d octets, %v", r.n, r.err)
	}
	if _, err := c.WriteTo([]byte{1}, peer.LocalAddr(), -1); err != nil {
		t.Fatal(err)
	}
	if r := <-read(50 * time.Millisecond); !errors.Is(r.err, os.ErrDeadlineExceeded) {
		t.Errorf("read without a datagram: %v, want the deadline", r.err)
	}
}

// TestNumberingAfterFailedSends: the identifiers stay those of the kernel after
// a send that failed, wherever in the kernel it did.
func TestNumberingAfterFailedSends(t *testing.T) {
	n := ownNetwork(t)
	for _, tc := range []struct {
		name string
		to   netip.AddrPort
		size int
		want error
	}{
		{"no route", netip.MustParseAddrPort("198.51.100.1:9"), 1, syscall.ENETUNREACH},
		{"no memory for the fragments", absent[0], 60000, syscall.ENOBUFS},
		{"too large", absent[0], 65535, syscall.EMSGSIZE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A subtest has a goroutine, and so a thread, of its own.
			runtime.LockOSThread()
			if err := unix.Setns(n.fd, unix.CLONE_NEWNET); err != nil {
				t.Fatal(err)
			}
			c := smallBuffer(t, families[0], 4<<10)
			peer := listenLoopback(t, families[0], Options{})
			var want []uint32
			for i := range 4 {
				_, id, err := c.WriteToID([]byte{1}, peer.LocalAddr(), -1)
				if err != nil {
					t.Fatal(err)
				}
				want = append(want, id)
				if i == 3 {
					break
				}
				if _, _, err := c.WriteToID(make([]byte, tc.size), tc.to, -1); !errors.Is(err, tc.want) {
					t.Fatalf("%d octets to %v: %v, want %v", tc.size, tc.to, err, tc.want)
				}
			}
			if got := stamps(t, c, len(want)); !slices.Equal(got, want) {
				t.Errorf("transmit timestamps of packets %v, want %v", got, want)
			}
		})
	}
}

// TestNumberingAfterEPERM: the transmit timestamps end with a packet that the
// kernel did not permit. A packet filter refuses it with a number and an IPsec
// policy before that, with the same error, and a timestamp of another packet
// would be worse than none.
func TestNumberingAfterEPERM(t *testing.T) {
	n := ownNetwork(t)
	refused := absent[0] // IPsec leaves out the loopback interface
	for _, tc := range []struct {
		name  string
		rules [][]string
	}{
		{"packet filter", [][]string{
			{"nft", "add table ip t"},
			{"nft", "add chain ip t out { type filter hook output priority 0; }"},
			{"nft", "add rule ip t out ip daddr 192.0.2.8 drop"},
		}},
		{"IPsec policy", [][]string{
			{"nft", "flush ruleset"},
			{"ip", "xfrm", "policy", "add", "dir", "out", "dst", "192.0.2.8", "action", "block"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A subtest has a goroutine, and so a thread, of its own.
			runtime.LockOSThread()
			if err := unix.Setns(n.fd, unix.CLONE_NEWNET); err != nil {
				t.Fatal(err)
			}
			n := network{t, n.fd}
			for _, r := range tc.rules {
				n.run(r[0], r[1:]...)
			}
			c := smallBuffer(t, families[0], 64<<10)
			peer := listenLoopback(t, families[0], Options{})
			send := func(to netip.AddrPort, want error) {
				t.Helper()
				if _, _, err := c.WriteToID([]byte{1}, to, -1); !errors.Is(err, want) {
					t.Fatalf("a packet to %v: %v, want %v", to, err, want)
				}
			}
			send(peer.LocalAddr(), nil)
			if got := stamps(t, c, 1); !slices.Equal(got, []uint32{0}) {
				t.Fatalf("transmit timestamps of packets %v, want of 0", got)
			}
			send(refused, syscall.EPERM)
			send(peer.LocalAddr(), nil)
			send(peer.LocalAddr(), nil)
			readOne(t, peer, make([]byte, 8))
			readOne(t, peer, make([]byte, 8))
			readOne(t, peer, make([]byte, 8)) // all have left, and were stamped before
			var got []uint32
			if _, err := c.ReadTxTimestamps(func(id uint32, _ time.Time) { got = append(got, id) }); err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 || c.TxTimestamps() {
				t.Errorf("transmit timestamps of packets %v, more to come: %v; want none", got, c.TxTimestamps())
			}
		})
	}
}

// TestNumberingUnknown: without an answer about how the kernel numbers a packet
// that it refused, the transmit timestamps end. One of another packet would be
// worse.
func TestNumberingUnknown(t *testing.T) {
	n := ownNetwork(t)
	before := refusedNumbering.Swap(refusedUnasked)
	t.Cleanup(func() { refusedNumbering.Store(before) })
	c := smallBuffer(t, families[0], 64<<10)
	n.release(absent[0])
	n.run("ip", "address", "flush", "dev", "lo") // where the kernel is asked
	for _, size := range []int{1, 65535, 1} {
		if _, _, err := c.WriteToID(make([]byte, size), absent[0], -1); err != nil != (size == 65535) {
			t.Fatalf("%d octets: %v", size, err)
		}
	}
	if got := stamps(t, c, 1); len(got) != 0 || c.TxTimestamps() {
		t.Errorf("transmit timestamps of packets %v, more to come: %v; want none", got, c.TxTimestamps())
	}
}

// TestBroadcastRefused: no packet goes to a broadcast address. The source of a
// packet that a reflector answers may be forged to be one.
func TestBroadcastRefused(t *testing.T) {
	c := listenLoopback(t, families[0], Options{})
	for _, to := range []string{"127.255.255.255:9", "255.255.255.255:9"} {
		if _, err := c.WriteTo([]byte{1}, netip.MustParseAddrPort(to), -1); !errors.Is(err, syscall.EACCES) {
			t.Errorf("a packet to %s: %v, want EACCES", to, err)
		}
	}
}

// TestLinkLocal: a link-local destination is reached through its zone, also
// from a wildcard socket that answers from the address it was reached at.
func TestLinkLocal(t *testing.T) {
	n := ownNetwork(t)
	local := netip.MustParseAddr("fe80::1%v0")
	if c, err := Listen("udp6", netip.MustParseAddrPort("[::1]:0"), Options{}); err != nil {
		skipWithoutIPv6(t, err)
	} else {
		_ = c.Close()
	}
	n.run("ip", "address", "add", "fe80::1/64", "dev", "v0", "nodad")
	srv, err := Listen("udp6", netip.MustParseAddrPort("[::]:0"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cli := listenLoopback(t, family{"udp6", local}, Options{})
	if _, err := cli.WriteTo([]byte{1}, netip.AddrPortFrom(local, srv.LocalAddr().Port()), -1); err != nil {
		t.Fatal(err)
	}
	_, from, meta := readOne(t, srv, make([]byte, 8))
	if from != cli.LocalAddr() || meta.Dst != local.WithZone("") {
		t.Errorf("a packet from %v to %v, want from %v to %v", from, meta.Dst, cli.LocalAddr(), local)
	}
	if _, err := srv.(SourceWriter).WriteToFrom([]byte{2}, from, meta.Dst, 0x28); err != nil {
		t.Fatal(err)
	}
	if _, from, meta := readOne(t, cli, make([]byte, 8)); from != netip.AddrPortFrom(local, srv.LocalAddr().Port()) || meta.TOS != 0x28 {
		t.Errorf("the reply is from %v with TOS %#x", from, meta.TOS)
	}
}

// TestZoneIndexes: an IPv6 zone is the name of an interface or its index, and
// what it stood for is asked again after a minute, or after a second once an
// interface was missing.
func TestZoneIndexes(t *testing.T) {
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}
	var z zoneIndexes
	for zone, want := range map[string]uint32{"": 0, "lo": uint32(lo.Index), "4711": 4711} {
		for range 2 {
			if got, ok := z.index(zone); got != want || !ok {
				t.Errorf("zone %q has the index %d, %v; want %d", zone, got, ok, want)
			}
		}
	}
	z.byName["lo"] = 99
	if got, _ := z.index("lo"); got != 99 {
		t.Errorf("asked again at once: %d", got)
	}
	if left := time.Until(z.until); left < 50*time.Second {
		t.Errorf("asked again in %v, want a minute", left)
	}
	for range 2 {
		if got, ok := z.index("no-such-if"); got != 0 || ok {
			t.Errorf("a missing interface has the index %d", got)
		}
	}
	if left := time.Until(z.until); left > time.Second {
		t.Errorf("asked again in %v after an interface was missing, want a second", left)
	}
	z.until = time.Now().Add(-time.Nanosecond)
	if got, _ := z.index("lo"); got != uint32(lo.Index) {
		t.Errorf("not asked again: %d", got)
	}
}

// TestSendToMissingZone: a packet to a link that is not there does not leave
// through another one.
func TestSendToMissingZone(t *testing.T) {
	to := netip.MustParseAddrPort("[fe80::1%absent0]:9")
	tx := transmitter{v6: true}
	if err := tx.address(to); !errors.Is(err, unix.ENODEV) || !strings.Contains(err.Error(), `interface "absent0"`) {
		t.Errorf("address(%v) = %v, want ENODEV", to, err)
	}
	c, err := Listen("udp6", netip.AddrPort{}, Options{})
	if err != nil {
		skipWithoutIPv6(t, err)
	}
	defer c.Close()
	if _, err := c.WriteTo([]byte{1}, to, -1); !errors.Is(err, unix.ENODEV) {
		t.Errorf("WriteTo(%v) = %v, want ENODEV", to, err)
	}
}

// TestSendToRemovedZone: the kernel refuses the index of an interface that has
// gone, and it is asked for again soon, as there may be another by the name.
func TestSendToRemovedZone(t *testing.T) {
	n := ownNetwork(t)
	c, err := Listen("udp6", netip.AddrPort{}, Options{})
	if err != nil {
		skipWithoutIPv6(t, err)
	}
	defer c.Close()
	n.run("ip", "address", "add", "fe80::1/64", "dev", "v0", "nodad")
	to, zones := netip.MustParseAddrPort("[fe80::2%v0]:9"), &c.(*udpConn).tx.zones
	if _, err := c.WriteTo([]byte{1}, to, -1); err != nil {
		t.Fatal(err)
	}
	n.run("ip", "link", "del", "v0")
	if _, err := c.WriteTo([]byte{1}, to, -1); err == nil || time.Until(zones.until) > time.Second {
		t.Errorf("WriteTo %v = %v, asked again in %v, want an error and a second at most", to, err, time.Until(zones.until))
	}
}

// TestBindingLost: a socket stays with its interface, and not with one that was
// created again under the same name.
func TestBindingLost(t *testing.T) {
	n := ownNetwork(t)
	open := func(ifname string) BindingReporter {
		c, err := Listen("udp4", netip.AddrPort{}, Options{BindInterface: ifname})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c.(BindingReporter)
	}
	bound, unbound := open("v0"), open("")
	for _, step := range []struct {
		name string
		ip   []string
		lost bool
	}{
		{"nothing changed", nil, false},
		{"set down", []string{"link", "set", "v0", "down"}, false},
		{"renamed", []string{"link", "set", "v0", "name", "w0"}, false},
		{"deleted", []string{"link", "del", "w0"}, true},
		{"created again", []string{"link", "add", "v0", "type", "veth", "peer", "name", "v1"}, true},
	} {
		if step.ip != nil {
			n.run("ip", step.ip...)
		}
		if got := bound.BindingLost(); got != step.lost || unbound.BindingLost() {
			t.Errorf("%s: BindingLost() = %v, want %v, and never without a binding", step.name, got, step.lost)
		}
	}
	if open("v0").BindingLost() {
		t.Error("a new socket lost its interface too")
	}
}

// TestAlternativeName: SO_BINDTODEVICE takes an alternative name of an
// interface, and the zones of the replies are its own name.
func TestAlternativeName(t *testing.T) {
	ownNetwork(t)
	if out, err := exec.Command("ip", "link", "property", "add", "dev", "v0", "altname", "ens0").CombinedOutput(); err != nil {
		t.Skipf("no alternative names, which came with Linux 5.5: %v: %s", err, out)
	}
	for _, tc := range []struct{ dst, bind string }{{"fe80::1", "ens0"}, {"fe80::1%ens0", ""}, {"fe80::1%ens0", "v0"}} {
		if got, err := BoundTarget(netip.MustParseAddr(tc.dst), tc.bind); err != nil || got != netip.MustParseAddr("fe80::1%v0") {
			t.Errorf("BoundTarget(%s, %q) = %v, %v; want the zone v0", tc.dst, tc.bind, got, err)
		}
	}
	want, err := net.InterfaceByName("v0")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := new(zoneIndexes).index("ens0"); !ok || got != uint32(want.Index) {
		t.Errorf("packets to the zone ens0 leave through the interface %d, want %d", got, want.Index)
	}
}

// TestHostAddresses: the addresses of the interfaces, without the other end of a
// point-to-point link, and the VRFs of both.
func TestHostAddresses(t *testing.T) {
	n := ownNetwork(t)
	n.run("ip", "address", "add", "198.51.100.1", "peer", "198.51.100.2", "dev", "v1")
	addresses := func() []string {
		list, vrfs, err := HostAddresses()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range list {
			if a.Addr.Is4() { // the kernel gives IPv6 ones of its own, if it has IPv6
				got = append(got, fmt.Sprint(a.Addr, a.VRF))
			} else if (a.Addr.Zone() != "") != a.Addr.IsLinkLocalUnicast() {
				t.Errorf("%+v, want the interface as the zone of a link-local address", a)
			}
		}
		slices.Sort(got)
		return append(got, fmt.Sprint(vrfs))
	}
	if got, want := addresses(), []string{"127.0.0.1 0", "192.0.2.1 0", "198.51.100.1 0", "map[]"}; !slices.Equal(got, want) {
		t.Errorf("addresses %v, want %v", got, want)
	}
	if out, err := exec.Command("ip", "link", "add", "vrf-a", "type", "vrf", "table", "100").CombinedOutput(); err != nil {
		t.Skipf("no VRF: %v: %s", err, out)
	}
	n.run("ip", "link", "set", "v1", "master", "vrf-a")
	vrf, err := InterfaceIndex("vrf-a")
	if err != nil {
		t.Fatal(err)
	}
	v1, err := InterfaceIndex("v1")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"127.0.0.1 0", "192.0.2.1 0", fmt.Sprint("198.51.100.1 ", vrf), fmt.Sprint(map[int]int{vrf: vrf, v1: vrf})}
	if got := addresses(); !slices.Equal(got, want) {
		t.Errorf("with a VRF: addresses %v, want %v", got, want)
	}
}

// BenchmarkWriteTo measures one send on loopback, with and without a TOS of the
// packet's own, and with transmit timestamps.
func BenchmarkWriteTo(b *testing.B) {
	sink := listenLoopback(b, families[0], Options{ReadBuffer: 1})
	for _, bm := range []struct {
		name string
		tos  int
		opts Options
	}{{"plain", -1, Options{}}, {"tos", 0xb8, Options{}}, {"timestamps", -1, Options{Mode: ModeKernel, TxTimestamps: true}}} {
		b.Run(bm.name, func(b *testing.B) {
			c := listenLoopback(b, families[0], bm.opts)
			to, p := sink.LocalAddr(), make([]byte, 41)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.WriteTo(p, to, bm.tos); err != nil {
					b.Fatal(err)
				}
				if bm.opts.TxTimestamps {
					if _, err := c.(TxTimestamper).ReadTxTimestamps(func(uint32, time.Time) {}); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

// TestZoneNamedInDigits: a zone is the name of an interface before it is an
// index, as for the kernel address of what is sent (zoneIndexes).
func TestZoneNamedInDigits(t *testing.T) {
	n := ownNetwork(t)
	n.run("ip", "link", "add", "name", "50", "index", "51", "type", "veth", "peer", "name", "51", "index", "50")
	addr := netip.MustParseAddr("fe80::1%50")
	for _, bind := range []string{"", "50"} {
		if got, err := BoundTarget(addr, bind); err != nil || got != addr {
			t.Errorf("BoundTarget(%s, %q) = %v, %v", addr, bind, got, err)
		}
	}
	if got, err := interfaceOf(addr, ""); err != nil || got != "50" {
		t.Errorf("interfaceOf(%s) = %q, %v", addr, got, err)
	}
	if got, _ := new(zoneIndexes).index("50"); got != 51 {
		t.Errorf("packets to the zone 50 leave through the interface %d, want 51", got)
	}
}
