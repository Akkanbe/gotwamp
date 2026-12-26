//go:build load && linux

package load

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// socketDrops returns how many datagrams the kernel dropped on the IPv4 UDP
// socket bound to port because its receive buffer was full: the drops column
// of /proc/net/udp, the counter SO_RXQ_OVFL reports, read without touching
// the socket.
//
//declscope:shared // read for the reflector's socket and for the generator's
func socketDrops(port uint16) uint64 {
	b, err := os.ReadFile("/proc/net/udp")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 13 {
			continue
		}
		_, hexPort, _ := strings.Cut(f[1], ":")
		if p, err := strconv.ParseUint(hexPort, 16, 16); err != nil || uint16(p) != port {
			continue
		}
		n, _ := strconv.ParseUint(f[len(f)-1], 10, 64)
		return n
	}
	return 0
}

// receiveBuffer returns the SO_RCVBUF in effect on this process's UDP socket
// bound to port, or 0. It is twice the size asked for or net.core.rmem_max,
// whichever is smaller: the kernel doubles it for its own bookkeeping.
//
//declscope:shared // TestLoadLight logs the reflector's
func receiveBuffer(port uint16) int {
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return 0
	}
	for _, e := range ents {
		fd, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		sa, err := unix.Getsockname(fd)
		if in, ok := sa.(*unix.SockaddrInet4); err != nil || !ok || in.Port != int(port) {
			continue
		}
		n, _ := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF)
		return n
	}
	return 0
}
