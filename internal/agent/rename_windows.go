//go:build windows

package agent

import (
	"errors"
	"syscall"
)

// Windows error codes returned while another handle keeps the destination
// open without FILE_SHARE_DELETE.
const (
	errorAccessDenied     syscall.Errno = 5
	errorSharingViolation syscall.Errno = 32
	errorLockViolation    syscall.Errno = 33
)

// isTransientRenameError reports whether a rename failed only because the
// destination is momentarily held open by a reader.
func isTransientRenameError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case errorAccessDenied, errorSharingViolation, errorLockViolation:
		return true
	}
	return false
}
