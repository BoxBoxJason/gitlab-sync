package mirroring

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// errInterrupted refuses to open a protected branch once the process was asked to stop.
var errInterrupted = errors.New("the run is being interrupted")

// signalExitBase is added to the number of the signal that ends a process to make its exit code.
const signalExitBase = 128

// openedRule is a branch protection rule the run allowed force pushes on.
type openedRule struct {
	project string
	name    string
	id      int64
}

// openedProtections holds the branch protection rules left to restore. The lock is held during the requests, so that
// a rule is never opened or restored behind the back of an interruption.
type openedProtections struct {
	destination *GitlabInstance
	rules       map[openedRule]struct{}
	// failures are the errors of the restorations that failed.
	failures    []error
	mu          sync.Mutex
	interrupted bool
}

// overwriteProtectedBranches applies --overwrite-protected-branches, which only concerns the pushes of gitlab-sync, not
// pull mirroring. The function it returns ends the handling of the signals that would leave a branch open.
func (g *GitlabInstance) overwriteProtectedBranches(args *mirrorcfg.ParserArgs) func() {
	if !args.OverwriteProtectedBranches || g.PullMirrorAvailable {
		return func() {}
	}

	g.protections = &openedProtections{destination: g, rules: make(map[openedRule]struct{})}

	return g.protections.restoreOnSignal(os.Exit)
}

// open allows force pushes on the rule of a project, which must not allow them yet. The rule is left to restore unless
// GitLab refused the change and the rule still refuses force pushes.
//
//proof:concurrency/no-deadlock
//proof:protections/settings-are-restored
func (o *openedProtections) open(project *gitlab.Project, name string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.interrupted {
		return errInterrupted
	}

	zap.L().Info("Allowing force pushes on a protected branch while pushing", zap.String("project", project.PathWithNamespace), zap.String("rule", name))

	rule := openedRule{id: project.ID, project: project.PathWithNamespace, name: name}
	o.rules[rule] = struct{}{}

	err := o.setForcePush(rule, true)
	if err == nil {
		return nil
	}

	if refused(err) && o.refusesForcePush(rule) {
		delete(o.rules, rule)
	}

	return fmt.Errorf("failed to allow force pushes on the protected branch %s of %s: %w", name, project.PathWithNamespace, err)
}

// restoreProject disallows force pushes again on the rules opened for a project.
//
//proof:protections/settings-are-restored
func (o *openedProtections) restoreProject(project *gitlab.Project) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	return blockingJoin(o.restoreRules(func(rule openedRule) bool { return rule.id == project.ID }))
}

// interrupt disallows force pushes again on every opened rule, and refuses to open others from then on. The error holds
// every restoration that failed during the run, as the process exits before the callers of restoreProject may report theirs.
//
//proof:protections/settings-are-restored
func (o *openedProtections) interrupt() error {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.interrupted = true

	o.restoreRules(func(openedRule) bool { return true })

	return blockingJoin(o.failures)
}

// restoreRules restores the opened rules that selected accepts, and returns the failures. The caller holds the lock.
func (o *openedProtections) restoreRules(selected func(openedRule) bool) []error {
	var errs []error

	for rule := range o.rules {
		if !selected(rule) {
			continue
		}

		delete(o.rules, rule)

		err := o.setForcePush(rule, false)
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to restore the protected branch %s of %s, turn off \"Allowed to force push\" on it by hand: %w", rule.name, rule.project, err))
		}
	}

	o.failures = append(o.failures, errs...)

	return errs
}

// blockingJoin joins errs into a blocking error, nil when there are none.
func blockingJoin(errs []error) error {
	if len(errs) == 0 {
		return nil
	}

	return helpers.NewBlocking(errors.Join(errs...)) //nolint:wrapcheck // sets the severity of errors already wrapped
}

func (o *openedProtections) setForcePush(rule openedRule, allowed bool) error {
	_, _, err := o.destination.Gitlab.ProtectedBranches.UpdateProtectedBranch(rule.id, rule.name, &gitlab.UpdateProtectedBranchOptions{AllowForcePush: &allowed})

	return err //nolint:wrapcheck // wrapped by the callers
}

// refusesForcePush reads rule again and tells whether it does not allow force pushes. A rule the project does not have
// allows none, and a rule that cannot be read may allow them.
func (o *openedProtections) refusesForcePush(rule openedRule) bool {
	current, _, err := o.destination.Gitlab.ProtectedBranches.GetProtectedBranch(rule.id, rule.name)
	if err != nil {
		return gitlab.StatusCode(err) == http.StatusNotFound
	}

	return !current.AllowForcePush
}

// refused tells whether err is an answer of GitLab refusing a request. An earlier attempt of the same request, retried
// after a server error, may still have been applied.
func refused(err error) bool {
	status := gitlab.StatusCode(err)

	return status != 0 && status < http.StatusInternalServerError
}

// restoreOnSignal has an interruption, termination or hangup signal restore the opened rules, then call exit. A second
// signal stops the process at once. A hangup the process ignores (nohup) stays ignored. The function returned stops
// listening, once the handling of a signal already received is over.
func (o *openedProtections) restoreOnSignal(exit func(code int)) func() {
	signals := make(chan os.Signal, 1)
	done := make(chan struct{})
	finished := make(chan struct{})

	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	if !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(signals, syscall.SIGHUP)
	}

	go func() {
		defer close(finished)

		select {
		case received := <-signals:
			signal.Stop(signals)
			zap.L().Warn("Interrupted, restoring the protected branches before stopping", zap.Stringer("signal", received))
			helpers.Report(o.interrupt())
			exit(signalExitCode(received))
		case <-done:
		}
	}()

	return func() {
		signal.Stop(signals)
		close(done)
		<-finished
	}
}

// signalExitCode returns the exit code of a process that a signal ended.
func signalExitCode(received os.Signal) int {
	number, ok := received.(syscall.Signal)
	if !ok {
		return helpers.ExitBlocking
	}

	return signalExitBase + int(number)
}
