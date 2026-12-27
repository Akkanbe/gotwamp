//go:build !linux

//declscope:namespace peercred

package daemon

import "net"

// peerUser is known on Linux only.
//
//declscope:shared // access.go identifies the clients of the socket with it
func peerUser(*net.UnixConn) string { return "" }
