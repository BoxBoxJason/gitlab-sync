package helpers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.uber.org/zap"
)

// lock takes the lock on an entry, waiting up to lockWaitTimeout for whoever
// holds it. The returned function releases it.
func (c *GitCache) lock(repoPath string) (func(), error) {
	release, err := c.acquireLock(repoPath, lockWaitTimeout)

	if errors.Is(err, errLockBusy) {
		return nil, fmt.Errorf("timed out after %s waiting for the cache lock on %q", lockWaitTimeout, repoPath)
	}

	if err != nil {
		return nil, err
	}

	return release, nil
}

// tryLock takes the lock on an entry only if it is free right now, reporting
// whether it succeeded.
func (c *GitCache) tryLock(repoPath string) (func(), bool) {
	release, err := c.acquireLock(repoPath, 0)
	if err != nil {
		if !errors.Is(err, errLockBusy) {
			zap.L().Debug("Failed to lock a cache entry", zap.String("path", repoPath), zap.Error(err))
		}

		return nil, false
	}

	return release, true
}

// acquireLock takes both halves of an entry's lock: a mutex serialising the
// goroutines of this run, and a lock file keeping concurrent runs - CI jobs
// sharing a cache volume, an overlapping cron - out of the same entry.
//
// A timeout of zero makes it a single attempt. errLockBusy is returned when the
// lock is held by someone else.
func (c *GitCache) acquireLock(repoPath string, timeout time.Duration) (func(), error) {
	value, _ := c.locks.LoadOrStore(repoPath, &sync.Mutex{})

	mutex, ok := value.(*sync.Mutex)
	if !ok {
		return nil, fmt.Errorf("the cache lock on %q has an unexpected type %T", repoPath, value)
	}

	if timeout <= 0 {
		if !mutex.TryLock() {
			return nil, errLockBusy
		}
	} else {
		mutex.Lock()
	}

	lock, err := acquireFileLock(repoPath+cacheLockSuffix, timeout)
	if err != nil {
		mutex.Unlock()

		return nil, err
	}

	return func() {
		lock.release()
		mutex.Unlock()
	}, nil
}

// fileLock is an advisory cross-process lock held on an open file. The operating
// system releases it when the holder exits, however it exits. The file itself
// stays in the cache: removing it would let two runs lock two different files.
type fileLock struct {
	file *os.File
}

// acquireFileLock locks the file at path, creating it when needed, and waits up
// to timeout for another holder to release it. errLockBusy is returned when it
// stays held.
//
//proof:cache/lock-excludes
func acquireFileLock(path string, timeout time.Duration) (*fileLock, error) {
	parent := filepath.Dir(path)

	err := os.MkdirAll(parent, cacheDirPermission)
	if err != nil {
		return nil, fmt.Errorf("failed to create the cache directory %q: %w", parent, err)
	}

	//nolint:gosec // the path is the operator's own cache directory, and nothing is read from the file
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, cacheFilePermission)
	if err != nil {
		return nil, fmt.Errorf("failed to open the cache lock file %q: %w", path, err)
	}

	deadline := time.Now().Add(timeout)

	for {
		err = lockFile(file)
		if err == nil {
			return &fileLock{file: file}, nil
		}

		if errors.Is(err, errLockHeld) {
			if time.Now().Before(deadline) {
				time.Sleep(lockPollInterval)

				continue
			}

			err = errLockBusy
		} else {
			err = fmt.Errorf("failed to lock the cache lock file %q: %w", path, err)
		}

		closeLockFile(file)

		return nil, err
	}
}

// release unlocks and closes the file. Unlocking first matters: a child process
// being started shares the open file until it execs.
//
//proof:cache/lock-excludes
func (l *fileLock) release() {
	err := unlockFile(l.file)
	if err != nil {
		zap.L().Warn("Failed to unlock the cache lock file", zap.String("path", l.file.Name()), zap.Error(err))
	}

	closeLockFile(l.file)
}

func closeLockFile(file *os.File) {
	err := file.Close()
	if err != nil {
		zap.L().Warn("Failed to close the cache lock file", zap.String("path", file.Name()), zap.Error(err))
	}
}
