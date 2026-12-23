package mirroring

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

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

	err := g.editCICDCatalog(project, copyOptions)
	if err == nil {
		return nil
	}

	unset := copyOptions == nil || copyOptions.CICDCatalog == nil
	if unset && isPermissionError(err) {
		zap.L().Warn("Leaving the project in the CI/CD catalog, removing it requires the Owner role", zap.String("project", project.PathWithNamespace), zap.Error(err))

		return nil
	}

	if enabled {
		return fmt.Errorf("failed to add project %s to CI/CD catalog: %w", project.PathWithNamespace, err)
	}

	return fmt.Errorf("failed to remove project %s from CI/CD catalog: %w", project.PathWithNamespace, err)
}

// editCICDCatalog adds the project to the CI/CD catalog when ci_cd_catalog is on, and removes it otherwise.
// A removal goes through the GraphQL API when the instance has it and rejects the project API field.
func (g *GitlabInstance) editCICDCatalog(project *gitlab.Project, copyOptions *mirrorcfg.MirroringOptions) error {
	enabled := copyOptions.InCICDCatalog()

	_, _, err := g.Gitlab.Projects.EditProject(project.ID, &gitlab.EditProjectOptions{CICDCatalogEnabled: &enabled})
	if !enabled && g.discovery.withGraphQL && gitlab.HasStatusCode(err, http.StatusBadRequest) {
		return g.destroyCatalogResource(project)
	}

	return err //nolint:wrapcheck // wrapped by the caller
}

// graphQLPermissionMessage is part of the error GitLab reports for a GraphQL mutation the user is not allowed to run.
const graphQLPermissionMessage = "you don't have permission to perform this action"

// isPermissionError reports whether GitLab refused a request for lack of permission,
// through the status of a REST answer or the message of a GraphQL error.
func isPermissionError(err error) bool {
	return gitlab.HasStatusCode(err, http.StatusForbidden) ||
		(errors.Is(err, errGraphQL) && strings.Contains(err.Error(), graphQLPermissionMessage))
}

// destroyCatalogResourceMutation removes a project from the CI/CD catalog.
const destroyCatalogResourceMutation = `mutation($projectPath: ID!) {
  catalogResourcesDestroy(input: {projectPath: $projectPath}) { errors }
}`

type destroyCatalogResourceData struct {
	Destroyed destroyCatalogResourcePayload `json:"catalogResourcesDestroy"`
}

type destroyCatalogResourcePayload struct {
	Errors []string `json:"errors"`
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
