//proof:target pkg/helpers

package helpers

import (
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// lockProofPath names the lock file in the environment of a contender.
	lockProofPath = "GITLAB_SYNC_PROOF_LOCK"
	// lockProofDies has a contender die while it holds the lock.
	lockProofDies = "GITLAB_SYNC_PROOF_LOCK_DIES"
)

// TestProofLockExcludes has processes contend for one lock file, some of them killed while they hold it. No holder
// sees another one, and once they are all gone the lock is free at once.
func TestProofLockExcludes(t *testing.T) {
	if path := os.Getenv(lockProofPath); path != "" {
		contendForLock(t, path, os.Getenv(lockProofDies) != "")

		return
	}

	t.Parallel()

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	for round := range 8 {
		path := filepath.Join(t.TempDir(), "repo.git"+cacheLockSuffix)

		var contenders sync.WaitGroup

		for contender := range 8 {
			dies := contender%2 == 0

			contenders.Go(func() {
				command := exec.CommandContext(t.Context(), executable, "-test.run=^TestProofLockExcludes$", "-test.count=1")
				command.Env = append(os.Environ(), lockProofPath+"="+path)

				if dies {
					command.Env = append(command.Env, lockProofDies+"=1")
				}

				output, err := command.CombinedOutput()
				if dies != (err != nil) || strings.Contains(string(output), "FAIL") {
					t.Errorf("round %d: contender killed: %t, ended with %v\n%s", round, dies, err, output)
				}
			})
		}

		contenders.Wait()

		lock, err := acquireFileLock(path, 0)
		if err != nil {
			t.Fatalf("round %d: the lock outlived its holders: %v", round, err)
		}

		if _, err = acquireFileLock(path, 0); !errors.Is(err, errLockBusy) {
			t.Fatalf("round %d: a held lock was taken: %v", round, err)
		}

		lock.release()

		lock, err = acquireFileLock(path, 0)
		if err != nil {
			t.Fatalf("round %d: a released lock was not free: %v", round, err)
		}

		lock.release()
	}
}

// contendForLock takes the lock 30 times. While it holds it, the owner file must keep the process ID it wrote there.
func contendForLock(t *testing.T, path string, dies bool) {
	t.Helper()

	owner, pid := path+".owner", strconv.Itoa(os.Getpid())
	last := rand.IntN(30)

	for turn := range 30 {
		lock, err := acquireFileLock(path, 0)
		for errors.Is(err, errLockBusy) {
			time.Sleep(50 * time.Microsecond)

			lock, err = acquireFileLock(path, 0)
		}

		if err != nil {
			t.Fatal(err)
		}

		if err = os.WriteFile(owner, []byte(pid), 0o600); err != nil {
			t.Fatal(err)
		}

		if dies && turn == last {
			self, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}

			_ = self.Kill()

			select {}
		}

		time.Sleep(time.Duration(rand.IntN(200)) * time.Microsecond)

		held, err := os.ReadFile(owner)
		if err != nil || string(held) != pid {
			t.Fatalf("process %s holds the lock along with %s (%v)", pid, held, err)
		}

		lock.release()
	}
}
