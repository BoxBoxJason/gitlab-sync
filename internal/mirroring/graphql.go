package mirroring

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// errGraphQL wraps the errors GitLab reports in the body of a GraphQL answer.
var errGraphQL = errors.New("GraphQL query failed")

// graphQLAnswer is the body of a GraphQL answer. GitLab reports the errors of a
// query (a missing argument, a field it does not know, a timeout, ...) in its
// body with an HTTP 200, so the client only fails on transport errors.
type graphQLAnswer[T any] struct {
	Data   T              `json:"data"`
	Errors []graphQLError `json:"errors"`
}

// graphQLError is an error GitLab reports in a GraphQL answer.
type graphQLError struct {
	Message string `json:"message"`
}

// graphQLQuery sends a GraphQL query and decodes its data, failing when GitLab
// reported an error, even alongside partial data: the callers rely on complete
// answers.
func graphQLQuery[T any](g *GitlabInstance, query string, variables map[string]any) (T, error) {
	var answer graphQLAnswer[T]

	_, err := g.Gitlab.GraphQL.Do(gitlab.GraphQLQuery{Query: query, Variables: variables}, &answer)
	if err != nil {
		return answer.Data, fmt.Errorf("%w: %w", errGraphQL, err)
	}

	if len(answer.Errors) > 0 {
		messages := make([]string, 0, len(answer.Errors))
		for _, queryError := range answer.Errors {
			messages = append(messages, queryError.Message)
		}

		return answer.Data, fmt.Errorf("%w: %s", errGraphQL, strings.Join(messages, "; "))
	}

	return answer.Data, nil
}

// graphQLPageInfo tells whether a GraphQL connection has more pages.
type graphQLPageInfo struct {
	EndCursor   string `json:"endCursor"`
	HasNextPage bool   `json:"hasNextPage"`
}

// graphQLProject is a project as the GraphQL API describes it, with the fields
// the mirroring reads.
type graphQLProject struct {
	Description   *string            `json:"description"`
	AvatarURL     *string            `json:"avatarUrl"`
	Repository    *graphQLRepository `json:"repository"`
	ID            string             `json:"id"`
	FullPath      string             `json:"fullPath"`
	Name          string             `json:"name"`
	Path          string             `json:"path"`
	Visibility    string             `json:"visibility"`
	HTTPURLToRepo string             `json:"httpUrlToRepo"`
	WebURL        string             `json:"webUrl"`
	// ImportStatus is "none" for a project that was never imported.
	ImportStatus      string   `json:"importStatus"`
	Topics            []string `json:"topics"`
	Archived          bool     `json:"archived"`
	IsCatalogResource bool     `json:"isCatalogResource"`
}

// graphQLRepository is the repository of a graphQLProject. RootRef, its default
// branch, is nil when it is empty.
type graphQLRepository struct {
	RootRef *string `json:"rootRef"`
}

// graphQLProjectFields selects the fields of graphQLProject.
const graphQLProjectFields = `fragment projectFields on Project {
  id fullPath name path description topics visibility avatarUrl httpUrlToRepo webUrl archived isCatalogResource importStatus
  repository { rootRef }
}`

// graphQLGroup is a group as the GraphQL API describes it, with the fields the
// mirroring reads. The default branch name of the group is not part of it (see
// groupForCreation).
type graphQLGroup struct {
	Description *string `json:"description"`
	AvatarURL   *string `json:"avatarUrl"`
	ID          string  `json:"id"`
	FullPath    string  `json:"fullPath"`
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	Visibility  string  `json:"visibility"`
	WebURL      string  `json:"webUrl"`
}

// graphQLGroupFields selects the fields of graphQLGroup.
const graphQLGroupFields = `fragment groupFields on Group {
  id fullPath name path description visibility avatarUrl webUrl
}`

// parseGlobalID returns the numeric ID of a GraphQL global ID
// ("gid://gitlab/Project/42" is 42).
func parseGlobalID(globalID string) (int64, error) {
	_, rawID, found := strings.Cut(strings.TrimPrefix(globalID, "gid://gitlab/"), "/")
	if !found {
		return 0, fmt.Errorf("%w: unexpected global ID %q", errGraphQL, globalID)
	}

	numericID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: unexpected global ID %q: %w", errGraphQL, globalID, err)
	}

	return numericID, nil
}

// restProject converts the project to the REST representation the mirroring
// works with. Absent values are empty, as the REST API reports them; a project
// with an empty repository has no default branch.
//
// The pull mirror settings are not part of the GraphQL API: they are left unset
// (see addPullMirrorDetails).
func (p *graphQLProject) restProject() (*gitlab.Project, error) {
	projectID, err := parseGlobalID(p.ID)
	if err != nil {
		return nil, err
	}

	project := &gitlab.Project{
		ID:                 projectID,
		Name:               p.Name,
		Path:               p.Path,
		PathWithNamespace:  p.FullPath,
		Description:        helpers.Deref(p.Description, ""),
		Topics:             p.Topics,
		Visibility:         gitlab.VisibilityValue(p.Visibility),
		AvatarURL:          helpers.Deref(p.AvatarURL, ""),
		HTTPURLToRepo:      p.HTTPURLToRepo,
		WebURL:             p.WebURL,
		Archived:           p.Archived,
		CICDCatalogEnabled: p.IsCatalogResource,
		ImportStatus:       p.ImportStatus,
	}

	if project.Topics == nil {
		project.Topics = []string{}
	}

	if p.Repository != nil {
		project.DefaultBranch = helpers.Deref(p.Repository.RootRef, "")
	}

	return project, nil
}

// restGroup converts the group to the REST representation the mirroring works with.
func (gr *graphQLGroup) restGroup() (*gitlab.Group, error) {
	groupID, err := parseGlobalID(gr.ID)
	if err != nil {
		return nil, err
	}

	return &gitlab.Group{
		ID:          groupID,
		Name:        gr.Name,
		Path:        gr.Path,
		FullPath:    gr.FullPath,
		Description: helpers.Deref(gr.Description, ""),
		Visibility:  gitlab.VisibilityValue(gr.Visibility),
		AvatarURL:   helpers.Deref(gr.AvatarURL, ""),
		WebURL:      gr.WebURL,
	}, nil
}

// addConverted converts a GraphQL object to its REST representation and adds it.
func addConverted[G, R any](add func(R), object *G, convert func(*G) (R, error)) error {
	converted, err := convert(object)
	if err != nil {
		return err
	}

	add(converted)

	return nil
}
