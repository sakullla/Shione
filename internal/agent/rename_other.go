//go:build !windows

package agent

// isTransientRenameError is always false off Windows: rename replaces a file
// atomically even while readers hold it open.
func isTransientRenameError(error) bool { return false }
