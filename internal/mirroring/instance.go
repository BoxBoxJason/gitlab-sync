package mirroring

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"

	"github.com/Masterminds/semver/v3"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/hashicorp/go-retryablehttp"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.opentelemetry.io/otel"
	"go.uber.org/zap"
)

const (
	// InstanceSemverThreshold is the first GitLab version supporting pull mirroring.
	InstanceSemverThreshold = "17.6"
	// UltimatePlan is the GitLab ultimate plan name.
	UltimatePlan = "ultimate"
	// PremiumPlan is the GitLab premium plan name.
	PremiumPlan      = "premium"
	fetchWorkerCount = 2
	// maxRedirects mirrors the net/http default redirect limit.
	maxRedirects = 10
)

// stripTokenOnCrossHostRedirect keeps the instance token from following a redirect
// to another host. net/http only drops Authorization and Cookie there (and keeps them
// for subdomains), so the Private-Token header the client sets would otherwise reach
// whatever host the instance redirects to - a release asset download, for instance,
// is redirected to the URL of the release link, which can be anything.
func stripTokenOnCrossHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("stopped after 10 redirects")
	}

	if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		req.Header.Del(gitlab.AccessTokenHeaderName)
		req.Header.Del("Authorization")
		req.Header.Del("Job-Token")
	}

	return nil
}

// GitlabInstance is a GitLab instance (source or destination) with its API client, git access and caches.
type GitlabInstance struct {
	GitAuth  transport.AuthMethod
	Gitlab   *gitlab.Client
	GitCache *helpers.GitCache
	// assetTransfers bounds how many release asset files are transferred at once
	// (see acquireAssetTransfer). A nil channel means no bound.
	assetTransfers chan struct{}
	// gitSlots bounds the repositories cloned and pushed at once, probeSlots the
	// ones having their refs compared. A nil channel means no bound.
	gitSlots, probeSlots chan struct{}
	// requests counts the API requests sent, for the run summary. Nil when not counted.
	requests     *requestCounter
	Projects     map[string]*gitlab.Project
	Groups       map[string]*gitlab.Group
	Role         string
	InstanceSize string
	UserID       int64
	muProjects   sync.RWMutex
	muGroups     sync.RWMutex
	// muEnsureGroups serializes the creation of missing parent groups (see EnsureParentNamespaceID).
	muEnsureGroups      sync.Mutex
	PullMirrorAvailable bool
}

// GitlabInstanceOpts holds the options used to create a GitlabInstance.
type GitlabInstanceOpts struct {
	// apiSlots, when set, are the API request slots shared with another instance
	// of the same server (see sharedAPISlots); its capacity replaces APIConcurrency.
	apiSlots     chan struct{}
	GitlabURL    string
	GitlabToken  string
	Role         string
	InstanceSize string
	// UserAgent is sent with every API and git request. Empty keeps the library defaults.
	UserAgent  string
	MaxRetries int
	// APIConcurrency bounds the API requests in flight at once. Zero or less means no bound.
	APIConcurrency int
	// GitConcurrency bounds the git clones and pushes running at once. Zero or less means no bound.
	// Only the destination instance needs it: it runs every clone and push (see MirrorProjectGit).
	GitConcurrency int
}

// NewGitlabInstance creates a new GitlabInstance with the provided parameters
// and initializes the GitLab client with a custom HTTP client.
func NewGitlabInstance(initArgs *GitlabInstanceOpts) (*GitlabInstance, error) {
	// Times every API attempt and counts the retries, for this instance role.
	// The interceptor wraps the leaf transport when the client is built, so the
	// concurrency limiter added afterwards (limitConcurrency) sits outside it: the
	// request duration excludes the wait for a slot, which is measured apart.
	apiMetrics := telemetry.NewAPIInstrumentation(otel.GetMeterProvider(), initArgs.Role)

	clientOpts := []gitlab.ClientOptionFunc{
		gitlab.WithBaseURL(initArgs.GitlabURL),
		gitlab.WithCustomRetryMax(initArgs.MaxRetries),
		gitlab.WithCustomBackoff(retryablehttp.DefaultBackoff),
		gitlab.WithInterceptor(apiMetrics.Interceptor),
		gitlab.WithRequestLogHook(apiMetrics.RetryHook),
	}
	if initArgs.UserAgent != "" {
		clientOpts = append(clientOpts, gitlab.WithUserAgent(initArgs.UserAgent))
	}

	// Initialize the GitLab client with the custom HTTP client
	gitlabClient, err := gitlab.NewClient(initArgs.GitlabToken, clientOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize GitLab client: %w", err)
	}

	gitlabClient.HTTPClient().CheckRedirect = stripTokenOnCrossHostRedirect

	gitlabInstance := &GitlabInstance{
		Gitlab:       gitlabClient,
		Projects:     make(map[string]*gitlab.Project),
		Groups:       make(map[string]*gitlab.Group),
		Role:         initArgs.Role,
		InstanceSize: initArgs.InstanceSize,
		GitAuth:      helpers.WithUserAgent(helpers.BuildHTTPAuth("", initArgs.GitlabToken), initArgs.UserAgent),

		assetTransfers: make(chan struct{}, releaseAssetTransferWorkers),
	}

	gitlabInstance.countRequests() // under the limiter: counted once sent, retries included
	gitlabInstance.limitConcurrency(initArgs, apiMetrics.RecordSlotWait)

	if initArgs.GitlabToken != "" {
		// Get the current user ID
		user, _, userErr := gitlabClient.Users.CurrentUser()
		if userErr != nil {
			return nil, fmt.Errorf("failed to get current user: %w", userErr)
		}

		gitlabInstance.UserID = user.ID
	}

	return gitlabInstance, nil
}

// AddProject adds a project to the GitLabInstance
// with the given projectPath and project object.
// It uses a mutex to ensure thread-safe access to the Projects map.
func (g *GitlabInstance) AddProject(project *gitlab.Project) {
	g.muProjects.Lock()
	defer g.muProjects.Unlock()

	g.Projects[project.PathWithNamespace] = project
}

// GetProject retrieves a project from the GitLabInstance
// using the given projectPath.
// It uses a read lock to ensure thread-safe access to the Projects map.
// If the project is not found, it returns nil.
func (g *GitlabInstance) GetProject(projectPath string) *gitlab.Project {
	g.muProjects.RLock()
	defer g.muProjects.RUnlock()

	return g.Projects[projectPath]
}

// AddGroup adds a group to the GitLabInstance
// with the given groupPath and group object.
// It uses a mutex to ensure thread-safe access to the Groups map.
func (g *GitlabInstance) AddGroup(group *gitlab.Group) {
	g.muGroups.Lock()
	defer g.muGroups.Unlock()

	g.Groups[group.FullPath] = group
}

// GetGroup retrieves a group from the GitLabInstance
// using the given groupPath.
// It uses a read lock to ensure thread-safe access to the Groups map.
// If the group is not found, it returns nil.
func (g *GitlabInstance) GetGroup(groupPath string) *gitlab.Group {
	g.muGroups.RLock()
	defer g.muGroups.RUnlock()

	return g.Groups[groupPath]
}

// GroupsLen returns the number of groups currently cached in the GitLabInstance.
// It uses a read lock to ensure thread-safe access to the Groups map.
func (g *GitlabInstance) GroupsLen() int {
	g.muGroups.RLock()
	defer g.muGroups.RUnlock()

	return len(g.Groups)
}

// ProjectsLen returns the number of projects currently cached in the GitLabInstance.
// It uses a read lock to ensure thread-safe access to the Projects map.
func (g *GitlabInstance) ProjectsLen() int {
	g.muProjects.RLock()
	defer g.muProjects.RUnlock()

	return len(g.Projects)
}

// IsBig checks if the GitLab instance is of size "big".
// It returns true if the InstanceSize is "big", otherwise false.
func (g *GitlabInstance) IsBig() bool {
	return g.InstanceSize == InstanceSizeBig
}

// IsSource checks if the GitLab instance is a source instance.
func (g *GitlabInstance) IsSource() bool {
	return g.Role == RoleSource
}

// IsVersionGreaterThanThreshold checks if the GitLab instance version is below the defined threshold.
// It retrieves the metadata from the GitLab instance and compares the version
// with the InstanceSemverThreshold.
func (g *GitlabInstance) IsVersionGreaterThanThreshold() (bool, error) {
	metadata, _, err := g.Gitlab.Metadata.GetMetadata()
	if err != nil {
		return false, fmt.Errorf("failed to get GitLab version: %w", err)
	}

	zap.L().Debug("GitLab Instance version", zap.String(RoleKey, g.Role), zap.String("version", metadata.Version))

	currentVer, err := semver.NewVersion(metadata.Version)
	if err != nil {
		return false, fmt.Errorf("failed to parse GitLab version: %w", err)
	}

	thresholdVer, err := semver.NewVersion(InstanceSemverThreshold)
	if err != nil {
		return false, fmt.Errorf("failed to parse version threshold: %w", err)
	}

	return currentVer.GreaterThanEqual(thresholdVer), nil
}

// IsLicensePremium checks if the GitLab instance has a premium license.
// It retrieves the license information and checks the plan type.
func (g *GitlabInstance) IsLicensePremium() (bool, error) {
	license, response, err := g.Gitlab.License.GetLicense()

	// GitLab Community Edition has no license endpoint: it answers 404.
	if response != nil && response.StatusCode == http.StatusNotFound {
		zap.L().Warn("GitLab license endpoint not found (Community Edition); treating this instance as non-premium", zap.String(RoleKey, g.Role))

		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("failed to get GitLab license: %w", err)
	}

	if license == nil {
		zap.L().Warn("GitLab license endpoint returned null; treating this instance as non-premium", zap.String(RoleKey, g.Role))

		return false, nil
	}

	zap.L().Info("GitLab Instance license", zap.String(RoleKey, g.Role), zap.String("plan", license.Plan))

	if license.Plan != UltimatePlan && license.Plan != PremiumPlan || license.Expired {
		return false, nil
	}

	return true, nil
}

// FetchAll retrieves all projects and groups from the GitLab instance
// that match the filters and stores them in the instance cache.
// Failures are logged as they happen (via helpers.Report).
func (g *GitlabInstance) FetchAll(projectFilters, groupFilters map[string]struct{}, mirrorMapping *mirrorcfg.MirrorMapping) {
	zap.L().Info("Fetching all projects and groups from GitLab instance", zap.String(RoleKey, g.Role), zap.String(InstanceSizeKey, g.InstanceSize), zap.Int("projects", len(projectFilters)), zap.Int("groups", len(groupFilters)))

	waitGroup := sync.WaitGroup{}
	waitGroup.Add(fetchWorkerCount)

	go func() {
		defer waitGroup.Done()

		g.FetchAndProcessGroups(groupFilters, mirrorMapping)
	}()
	go func() {
		defer waitGroup.Done()

		g.FetchAndProcessProjects(projectFilters, groupFilters, mirrorMapping)
	}()

	waitGroup.Wait()
}
