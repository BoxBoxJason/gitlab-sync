package mirroring

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// repositoryImport has the destination import the repository of each project
// it creates straight from the source, instead of gitlab-sync cloning and
// pushing it (see --import-new-repositories). It is nil when disabled.
type repositoryImport struct {
	// sourceAuth authenticates the destination to the source: the source token
	// travels in the import URL.
	sourceAuth transport.AuthMethod
	// timeout bounds the wait for an import; the repository of a project still
	// importing then is mirrored by a later run.
	timeout      time.Duration
	pollInterval time.Duration
}

const (
	importTimeout      = 30 * time.Minute
	importPollInterval = 5 * time.Second
	// importDeletionTimeout bounds the wait for the removal of the project of a
	// failed import, which must free its path before it is created again.
	importDeletionTimeout = 2 * time.Minute
)

// Import statuses, as the REST and GraphQL APIs report them.
const (
	importScheduled = "scheduled"
	importStarted   = "started"
	importFinished  = "finished"
)

var errImportFailed = errors.New("the destination failed to import the repository")

// newRepositoryImport returns the repository imports --import-new-repositories
// asks for, nil when it is off or pointless: a destination with pull mirroring
// fills its new projects by itself.
func newRepositoryImport(source, destination *GitlabInstance, args *mirrorcfg.ParserArgs) *repositoryImport {
	if !args.ImportNewRepositories || destination.PullMirrorAvailable {
		return nil
	}

	return &repositoryImport{sourceAuth: source.GitAuth, timeout: importTimeout, pollInterval: importPollInterval}
}

// importInProgress tells whether the destination is still importing the
// repository of project, which must then be left alone.
func importInProgress(project *gitlab.Project) bool {
	return project.ImportStatus == importScheduled || project.ImportStatus == importStarted
}

// importingRepository tells whether the destination is still importing the
// repository of project, whose git mirroring is then skipped (see
// MirrorProjectGit). A pull mirror reports its updates as imports, and is not.
func (g *GitlabInstance) importingRepository(project *gitlab.Project) bool {
	return !g.PullMirrorAvailable && !project.Mirror && importInProgress(project)
}

// createDestinationProject creates the project args describe, importing the repository
// of sourceProject when repository imports are on. An import the destination
// refuses or fails falls back to an empty project, which the mirroring then
// fills as it fills any other.
func (g *GitlabInstance) createDestinationProject(args *gitlab.CreateProjectOptions, sourceProject *gitlab.Project) (*gitlab.Project, error) {
	// An empty source repository has nothing to import.
	if g.repositoryImport != nil && sourceProject.DefaultBranch != "" {
		project, err := g.createImportedProject(args, sourceProject)
		if err == nil {
			return project, nil
		}

		zap.L().Warn("The destination did not import the repository, copying it instead", zap.String("project", sourceProject.PathWithNamespace), zap.Error(err))
	}

	project, _, err := g.Gitlab.Projects.CreateProject(args)
	if err != nil {
		return nil, err //nolint:wrapcheck // wrapped by CreateProjectFromSource
	}

	return project, nil
}

// createImportedProject creates the project with the repository of
// sourceProject imported by the destination, and waits for the import.
//
// The source token is part of the import URL: GitLab keeps it, encrypted, until
// the import is over, then deletes it.
func (g *GitlabInstance) createImportedProject(args *gitlab.CreateProjectOptions, sourceProject *gitlab.Project) (*gitlab.Project, error) {
	importURL, err := helpers.URLWithCredentials(sourceProject.HTTPURLToRepo, g.repositoryImport.sourceAuth)
	if err != nil {
		return nil, fmt.Errorf("failed to build the import URL of %s: %w", sourceProject.PathWithNamespace, err)
	}

	importArgs := *args
	importArgs.ImportURL = new(importURL.URL())

	project, _, err := g.Gitlab.Projects.CreateProject(&importArgs)
	if err != nil {
		// GitLab masks the credentials of the URLs it reports, this is a second guard.
		return nil, errors.New(importURL.Redact(err.Error())) //nolint:err113 // the original error may carry the token
	}

	outcome := g.awaitImport(project)
	project.ImportStatus = outcome.status

	switch {
	case outcome.status == importFinished:
		zap.L().Info("The destination imported the repository", zap.String("project", project.PathWithNamespace))
	case importInProgress(project):
		helpers.ReportNonBlocking(fmt.Errorf("the destination is still importing the repository of %s after %s, a later run mirrors it once the import is over", project.PathWithNamespace, g.repositoryImport.timeout))
	default:
		failure := fmt.Errorf("%w (%s): %s", errImportFailed, outcome.status, importURL.Redact(outcome.failure))

		// A project that cannot be deleted (a creator without the Owner role)
		// still holds the path: it is kept, and filled like any other.
		if !g.discardProject(project) {
			zap.L().Warn("Keeping the project of a failed import, copying its repository instead", zap.String("project", project.PathWithNamespace), zap.Error(failure))

			return project, nil
		}

		return nil, failure
	}

	return project, nil
}

// importOutcome is where the import of a repository stands.
type importOutcome struct {
	status string
	// failure tells why the import failed.
	failure string
}

// awaitImport waits for the import of the repository of project. A status
// that cannot be read counts as an import still running: only an import GitLab
// reports as failed is undone.
func (g *GitlabInstance) awaitImport(project *gitlab.Project) importOutcome {
	deadline := time.Now().Add(g.repositoryImport.timeout)

	for {
		status, _, err := g.Gitlab.ProjectImportExport.ImportStatus(project.ID)
		if err != nil {
			zap.L().Warn("Failed to read the import status of the project", zap.String("project", project.PathWithNamespace), zap.Error(err))

			return importOutcome{status: importStarted}
		}

		if !slices.Contains([]string{importScheduled, importStarted}, status.ImportStatus) || !time.Now().Before(deadline) {
			return importOutcome{status: status.ImportStatus, failure: status.ImportError}
		}

		time.Sleep(g.repositoryImport.pollInterval)
	}
}

// discardProject deletes a project this run just created and failed to
// import into, so it can be created again without import. It is marked for
// deletion, which frees its path, then removed for good; when only the first
// step succeeds, GitLab removes it at the end of its retention period.
//
// It returns false when the project could not be deleted at all.
func (g *GitlabInstance) discardProject(project *gitlab.Project) bool {
	_, err := g.Gitlab.Projects.DeleteProject(project.ID, nil)
	if err != nil {
		helpers.ReportNonBlocking(fmt.Errorf("failed to delete project %s after its failed import: %w", project.PathWithNamespace, err))

		return false
	}

	marked, _, err := g.Gitlab.Projects.GetProject(project.ID, nil)
	if err != nil {
		// Already gone: the instance deletes projects right away.
		return true
	}

	_, err = g.Gitlab.Projects.DeleteProject(project.ID, &gitlab.DeleteProjectOptions{FullPath: &marked.PathWithNamespace, PermanentlyRemove: new(true)})
	if err != nil {
		zap.L().Warn("The project of a failed import is marked for deletion, GitLab removes it at the end of the retention period", zap.String("project", marked.PathWithNamespace), zap.Error(err))
	}

	// Without delayed deletion (or before GitLab renamed the projects it marks),
	// the path is only freed once a background job removed the project.
	if marked.PathWithNamespace == project.PathWithNamespace {
		g.awaitDeletion(project)
	}

	return true
}

// awaitDeletion waits, up to importDeletionTimeout, for project to be gone.
func (g *GitlabInstance) awaitDeletion(project *gitlab.Project) {
	deadline := time.Now().Add(importDeletionTimeout)

	for time.Now().Before(deadline) {
		_, response, err := g.Gitlab.Projects.GetProject(project.ID, nil)
		if err != nil && response != nil && response.StatusCode == http.StatusNotFound {
			return
		}

		time.Sleep(g.repositoryImport.pollInterval)
	}

	zap.L().Warn("The project of a failed import is still being deleted, its creation without import may fail", zap.String("project", project.PathWithNamespace))
}
