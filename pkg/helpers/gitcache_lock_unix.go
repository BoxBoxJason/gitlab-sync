//go:build unix

package helpers

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// lockFile takes an exclusive lock on file without waiting. It returns
// errLockHeld when another open file holds it.
//
//proof:cache/lock-excludes
func lockFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)

	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.EWOULDBLOCK):
		return errLockHeld
	default:
		return fmt.Errorf("flock: %w", err)
	}
}

// unlockFile releases the lock lockFile took on file.
func unlockFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	if err != nil {
		return fmt.Errorf("flock: %w", err)
	}

	return nil
}
