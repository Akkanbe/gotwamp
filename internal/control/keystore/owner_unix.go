//go:build unix

//declscope:namespace secretfile

package keystore

import (
	"io/fs"
	"syscall"
)

// secretOwner returns the user ID of the owner of a file.
func secretOwner(fi fs.FileInfo) (uid int, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
