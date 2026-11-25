//go:build windows

package holder

import (
	"os"
	"syscall"
)

// errorSharingViolation is Windows' ERROR_SHARING_VIOLATION (32). Go's
// syscall package does not export it, so it is spelled out here.
const errorSharingViolation syscall.Errno = 32

// openLockFile opens the lock file with NO sharing. Windows enforces
// exclusivity at CreateFile time, so a second holder's open fails with
// ERROR_SHARING_VIOLATION — no lock bytes, no PID parsing, and the
// kernel drops the handle when the process dies.
func openLockFile(path string) (*os.File, bool, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, false, err
	}
	h, err := syscall.CreateFile(
		p,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, // share mode 0: exclusive
		nil,
		syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		if err == errorSharingViolation {
			return nil, false, nil
		}
		return nil, false, err
	}
	return os.NewFile(uintptr(h), path), true, nil
}
