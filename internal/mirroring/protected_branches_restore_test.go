package mirroring

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// TestRestoreOnSignal checks that a signal restores the opened rules before the exit, and that none opens afterwards.
func TestRestoreOnSignal(t *testing.T) { //nolint:paralleltest // signals the test process and reports to the process-wide tally
	served, instance := serveProtectedProject(t, map[string]bool{"main": false, "dev": false})
	exited := make(chan int, 1)

	stop := instance.protections.restoreOnSignal(func(code int) { exited <- code })
	defer stop()

	err := instance.protections.open(testProject, "main")
	if err != nil {
		t.Fatal(err)
	}

	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}

	err = process.Signal(syscall.SIGTERM)
	if err != nil {
		t.Fatal(err)
	}

	select {
	case code := <-exited:
		if want := signalExitBase + int(syscall.SIGTERM); code != want {
			t.Errorf("exit code = %d, want %d", code, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the signal did not end the run")
	}

	err = instance.protections.open(testProject, "dev")
	if !errors.Is(err, errInterrupted) {
		t.Errorf("open() after the signal = %v, want %v", err, errInterrupted)
	}

	served.check(t, []string{"main true", "main false"}, map[string]bool{"main": false, "dev": false})
}

// TestOpenRefusedAfterRetry checks that a rule opened by an attempt without a clear answer is restored when the retry is
// refused.
func TestOpenRefusedAfterRetry(t *testing.T) {
	t.Parallel()

	served, instance := serveProtectedProject(t, map[string]bool{"main": false})
	served.answers["main true"] = []int{http.StatusBadGateway, http.StatusForbidden}

	retrying, err := NewGitlabInstance(&GitlabInstanceOpts{GitlabURL: instance.Gitlab.BaseURL().String(), GitlabToken: "test-token", Role: RoleDestination, MaxRetries: 1})
	if err != nil {
		t.Fatal(err)
	}

	instance.protections.destination = retrying

	err = instance.protections.open(testProject, "main")
	if err == nil {
		t.Error("open() succeeded, want the refusal")
	}

	err = instance.protections.restoreProject(testProject)
	if err != nil {
		t.Errorf("restoreProject() error = %v", err)
	}

	served.check(t, []string{"main true", "main true", "main false"}, map[string]bool{"main": false})
}

func TestOverwriteProtectedBranches(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ asked, pullMirror, want bool }{{false, false, false}, {true, false, true}, {true, true, false}} {
		instance := &GitlabInstance{PullMirrorAvailable: tt.pullMirror}

		instance.overwriteProtectedBranches(&mirrorcfg.ParserArgs{OverwriteProtectedBranches: tt.asked})()

		if got := instance.protections != nil; got != tt.want {
			t.Errorf("asked %t with pull mirroring %t: protections kept = %t, want %t", tt.asked, tt.pullMirror, got, tt.want)
		}
	}
}

// TestInterruptReportsEarlierFailures checks that an interruption reports a restoration that failed before it, which
// the caller of restoreProject may not have reported yet.
func TestInterruptReportsEarlierFailures(t *testing.T) {
	t.Parallel()

	served, instance := serveProtectedProject(t, map[string]bool{"main": false})
	served.answers["main false"] = []int{http.StatusForbidden}

	err := instance.protections.open(testProject, "main")
	if err != nil {
		t.Fatal(err)
	}

	err = instance.protections.restoreProject(testProject)
	if err == nil {
		t.Fatal("restoreProject() succeeded, want the refusal")
	}

	err = instance.protections.interrupt()
	if err == nil || !strings.Contains(err.Error(), "protected branch main") || helpers.SeverityOf(err) != helpers.SeverityBlocking {
		t.Errorf("interrupt() = %v, want a blocking error naming the branch", err)
	}

	served.check(t, []string{"main true", "main false"}, map[string]bool{"main": true})
}
