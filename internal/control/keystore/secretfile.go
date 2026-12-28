package keystore

import (
	"crypto/tls"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// maxSecretFile is the size in octets above which a file of secrets is
// refused: one that large is another file, named by mistake.
const maxSecretFile = 1 << 20

// packageUser is the user the packages create to run gotwampd.
const packageUser = "gotwamp"

// lookupUser is user.Lookup; tests replace it.
var lookupUser = user.Lookup

// ReadSecretFile returns the content of a private key or a file of shared
// secrets. It refuses one that is neither a regular file nor a pipe, that
// others than its owner may read (mode beyond 0600) or that is larger than
// 1 MiB. A pipe is what a shell passes for --keys-file <(command), which keeps
// the secret off the disk; a configuration cannot name one (CheckSecretFile).
//
// The checks are made on the descriptor that is then read, so that they hold
// for the octets returned even if another file takes the place of path in
// between. Symbolic links are followed (Kubernetes mounts secrets through
// them): what counts is the file they lead to.
func ReadSecretFile(path string) ([]byte, error) {
	// O_NONBLOCK, as opening a FIFO would else wait for its writer. Reading
	// one waits for what its writer sends, and ends at once without a writer.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: the path comes from the operator
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readSecret(f, path)
}

// readSecret checks and reads the open file f, which was at path.
func readSecret(f *os.File, path string) ([]byte, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := checkSecret(path, fi, true); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSecretFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSecretFile { // it has grown since
		return nil, secretTooLarge(path)
	}
	return b, nil
}

// CheckSecretFile tells beforehand whether ReadSecretFile would refuse the
// file at path, for the validation of a configuration that names it, and
// refuses a pipe as well: a configuration is read again and again, and a FIFO
// has its content once. It does not open the file, which whoever validates
// may not be allowed to read.
//
// The warning is about a file that someone else than root, the user of this
// process and the user of the packages owns, who can change it. It is empty
// where there is nothing to say, or no owner.
func CheckSecretFile(path string) (warning string, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if err := checkSecret(path, fi, false); err != nil {
		return "", err
	}
	uid, ok := secretOwner(fi)
	if !ok || uid == 0 || uid == os.Geteuid() {
		return "", nil
	}
	// gotwamp config validate runs as root or as an operator, and the keys of
	// an installed gotwampd belong to the user of the packages.
	if u, err := lookupUser(packageUser); err == nil && u.Uid == strconv.Itoa(uid) {
		return "", nil
	}
	return fmt.Sprintf("%s is owned by uid %d, which is neither root nor the user of this process (uid %d): its owner can change it", path, uid, os.Geteuid()), nil
}

// checkSecret applies the rules for a file of secrets to fi, what path is.
// A pipe passes only with pipe set.
func checkSecret(path string, fi fs.FileInfo, pipe bool) error {
	if !fi.Mode().IsRegular() && (!pipe || fi.Mode()&fs.ModeNamedPipe == 0) {
		return fmt.Errorf("%s is not a regular file; a secret must be in one", path)
	}
	if mode := fi.Mode().Perm(); mode&0o077 != 0 {
		return fmt.Errorf("%s has mode %v; a secret must be readable by its owner only (0600 or less)", path, mode)
	}
	if fi.Size() > maxSecretFile {
		return secretTooLarge(path)
	}
	return nil
}

func secretTooLarge(path string) error {
	return fmt.Errorf("%s is larger than 1MiB, the limit for a file of secrets", path)
}

// LoadKeyPair is tls.LoadX509KeyPair, with the private key read by
// ReadSecretFile.
func LoadKeyPair(certFile, keyFile string) (tls.Certificate, error) {
	cert, err := os.ReadFile(certFile) //nolint:gosec // G304: the path comes from the operator's configuration
	if err != nil {
		return tls.Certificate{}, err
	}
	key, err := ReadSecretFile(keyFile)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(cert, key)
}
