package mirroring

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

const (
	projectsPerPage         = 100
	updateProjectBaseTasks  = 3
	projectOwnerAccessLevel = 50
)

// ===========================================================================
//                          PROJECTS GET FUNCTIONS                          //
// ===========================================================================

// ===========================================================================
//                         SMALL INSTANCE FUNCTIONS                         //
// ===========================================================================

// ===========================================================================
//                         LARGE INSTANCE FUNCTIONS                         //
// ===========================================================================

// ============================================================ //
//                 PROJECT CREATION FUNCTIONS                   //
// ============================================================ //

// ===========================================================================
//                          PROJECTS PUT FUNCTIONS                          //
// ===========================================================================

// MirrorProjectGit mirrors the git content of the source project, by pull mirroring when available or by pushing otherwise.
func (g *GitlabInstance) MirrorProjectGit(sourceGitlabInstance *GitlabInstance, sourceProject, destinationProject *gitlab.Project, mirrorOptions *mirrorcfg.MirroringOptions) error {
	if g.PullMirrorAvailable {
		return g.EnableProjectMirrorPull(sourceProject, destinationProject, mirrorOptions)
	}

	// The import status of a pull mirror tracks its mirror updates, not an
	// import: such a project must still have its pull mirror turned off.
	if g.importingRepository(destinationProject) {
		helpers.ReportNonBlocking(fmt.Errorf("the destination is still importing the repository of %s, a later run mirrors it once the import is over", destinationProject.PathWithNamespace))

		return nil
	}

	err := g.DisableProjectMirrorPull(destinationProject)
	if err != nil {
		return err
	}

	// The slots are taken inside MirrorRepo, once the cache entry is locked, so a
	// repository waiting on another mirroring of the same source holds no slot.
	slots := &helpers.MirrorSlots{Transfer: g.acquireGitSlot, Probe: g.acquireProbeSlot}

	err = helpers.MirrorRepo(g.GitCache, sourceProject.HTTPURLToRepo, destinationProject.HTTPURLToRepo, sourceGitlabInstance.GitAuth, g.GitAuth, mirrorPushOptions(mirrorOptions), slots)
	if err != nil {
		return fmt.Errorf("failed to mirror repository from %s to %s: %w", sourceProject.PathWithNamespace, destinationProject.PathWithNamespace, err)
	}

	return nil
}

// mirrorPushOptions returns how the git push of a freemium mirroring run is made.
//
// Like a pull mirror with mirror_trigger_builds off, the push must not run CI on
// the destination for the branches and tags it updates, unless the option is
// explicitly enabled. Missing options count as disabled.
//
// The destination branches and tags the source does not hold are deleted unless
// prune_destination_refs is explicitly disabled.
func mirrorPushOptions(mirrorOptions *mirrorcfg.MirroringOptions) helpers.MirrorPushOptions {
	return helpers.MirrorPushOptions{
		SkipPipelines: !mirrorOptions.TriggerBuilds(),
		KeepStaleRefs: !mirrorOptions.PruneStaleRefs(),
	}
}

// DisableProjectMirrorPull turns off pull mirroring on a destination project.
//
// GitLab keeps a pull-mirrored repository read-only, so a project left over from an
// earlier premium run (or a premium/ultimate destination now driven with
// --destination-force-freemium) would reject the clone/push mirroring that follows.
func (g *GitlabInstance) DisableProjectMirrorPull(destinationProject *gitlab.Project) error {
	if !destinationProject.Mirror {
		return nil
	}

	zap.L().Info("Disabling pull mirror on destination project before pushing", zap.String("project", destinationProject.PathWithNamespace))

	updatedProject, _, err := g.Gitlab.Projects.EditProject(destinationProject.ID, &gitlab.EditProjectOptions{
		Mirror: new(false),
	})
	if err != nil {
		return fmt.Errorf("failed to disable pull mirror for project %s: %w", destinationProject.PathWithNamespace, err)
	}

	destinationProject.Mirror = false

	if updatedProject != nil {
		g.AddProject(updatedProject)
	}

	return nil
}

// EnableProjectMirrorPull (re)configures the pull mirror for a project in the destination GitLab instance.
// It sets the source project URL, enables mirroring, and configures other options like triggering builds and overwriting diverged branches.
//
// This is called on every run, for every project (not just newly created ones): GitLab's pull
// mirror update endpoint unconditionally reassigns the mirror's "running user" to whichever user
// makes this call, so calling it every time is what allows changing the user running the script.
// That reassignment only takes effect if the calling user has Maintainer+ access on the
// destination project, which is why ClaimOwnershipToProject also needs to run on every run.
func (g *GitlabInstance) EnableProjectMirrorPull(sourceProject, destinationProject *gitlab.Project, mirrorOptions *mirrorcfg.MirroringOptions) error {
	zap.L().Debug("Reapplying project mirror pull", zap.String("sourceProject", sourceProject.HTTPURLToRepo), zap.String("destinationProject", destinationProject.HTTPURLToRepo))

	desiredMirrorTriggerBuilds := mirrorOptions.TriggerBuilds()

	_, _, err := g.Gitlab.Projects.ConfigureProjectPullMirror(destinationProject.ID, &gitlab.ConfigureProjectPullMirrorOptions{
		URL:                              &sourceProject.HTTPURLToRepo,
		OnlyMirrorProtectedBranches:      new(true),
		Enabled:                          new(true),
		MirrorOverwritesDivergedBranches: new(true),
		MirrorTriggerBuilds:              new(desiredMirrorTriggerBuilds),
	})
	if err != nil {
		return fmt.Errorf("failed to configure pull mirror for project %s: %w", destinationProject.PathWithNamespace, err)
	}

	return nil
}

// CopyProjectAvatar copies the avatar from the source project to the destination project.
// It first checks if the destination project already has an avatar set. If not, it downloads the avatar from the source project
// and uploads it to the destination project.
// The avatar is saved with a unique filename based on the current timestamp.
// The function returns an error if any step fails, including downloading or uploading the avatar.
func (g *GitlabInstance) CopyProjectAvatar(destinationGitlabInstance *GitlabInstance, destinationProject, sourceProject *gitlab.Project) error {
	zap.L().Debug("Checking if project avatar is already set", zap.String("project", destinationProject.HTTPURLToRepo))

	// Check if the destination project already has an avatar
	if destinationProject.AvatarURL != "" {
		zap.L().Debug("Project already has an avatar set, skipping.", zap.String("project", destinationProject.HTTPURLToRepo), zap.String("path", destinationProject.AvatarURL))

		return nil
	}

	// Nothing to copy when the source project has no avatar: DownloadAvatar would
	// answer 404 and report a failure for every single avatar-less project, drowning
	// out the errors that actually matter.
	if sourceProject.AvatarURL == "" {
		zap.L().Debug("Source project has no avatar, skipping.", zap.String(RoleSource, sourceProject.HTTPURLToRepo))

		return nil
	}

	zap.L().Debug("Copying project avatar", zap.String(RoleSource, sourceProject.HTTPURLToRepo), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))

	// Download the source project avatar
	sourceProjectAvatar, _, err := g.Gitlab.Projects.DownloadAvatar(sourceProject.ID)
	if err != nil {
		return fmt.Errorf("failed to download avatar for project %s: %w", sourceProject.HTTPURLToRepo, err)
	}

	// Upload the avatar to the destination project
	_, _, err = destinationGitlabInstance.Gitlab.Projects.UploadAvatar(destinationProject.ID, sourceProjectAvatar, fmt.Sprintf("avatar-%d.png", time.Now().Unix()))
	if err != nil {
		return fmt.Errorf("failed to upload avatar for project %s: %w", destinationProject.HTTPURLToRepo, err)
	}

	return nil
}

// SyncCICDCatalog adds the destination project to the CI/CD catalog when ci_cd_catalog is on, and removes it otherwise.
// It sends no edit when the project is known to be in the requested state already.
// Adding a project requires GitLab 19.3+ on the destination instance. Both directions require the Owner role on the project:
// without it, a removal is only logged as a warning when ci_cd_catalog is unset, and fails otherwise.
//
//proof:entities/catalog-converges
func (g *GitlabInstance) SyncCICDCatalog(project *gitlab.Project, copyOptions *mirrorcfg.MirroringOptions) error {
	enabled := copyOptions.InCICDCatalog()

	current := g.cicdCatalogState(project)
	if current != nil && *current == enabled {
		zap.L().Debug("Project CI/CD catalog state is already in sync, skipping", zap.String("project", project.HTTPURLToRepo), zap.Bool("enabled", enabled))

		return nil
	}

	zap.L().Debug("Updating project CI/CD catalog state", zap.String("project", project.HTTPURLToRepo), zap.Bool("enabled", enabled))

	_, response, err := g.Gitlab.Projects.EditProject(project.ID, &gitlab.EditProjectOptions{CICDCatalogEnabled: &enabled})
	if err != nil && !enabled && g.discovery.withGraphQL && response != nil && response.StatusCode == http.StatusBadRequest {
		err = g.destroyCatalogResource(project)
	}

	if err != nil && (copyOptions == nil || copyOptions.CICDCatalog == nil) && isPermissionError(response, err) {
		zap.L().Warn("Leaving the project in the CI/CD catalog, removing it requires the Owner role", zap.String("project", project.PathWithNamespace), zap.Error(err))

		return nil
	}

	if err != nil {
		if enabled {
			return fmt.Errorf("failed to add project %s to CI/CD catalog: %w", project.PathWithNamespace, err)
		}

		return fmt.Errorf("failed to remove project %s from CI/CD catalog: %w", project.PathWithNamespace, err)
	}

	return nil
}

// graphQLPermissionMessage is part of the error GitLab reports for a GraphQL mutation the user is not allowed to run.
const graphQLPermissionMessage = "you don't have permission to perform this action"

// isPermissionError reports whether GitLab refused a request for lack of permission,
// through the status of the REST response or the message of a GraphQL error.
func isPermissionError(response *gitlab.Response, err error) bool {
	if response != nil && response.StatusCode == http.StatusForbidden {
		return true
	}

	return errors.Is(err, errGraphQL) && strings.Contains(err.Error(), graphQLPermissionMessage)
}

// destroyCatalogResourceMutation removes a project from the CI/CD catalog.
const destroyCatalogResourceMutation = `mutation($projectPath: ID!) {
  catalogResourcesDestroy(input: {projectPath: $projectPath}) { errors }
}`

type destroyCatalogResourceData struct {
	Destroyed struct {
		Errors []string `json:"errors"`
	} `json:"catalogResourcesDestroy"`
}

// destroyCatalogResource removes the project from the CI/CD catalog through the GraphQL API,
// which GitLab instances older than 19.3 support, unlike the "cicd_catalog_enabled" project API field.
func (g *GitlabInstance) destroyCatalogResource(project *gitlab.Project) error {
	data, err := graphQLQuery[destroyCatalogResourceData](g, destroyCatalogResourceMutation, map[string]any{"projectPath": project.PathWithNamespace})
	if err != nil {
		return err
	}

	if len(data.Destroyed.Errors) > 0 {
		return fmt.Errorf("%w: %s", errGraphQL, strings.Join(data.Destroyed.Errors, "; "))
	}

	return nil
}

// cicdCatalogState tells whether the project is in the CI/CD catalog, nil when that is unknown.
// The REST project listings leave the field out, only the GraphQL discovery and getting the project tell it:
// a project found through the listings is read again, and its state is unknown when that fails.
//
//proof:entities/catalog-converges
func (g *GitlabInstance) cicdCatalogState(project *gitlab.Project) *bool {
	if project.CICDCatalogEnabled || g.discovery.withGraphQL {
		return &project.CICDCatalogEnabled
	}

	current, _, err := g.Gitlab.Projects.GetProject(project.ID, nil)
	if err != nil {
		zap.L().Debug("Could not read the CI/CD catalog state of the project", zap.String("project", project.HTTPURLToRepo), zap.Error(err))

		return nil
	}

	return &current.CICDCatalogEnabled
}

// ClaimOwnershipToProject ensures the authenticated user is a direct owner of the specified project.
//
// It is called on every run, so it must actively reassert ownership rather than silently
// no-op: AddProjectMember does not change the access level of a user who is already a
// member, so a user added at a lower level (or by a previous run under a different account)
// would otherwise never be promoted to Owner. It tries EditProjectMember first to upgrade an
// existing direct membership, falling back to AddProjectMember when the user isn't a direct
// member yet. Nothing is written when the user is known to be a direct owner already (see
// prefetchProjects).
//
//nolint:dupl // groups and projects have distinct, parallel membership APIs
func (g *GitlabInstance) ClaimOwnershipToProject(project *gitlab.Project) error {
	if g.discovery.owned.has(ownedProject, project.PathWithNamespace) {
		zap.L().Debug("Already a direct owner of the project", zap.String("project", project.PathWithNamespace), zap.Int64("userID", g.UserID))

		return nil
	}

	zap.L().Debug("Claiming ownership of project", zap.String("project", project.PathWithNamespace), zap.Int64("userID", g.UserID))

	accessLevel := new(gitlab.AccessLevelValue(projectOwnerAccessLevel))

	err := ensureMembership(func() error {
		_, _, err := g.Gitlab.ProjectMembers.EditProjectMember(project.ID, g.UserID, &gitlab.EditProjectMemberOptions{AccessLevel: accessLevel})

		return err //nolint:wrapcheck // wrapped below
	}, func() error {
		_, _, err := g.Gitlab.ProjectMembers.AddProjectMember(project.ID, &gitlab.AddProjectMemberOptions{UserID: &g.UserID, AccessLevel: accessLevel})

		return err //nolint:wrapcheck // wrapped below
	})
	if err != nil {
		return fmt.Errorf("failed to add or promote user as owner of project %s: %w", project.PathWithNamespace, err)
	}

	zap.L().Info("Successfully claimed ownership of project", zap.String("project", project.PathWithNamespace))

	return nil
}
