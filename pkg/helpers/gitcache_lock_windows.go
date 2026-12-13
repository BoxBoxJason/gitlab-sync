package helpers

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// lockFile takes an exclusive lock on file without waiting. It returns
// errLockHeld when another open file holds it.
//
//proof:cache/lock-excludes
func lockFile(file *os.File) error {
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})

	switch {
	case err == nil:
		return nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return errLockHeld
	default:
		return fmt.Errorf("LockFileEx: %w", err)
	}
}

// unlockFile releases the lock lockFile took on file.
func unlockFile(file *os.File) error {
	err := windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &windows.Overlapped{})
	if err != nil {
		return fmt.Errorf("UnlockFileEx: %w", err)
	}

	return nil
}
