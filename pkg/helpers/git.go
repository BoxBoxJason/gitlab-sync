package helpers

import (
	"fmt"
	nethttp "net/http"
	"os"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"go.uber.org/zap"
)

const (
	// DefaultGitUser is the user name used for git operations over SSH and HTTP.
	DefaultGitUser = "git"
	// mirrorRefSpec force-maps every ref - branches, tags, everything under
	// refs/ - onto the same name on the other side. Pushes do not use it: see
	// pushableRefSpecs.
	mirrorRefSpec = "+refs/*:refs/*"
	// mirrorFetchRefSpec is the same mapping without the force marker; a fetch
	// forces its updates through FetchOptions.Force instead.
	//
	// The distinction is not cosmetic. Pruning makes go-git reverse the refspec
	// to work out which local refs the remote no longer has, and RefSpec.Reverse
	// only swaps the two halves around the colon: "+refs/*:refs/*" reverses to
	// the malformed "refs/*:+refs/*", whose destination pattern then expands to
	// "+refs/heads/main". Nothing ever matches that, so a pruning fetch with a
	// forced refspec deletes every local ref instead of the missing ones.
	mirrorFetchRefSpec = "refs/*:refs/*"
	// destinationRemoteName names the in-memory remote a mirroring push goes
	// through. It is never written to the repository configuration, which keeps
	// a cached clone free of destination-specific state.
	destinationRemoteName = "destination"

	// The GitLab push options below keep a mirroring push from running CI on the
	// destination. go-git always sends push options as "key=value"; GitLab reads
	// the empty value as true and ignores the keys it does not know, so each one
	// is safe to send to any GitLab version.

	// ciSkipPushOption (`git push -o ci.skip`) is honoured by every GitLab version
	// with push options, but GitLab still records one "skipped" pipeline per
	// updated ref when the project has a CI configuration.
	ciSkipPushOption = "ci.skip"
	// ciNoPipelinePushOption keeps the pipeline from being created at all. GitLab
	// checks it before ci.skip, but only from 18.11 and when the
	// ci_no_pipeline_push_option feature flag is enabled on the instance.
	ciNoPipelinePushOption = "ci.no_pipeline"
	// integrationsSkipCIPushOption keeps the CI integrations (Jenkins, ...) from
	// being triggered, which ci.skip does not cover.
	integrationsSkipCIPushOption = "integrations.skip_ci"
)

// MirrorPushOptions tunes the push of a mirroring run.
type MirrorPushOptions struct {
	// Gate, when not nil, has the destination accept the branches the push
	// overwrites or deletes (see BranchGate).
	Gate BranchGate
	// SkipPipelines asks the destination GitLab not to run CI/CD (pipelines and
	// CI integrations) for the branches and tags the push updates.
	SkipPipelines bool
	// KeepStaleRefs leaves in place the destination branches and tags the source
	// does not hold, instead of deleting them. The refs the source holds are still
	// force-pushed, so a destination branch sharing its name with a source branch
	// is overwritten either way.
	KeepStaleRefs bool
}

// skipPipelinesGitOptions are the push options of a push that must not run CI.
// They are shared by every push and must never be modified.
//
//nolint:gochecknoglobals // read-only, shared to avoid rebuilding it on every push
var skipPipelinesGitOptions = map[string]string{
	ciSkipPushOption:             "",
	ciNoPipelinePushOption:       "",
	integrationsSkipCIPushOption: "",
}

// gitOptions returns the push options a mirroring push carries.
//
// A server that does not advertise the push-options capability never receives
// them (go-git drops them), so they are harmless for non-GitLab destinations.
func (o MirrorPushOptions) gitOptions() map[string]string {
	if !o.SkipPipelines {
		return nil
	}

	return skipPipelinesGitOptions
}

// holdSlot takes a slot with acquireSlot and returns the function releasing it.
// A nil acquireSlot means no bound.
func holdSlot(acquireSlot func() (release func())) func() {
	if acquireSlot == nil {
		return func() {}
	}

	return acquireSlot()
}

func cleanupTempDir(path string) {
	removeErr := os.RemoveAll(path)
	if removeErr != nil {
		zap.L().Warn("failed to remove temporary directory", zap.String("path", path), zap.Error(removeErr))
	}
}

// MirrorRepo makes the destination an exact copy of the source repository:
// it clones the source as a bare repo and force-pushes all refs (branches, tags
// and any other namespace GitLab accepts, see pushableRefSpecs) to the
// destination, deleting the destination branches and tags the source no longer
// has (unless pushOptions.KeepStaleRefs is set).
//
// It first lists the refs of both repositories: when the destination already
// holds what the push would leave it with (see refsInSync), nothing is cloned,
// fetched or pushed. That is what a run over an unchanged project costs: two ref
// listings instead of a transfer of the whole repository.
//
// When cache is nil the clone lands in a temporary directory that is removed
// before returning, so every run that has something to transfer downloads the
// whole history again. With a cache the bare clone is kept between runs at a
// location derived from the source URL and is refreshed with a pruning fetch,
// which leaves it an exact copy of the source without re-downloading what it
// already holds. Either way, only the namespaces a push carries are downloaded
// (see fetchRefSpecs).
//
// pushOptions tunes the push itself: with SkipPipelines, the destination GitLab
// is asked not to run CI for the branches and tags the mirroring updates; with
// KeepStaleRefs, the destination branches and tags the source does not hold are kept.
//
// slots, when not nil, bounds the ref listings and the transfers running at once
// (see MirrorSlots). With a cache, both are taken once the cache entry is locked,
// which keeps a mirroring that waits for another one on the same entry from
// holding a slot other repositories could use.
//
// The destination HEAD (its default branch) is not touched here: it cannot be set
// over the git transport, and the caller aligns it through the GitLab API when it
// syncs the project attributes.
func MirrorRepo(cache *GitCache, sourceURL, destinationURL string, pullAuth, pushAuth transport.AuthMethod, pushOptions MirrorPushOptions, slots *MirrorSlots) error {
	if cache != nil {
		return cache.mirrorRepo(sourceURL, destinationURL, pullAuth, pushAuth, pushOptions, slots)
	}

	probe := probeRefs(sourceURL, destinationURL, pullAuth, pushAuth, pushOptions, slots)
	if probe.upToDate {
		reportUpToDate(destinationURL)

		return nil
	}

	releaseSlot := slots.holdTransfer()
	defer releaseSlot()

	tmpDir, err := os.MkdirTemp("", "bare-mirror-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary directory: %w", err)
	}

	defer cleanupTempDir(tmpDir)

	zap.L().Debug("Cloning source repository", zap.String("sourceURL", sourceURL), zap.String("destinationURL", destinationURL))

	srcRepo, err := cloneBareMirror(tmpDir, sourceURL, pullAuth, fetchRefSpecs(probe.source))
	if err != nil {
		return err
	}

	return pushMirror(srcRepo, tmpDir, destinationURL, pushAuth, pushOptions)
}

// reportUpToDate records a mirroring that had nothing to transfer.
func reportUpToDate(destinationURL string) {
	zap.L().Debug("Destination repository already up to date, nothing to transfer", zap.String("destinationURL", destinationURL))
	gitStats.upToDate.Add(1)
	notifyRepoUpToDate()
}

// pushMirror force-pushes every ref of repo to destinationURL and, unless
// pushOptions.KeepStaleRefs is set, deletes the destination branches and tags
// that are not held locally, so the destination ends up an exact copy of what
// was cloned or fetched. pushOptions also decides the push options it carries
// (see MirrorPushOptions.gitOptions). A repo without any branch or tag is
// refused: mirroring an emptied source would delete the destination ones.
// The push goes through pushOptions.Gate, when there is one.
//
//proof:git/emptied-source-is-never-mirrored
func pushMirror(repo *git.Repository, gitDir, destinationURL string, pushAuth transport.AuthMethod, pushOptions MirrorPushOptions) error {
	err := refuseEmptiedSource(repo, destinationURL)
	if err != nil {
		return err
	}

	zap.L().Debug("Pushing to destination repository", zap.String("destinationURL", destinationURL))

	remote := git.NewRemote(repo.Storer, &config.RemoteConfig{
		Name: destinationRemoteName,
		URLs: []string{destinationURL},
	})

	return pushOptions.pushThroughGate(repo, remote, pushAuth, func(withheld []string) error {
		return pushHeldRefs(repo, remote, gitDir, destinationURL, pushAuth, pushOptions, withheld)
	})
}

// pushHeldRefs runs the push of pushMirror, and records it in the run statistics.
// It does not delete the withheld branches.
func pushHeldRefs(repo *git.Repository, remote *git.Remote, gitDir, destinationURL string, pushAuth transport.AuthMethod, pushOptions MirrorPushOptions, withheld []string) error {
	refSpecs, err := pushOptions.refSpecs(repo, remote, pushAuth, withheld)
	if err != nil {
		return err
	}

	start := time.Now()

	gitStats.pushes.Add(1)

	err = pushRefs(&pushRequest{
		remote:   remote,
		auth:     pushAuth,
		options:  pushOptions.gitOptions(),
		gitDir:   gitDir,
		url:      destinationURL,
		refSpecs: refSpecs,
	})

	notifyGitPush(time.Since(start), err)

	if err != nil {
		return fmt.Errorf("failed to push to destination repository: %w", err)
	}

	return nil
}

// BuildHTTPAuth creates an HTTP BasicAuth object using a username and token.
func BuildHTTPAuth(username, token string) transport.AuthMethod {
	if token == "" && username == "" {
		return nil
	}

	if strings.TrimSpace(username) == "" {
		username = DefaultGitUser
	}

	return &http.BasicAuth{
		Username: username,
		Password: token,
	}
}

// userAgentAuth sets the User-Agent of the git requests on top of an
// authentication: go-git has no other per-remote hook on the request headers.
type userAgentAuth struct {
	// auth is nil for anonymous access.
	auth      http.AuthMethod
	userAgent string
}

// WithUserAgent makes the git requests authenticated with auth, which may be nil,
// carry userAgent. An empty userAgent, or a non HTTP auth, leaves auth unchanged.
func WithUserAgent(auth transport.AuthMethod, userAgent string) transport.AuthMethod {
	httpAuth, isHTTP := auth.(http.AuthMethod)
	if userAgent == "" || (auth != nil && !isHTTP) {
		return auth
	}

	return &userAgentAuth{auth: httpAuth, userAgent: userAgent}
}

// SetAuth implements http.AuthMethod.
func (a *userAgentAuth) SetAuth(request *nethttp.Request) {
	if a.auth != nil {
		a.auth.SetAuth(request)
	}

	request.Header.Set("User-Agent", a.userAgent)
}

// Name implements transport.AuthMethod.
func (a *userAgentAuth) Name() string {
	if a.auth == nil {
		return "http-user-agent"
	}

	return a.auth.Name()
}

// String implements transport.AuthMethod, without revealing the credentials.
func (a *userAgentAuth) String() string {
	if a.auth == nil {
		return a.Name()
	}

	return a.auth.String()
}
