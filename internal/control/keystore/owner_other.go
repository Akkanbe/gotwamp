//go:build !unix

//declscope:namespace secretfile

package keystore

import "io/fs"

// secretOwner knows no owner off unix; gotwamp targets Linux (SPEC §2.2).
func secretOwner(fs.FileInfo) (uid int, ok bool) { return 0, false }
