//declscope:namespace peercred

package daemon

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// peerUser names the user at the other end of a connection over the Unix
// domain socket, as the kernel recorded it when the client connected.
//
//declscope:shared // access.go identifies the clients of the socket with it
func peerUser(c *net.UnixConn) string {
	raw, err := c.SyscallConn()
	if err != nil {
		return ""
	}
	var cred *unix.Ucred
	if cerr := raw.Control(func(fd uintptr) {
		cred, err = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) //nolint:gosec // G115: a descriptor
	}); cerr != nil || err != nil {
		return ""
	}
	return fmt.Sprintf("uid:%d", cred.Uid)
}
